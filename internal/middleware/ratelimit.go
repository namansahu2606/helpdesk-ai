package middleware

import (
	"math"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/namansahu2606/helpdesk-ai/internal/apperr"
)

// RateLimiter is a sliding-window limiter: each key (a client IP) may make
// at most limit requests in any window. It is in memory, which suits one
// API instance; several instances would need a shared store such as Redis.
type RateLimiter struct {
	mu        sync.Mutex
	limit     int
	window    time.Duration
	hits      map[string][]time.Time
	lastSweep time.Time
	now       func() time.Time
}

// NewRateLimiter allows limit requests per window for each key.
func NewRateLimiter(limit int, window time.Duration) *RateLimiter {
	return &RateLimiter{limit: limit, window: window, hits: map[string][]time.Time{}, now: time.Now}
}

// Allow records a request for key. When the limit is reached it returns
// false and how long until the oldest request leaves the window.
func (l *RateLimiter) Allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	cutoff := now.Add(-l.window)

	// Forget idle clients once per window, so the map cannot grow without
	// bound from many one-off IPs.
	if now.Sub(l.lastSweep) > l.window {
		for k, times := range l.hits {
			if !times[len(times)-1].After(cutoff) {
				delete(l.hits, k)
			}
		}
		l.lastSweep = now
	}

	times := l.hits[key]
	i := 0
	for i < len(times) && !times[i].After(cutoff) {
		i++
	}
	times = times[i:]

	if len(times) >= l.limit {
		l.hits[key] = times
		return false, times[0].Add(l.window).Sub(now)
	}
	l.hits[key] = append(times, now)
	return true, 0
}

// Middleware rejects requests over the limit with 429 RATE_LIMITED and a
// Retry-After header, keyed by client IP.
func (l *RateLimiter) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		ok, retryAfter := l.Allow(c.ClientIP())
		if !ok {
			c.Header("Retry-After", strconv.Itoa(int(math.Ceil(retryAfter.Seconds()))))
			_ = c.Error(apperr.RateLimited("Too many requests, try again later"))
			c.Abort()
			return
		}
		c.Next()
	}
}
