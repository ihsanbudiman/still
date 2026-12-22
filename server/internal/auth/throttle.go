package auth

import (
	"net"
	"sync"
	"time"
)

// In-process, bounded one-minute windows for the single-server deployment.
// Do not trust forwarded addresses. Bound Argon2 memory separately from rates.
type loginLimiter struct {
	mu       sync.Mutex
	until    time.Time
	attempts map[string]int
	slots    chan struct{}
}

func (l *loginLimiter) allow(remote, email string, now time.Time) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !now.Before(l.until) {
		l.until = now.Add(time.Minute)
		l.attempts = make(map[string]int)
	}
	ip, account := "ip:"+host, "account:"+email
	if len(l.attempts) >= 10000 || l.attempts[ip] >= 60 || l.attempts[account] >= 10 {
		return false
	}
	l.attempts[ip]++
	l.attempts[account]++
	return true
}
