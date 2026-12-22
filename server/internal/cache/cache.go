package cache

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/redis/go-redis/v9/logging"
)

const (
	budget   = 50 * time.Millisecond
	cooldown = 5 * time.Second
	ttl      = 10 * time.Minute
	poolSize = 8
)

// Metrics counts operations since startup. Rejected values (corrupt, too
// large or not encodable) are separate from transport/command failures.
type Metrics struct {
	Hits, Misses, Writes, Rejected, Failures, Bypassed, Recoveries uint64
	Open                                                           bool
}

type Cache struct {
	mu               sync.Mutex
	options          redis.Options
	client           *redis.Client
	closed, probing  bool
	retryAt, nextLog time.Time
	metrics          Metrics
}

// New is lazy: starting the application never requires a working cache.
func New(addr string) *Cache {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return nil
	}
	// go-redis uses a process-wide logger. Its per-dial errors can include
	// connection details; Still reports only aggregate counters below.
	logging.Disable()
	return &Cache{options: redis.Options{
		Addr: addr, Protocol: 2, DisableIdentity: true,
		MaxRetries: -1, DialerRetries: 1, // one dial attempt, no retries
		PoolSize: poolSize, MaxActiveConns: poolSize, PipelinePoolSize: -1,
		ContextTimeoutEnabled: true, PoolTimeout: budget,
		DialTimeout: budget, ReadTimeout: budget, WriteTimeout: budget,
	}}
}

func (c *Cache) Close() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	client := c.client
	c.closed, c.client = true, nil
	c.mu.Unlock()
	if client != nil {
		return client.Close()
	}
	return nil
}

func (c *Cache) Metrics() Metrics {
	if c == nil {
		return Metrics{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.metrics
}

type result int

const (
	bypass result = iota
	hit
	miss
	write
	rejected
	failed
)

func (c *Cache) Get(ctx context.Context, key string, dst any) bool {
	return c.run(ctx, func(ctx context.Context, client *redis.Client) result {
		// GETRANGE's end is inclusive: request one extra byte to detect
		// oversized entries without retrieving the entire value.
		data, err := client.GetRange(ctx, key, 0, maxValue).Bytes()
		if err != nil {
			return failed
		}
		if len(data) == 0 {
			return miss
		}
		if !decode(key, data, dst) {
			return rejected
		}
		return hit
	}) == hit
}

func (c *Cache) Set(ctx context.Context, key string, value any) {
	c.run(ctx, func(ctx context.Context, client *redis.Client) result {
		data := encode(key, value)
		if data == nil {
			return rejected
		}
		if client.Set(ctx, key, data, ttl).Err() != nil {
			return failed
		}
		return write
	})
}

func (c *Cache) run(parent context.Context, op func(context.Context, *redis.Client) result) result {
	if c == nil { // A disabled *Cache may be passed through a Store interface.
		return bypass
	}
	c.mu.Lock()
	if c.closed || c.probing || time.Now().Before(c.retryAt) || parent.Err() != nil {
		c.metrics.Bypassed++
		c.mu.Unlock()
		return bypass
	}
	c.probing = c.metrics.Open
	if c.client == nil {
		opts := c.options
		c.client = redis.NewClient(&opts)
	}
	client := c.client
	c.mu.Unlock()

	// One deadline spans pool acquisition, dialing, handshake and command.
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()
	outcome := op(ctx, client)
	if outcome == failed && parent.Err() != nil {
		outcome = bypass
	}
	c.record(client, outcome)
	return outcome
}

func (c *Cache) record(client *redis.Client, outcome result) {
	c.mu.Lock()
	switch outcome {
	case hit:
		c.metrics.Hits++
	case miss:
		c.metrics.Misses++
	case write:
		c.metrics.Writes++
	case rejected:
		c.metrics.Rejected++
	case failed:
		c.metrics.Failures++
	case bypass:
		c.metrics.Bypassed++
	}

	// The client pointer identifies the breaker generation. Late results
	// from a retired pool cannot admit another probe or undo a recovery.
	now := time.Now()
	wasOpen := c.metrics.Open
	retire := false
	if client == c.client {
		c.probing = false
		switch outcome {
		case failed:
			c.metrics.Open = true
			c.retryAt = now.Add(cooldown)
			c.client, retire = nil, true
		case hit, miss, write:
			if wasOpen {
				c.metrics.Open = false
				c.metrics.Recoveries++
			}
		}
	}
	m := c.metrics
	report := wasOpen != m.Open || now.After(c.nextLog)
	if report {
		c.nextLog = now.Add(time.Minute)
	}
	c.mu.Unlock()
	if retire {
		// Retire stale sockets and stop the pool's own background dialer.
		_ = client.Close()
	}
	if report {
		log.Printf("cache open=%t hits=%d misses=%d writes=%d rejected=%d failures=%d bypassed=%d recoveries=%d",
			m.Open, m.Hits, m.Misses, m.Writes, m.Rejected, m.Failures, m.Bypassed, m.Recoveries)
	}
}
