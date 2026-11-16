// Package ratelimit provides a keyed token-bucket limiter whose memory is
// bounded: idle keys are evicted after a TTL and the total number of tracked
// keys is capped, so a flood of distinct keys cannot exhaust memory.
package ratelimit

import (
	"net/http"
	"strconv"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const (
	defaultTTL     = 30 * time.Minute
	defaultMaxKeys = 100_000
)

type entry struct {
	lim      *rate.Limiter
	lastSeen time.Time
}

// Limiter is a set of per-key token buckets.
type Limiter struct {
	limit   rate.Limit
	burst   int
	ttl     time.Duration
	maxKeys int
	now     func() time.Time

	mu        sync.Mutex
	keys      map[string]*entry
	lastSweep time.Time
}

// Option configures a Limiter.
type Option func(*Limiter)

// WithTTL sets how long an idle key is remembered. A key evicted early only
// loses its debt, so the TTL should be at least one refill interval.
func WithTTL(d time.Duration) Option { return func(l *Limiter) { l.ttl = d } }

// WithMaxKeys caps the number of tracked keys. When full, the least recently
// seen key is dropped to make room.
func WithMaxKeys(n int) Option { return func(l *Limiter) { l.maxKeys = n } }

func withClock(now func() time.Time) Option { return func(l *Limiter) { l.now = now } }

// New creates a Limiter allowing r events/sec with the given burst per key.
func New(r rate.Limit, burst int, opts ...Option) *Limiter {
	l := &Limiter{
		limit:   r,
		burst:   burst,
		ttl:     defaultTTL,
		maxKeys: defaultMaxKeys,
		now:     time.Now,
		keys:    make(map[string]*entry),
	}
	for _, o := range opts {
		o(l)
	}
	l.lastSweep = l.now()
	return l
}

// Allow reports whether an event for key may happen now.
func (l *Limiter) Allow(key string) bool {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()

	if now.Sub(l.lastSweep) >= l.ttl/2 {
		l.sweepLocked(now)
	}
	e, ok := l.keys[key]
	if !ok {
		if len(l.keys) >= l.maxKeys {
			l.evictOldestLocked()
		}
		e = &entry{lim: rate.NewLimiter(l.limit, l.burst)}
		l.keys[key] = e
	}
	e.lastSeen = now
	return e.lim.AllowN(now, 1)
}

func (l *Limiter) sweepLocked(now time.Time) {
	for k, e := range l.keys {
		if now.Sub(e.lastSeen) > l.ttl {
			delete(l.keys, k)
		}
	}
	l.lastSweep = now
}

func (l *Limiter) evictOldestLocked() {
	var oldestKey string
	var oldest time.Time
	first := true
	for k, e := range l.keys {
		if first || e.lastSeen.Before(oldest) {
			oldestKey, oldest, first = k, e.lastSeen, false
		}
	}
	if !first {
		delete(l.keys, oldestKey)
	}
}

// Len returns the number of tracked keys.
func (l *Limiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.keys)
}

// Middleware rejects requests over the limit with 429 and a JSON body.
func (l *Limiter) Middleware(key func(*http.Request) string) func(http.Handler) http.Handler {
	retry := "60"
	if l.limit > 0 {
		if secs := int(1/float64(l.limit)) + 1; secs > 1 {
			retry = strconv.Itoa(secs)
		}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !l.Allow(key(r)) {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.Header().Set("Retry-After", retry)
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":"rate_limited","message":"too many requests"}`))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
