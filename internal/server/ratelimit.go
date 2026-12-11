package server

import (
	"sync"
	"time"
)

// windowLimiter is a fixed-window counter with TTL eviction. It deliberately
// avoids an extra module dependency and keeps memory bounded even when an
// attacker sends a different key on every request.
type windowLimiter struct {
	mu        sync.Mutex
	windows   map[string]*rateWindow
	limit     int
	window    time.Duration
	maxKeys   int
	lastPrune time.Time
}

type rateWindow struct {
	count int
	reset time.Time
}

// NewInMemoryRateLimiter returns the default fixed-window RateLimiter with TTL eviction.
func NewInMemoryRateLimiter(limit int, window time.Duration, maxKeys int) RateLimiter {
	return newWindowLimiter(limit, window, maxKeys)
}

func newWindowLimiter(limit int, window time.Duration, maxKeys int) *windowLimiter {
	if maxKeys < 0 {
		maxKeys = 0
	}
	return &windowLimiter{
		windows:   make(map[string]*rateWindow),
		limit:     limit,
		window:    window,
		maxKeys:   maxKeys,
		lastPrune: time.Now(),
	}
}

// Allow returns whether the request is permitted and, when denied, the
// number of seconds to send in Retry-After.
func (l *windowLimiter) Allow(key string, now time.Time) (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.limit <= 0 {
		retry := int(l.window.Seconds())
		if retry < 1 {
			retry = 1
		}
		return false, retry
	}

	w := l.windows[key]
	if w != nil && now.Before(w.reset) {
		if w.count >= l.limit {
			return false, retryAfterSeconds(now, w.reset)
		}
		w.count++
		return true, 0
	}

	l.pruneLocked(now, l.maxKeys)
	w = &rateWindow{count: 1, reset: now.Add(l.window)}
	if l.maxKeys > 0 {
		l.windows[key] = w
	}
	return true, 0
}

// Check returns whether the key is currently permitted without recording a hit.
func (l *windowLimiter) Check(key string, now time.Time) (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.limit <= 0 {
		retry := int(l.window.Seconds())
		if retry < 1 {
			retry = 1
		}
		return false, retry
	}
	w := l.windows[key]
	if w != nil && now.Before(w.reset) && w.count >= l.limit {
		return false, retryAfterSeconds(now, w.reset)
	}
	return true, 0
}

// Hit records an explicit hit (e.g. for a failed authentication or bad token attempt).
func (l *windowLimiter) Hit(key string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()

	w := l.windows[key]
	if w != nil && now.Before(w.reset) {
		w.count++
		return
	}
	l.pruneLocked(now, l.maxKeys)
	w = &rateWindow{count: 1, reset: now.Add(l.window)}
	if l.maxKeys > 0 {
		l.windows[key] = w
	}
}

func (l *windowLimiter) pruneLocked(now time.Time, maxKeys int) {
	if now.Sub(l.lastPrune) >= time.Minute || len(l.windows) >= maxKeys {
		for k, w := range l.windows {
			if !now.Before(w.reset) {
				delete(l.windows, k)
			}
		}
		for maxKeys > 0 && len(l.windows) >= maxKeys {
			// Evict the least-consumed bucket (lowest count, then earliest reset)
			// instead of an arbitrary map key, so a bucket that has reached its
			// limit is not silently reset by an attacker flooding new keys.
			var victim string
			first := true
			var victimCount int
			var victimReset time.Time
			for k, w := range l.windows {
				if first || w.count < victimCount || (w.count == victimCount && w.reset.Before(victimReset)) {
					victim = k
					victimCount = w.count
					victimReset = w.reset
					first = false
				}
			}
			if victim == "" {
				break
			}
			delete(l.windows, victim)
		}
		l.lastPrune = now
	}
}

func retryAfterSeconds(now, reset time.Time) int {
	retry := int(reset.Sub(now).Seconds()) + 1
	if retry < 1 {
		retry = 1
	}
	return retry
}
