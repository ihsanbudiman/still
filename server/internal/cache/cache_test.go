package cache

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestDisabledAndCanceled(t *testing.T) {
	disabled := New(" \t")
	var store Store = disabled
	store.Set(t.Context(), "key", "value")
	if disabled != nil || store.Get(t.Context(), "key", new(string)) || disabled.Close() != nil {
		t.Fatal("expected disabled cache")
	}
	c := New("unused")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c.Set(ctx, "key", "value")
	if c.client != nil || c.Metrics().Bypassed != 1 {
		t.Fatal("canceled request initialized the client")
	}
	if err := c.Close(); err != nil || c.Get(t.Context(), "key", new(string)) || c.client != nil {
		t.Fatal("closed cache initialized the client")
	}
}

func TestEnvelopeRejectsDamageWithoutChangingDestination(t *testing.T) {
	type item struct{ Name, Title string }
	original := item{"original", "unchanged"}
	valid := encode("key", item{"ok", "title"})
	corrupt := append([]byte(nil), valid...)
	corrupt[len(corrupt)-4] ^= 1 // still valid JSON
	withSum := func(body string) []byte {
		sum := sha256.Sum256([]byte(body))
		return append(sum[:], body...)
	}
	for name, data := range map[string][]byte{
		"wrong key":     encode("other", item{}),
		"wrong version": withSum(`{"version":2,"key":"key","data":{}}`),
		"missing data":  withSum(`{"version":1,"key":"key"}`),
		"null":          encode("key", nil),
		"partial":       withSum(`{"version":1,"key":"key","data":{"Name":"changed","Title":3}}`),
		"truncated":     valid[:len(valid)-1],
		"corrupt":       corrupt,
		"oversized":     make([]byte, maxValue+1),
	} {
		dst := original
		if decode("key", data, &dst) || dst != original {
			t.Errorf("%s: invalid data used", name)
		}
	}
	if encode("key", strings.Repeat("a", maxValue)) != nil {
		t.Fatal("oversize value should not be stored")
	}
}

func bulk(value string) string { return fmt.Sprintf("$%d\r\n%s\r\n", len(value), value) }

// Exercise the real client's RESP2 handshake, inclusive GETRANGE limit and
// expiration without starting a server or relying on a developer's Valkey.
func TestColdWarmMalformedAndRepair(t *testing.T) {
	c := New("unused")
	defer c.Close()
	client, peer := net.Pipe()
	defer peer.Close()
	c.options.Dialer = func(context.Context, string, string) (net.Conn, error) { return client, nil }
	wire := string(encode("key", "content"))
	get := []string{"getrange", "key", "0", "1048576"}
	set := []string{"set", "key", wire, "ex", "600"}
	done := make(chan error, 1)
	go func() {
		defer peer.Close()
		for i, step := range []struct {
			args  []string
			reply string
		}{
			{[]string{"hello", "2"}, "*0\r\n"},
			{get, bulk("")}, {set, "+OK\r\n"}, {get, bulk(wire)},
			{get, bulk("bad")}, {set, "+OK\r\n"}, {get, bulk(wire)},
		} {
			want := fmt.Sprintf("*%d\r\n", len(step.args))
			for _, arg := range step.args {
				want += bulk(arg)
			}
			buf := make([]byte, len(want))
			if _, err := io.ReadFull(peer, buf); err != nil || string(buf) != want {
				done <- fmt.Errorf("unexpected command %d: %v", i, err)
				return
			}
			if _, err := io.WriteString(peer, step.reply); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	for range 2 {
		var got string
		if c.Get(t.Context(), "key", &got) {
			t.Fatal("expected a miss")
		}
		c.Set(t.Context(), "key", "content")
		if !c.Get(t.Context(), "key", &got) || got != "content" {
			t.Fatalf("expected hit: %+v", c.Metrics())
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if m := c.Metrics(); m != (Metrics{Hits: 2, Misses: 1, Writes: 2, Rejected: 1}) {
		t.Fatal(m)
	}
}

func TestSlowAndUnavailableDoNotRetry(t *testing.T) {
	for _, slow := range []bool{false, true} {
		c := New("unused")
		client, peer := net.Pipe()
		var dials atomic.Int32
		c.options.Dialer = func(ctx context.Context, _, _ string) (net.Conn, error) {
			dials.Add(1)
			if !slow {
				return nil, errors.New("unavailable")
			}
			return client, nil // peer never responds, including to HELLO
		}
		start := time.Now()
		if c.Get(t.Context(), "key", new(string)) {
			t.Fatal("unexpected hit")
		}
		c.Set(t.Context(), "key", "value")
		elapsed := time.Since(start)
		peer.Close()
		client.Close()
		c.Close()
		m := c.Metrics()
		if elapsed > 250*time.Millisecond || dials.Load() != 1 || !m.Open || m.Failures != 1 || m.Bypassed != 1 {
			t.Fatalf("slow=%t: %v, %d dials, %+v", slow, elapsed, dials.Load(), m)
		}
	}
}

func TestSingleRecoveryProbeAndLateResults(t *testing.T) {
	c := New("unused")
	defer c.Close()
	ctx := t.Context()
	var old *redis.Client
	fail := func(_ context.Context, client *redis.Client) result { old = client; return failed }
	c.run(ctx, fail)
	if !c.Metrics().Open || time.Until(c.retryAt) <= 0 {
		t.Fatal("first error did not open breaker")
	}
	c.retryAt = time.Time{} // advance past cooldown without a wall-clock sleep
	c.run(ctx, fail)
	if !c.Metrics().Open || time.Until(c.retryAt) <= 0 {
		t.Fatal("failed probe did not restart cooldown")
	}
	c.retryAt = time.Time{}
	started, resume, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		c.run(ctx, func(context.Context, *redis.Client) result {
			close(started)
			<-resume
			return miss
		})
	}()
	<-started
	c.record(old, hit) // an older operation can't clear the half-open state
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			c.run(ctx, func(context.Context, *redis.Client) result {
				t.Error("admitted more than one recovery probe")
				return failed
			})
			_ = c.Metrics()
		})
	}
	wg.Wait()
	close(resume)
	<-done
	c.record(old, failed)
	if m := c.Metrics(); m.Open || m.Bypassed != 32 || m.Recoveries != 1 || m.Misses != 1 {
		t.Fatalf("recovery lost: %+v", m)
	}
}
