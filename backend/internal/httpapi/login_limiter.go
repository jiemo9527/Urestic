package httpapi

import (
	"sync"
	"time"
)

// loginLimiter slows password guessing. Each visitor IP gets a small burst of
// failures, then must wait an exponentially growing lockout. A global budget
// also caps total failures so rotating source IPs cannot brute-force freely.
// State is in memory: a restart resets it, which is acceptable for one admin.
type loginLimiter struct {
	mu        sync.Mutex
	now       func() time.Time
	perIP     map[string]*loginRecord
	global    []time.Time
	freeTries int
	baseDelay time.Duration
	maxDelay  time.Duration
	window    time.Duration
	globalMax int
}

type loginRecord struct {
	failures int
	until    time.Time
	last     time.Time
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{
		now: time.Now, perIP: map[string]*loginRecord{},
		freeTries: 5, baseDelay: 30 * time.Second, maxDelay: 15 * time.Minute,
		window: 15 * time.Minute, globalMax: 100,
	}
}

// allow returns how long the caller must still wait (0 when allowed).
func (l *loginLimiter) allow(ip string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.prune(now)
	if record := l.perIP[ip]; record != nil && now.Before(record.until) {
		return record.until.Sub(now)
	}
	if len(l.global) >= l.globalMax {
		return l.global[0].Add(l.window).Sub(now)
	}
	return 0
}

func (l *loginLimiter) failure(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.global = append(l.global, now)
	record := l.perIP[ip]
	if record == nil {
		record = &loginRecord{}
		l.perIP[ip] = record
	}
	record.failures++
	record.last = now
	if over := record.failures - l.freeTries; over > 0 {
		delay := l.baseDelay << min(over-1, 10)
		if delay > l.maxDelay || delay <= 0 {
			delay = l.maxDelay
		}
		record.until = now.Add(delay)
	}
}

func (l *loginLimiter) success(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.perIP, ip)
}

func (l *loginLimiter) prune(now time.Time) {
	cutoff := now.Add(-l.window)
	kept := l.global[:0]
	for _, at := range l.global {
		if at.After(cutoff) {
			kept = append(kept, at)
		}
	}
	l.global = kept
	for ip, record := range l.perIP {
		if record.last.Before(cutoff) && now.After(record.until) {
			delete(l.perIP, ip)
		}
	}
}
