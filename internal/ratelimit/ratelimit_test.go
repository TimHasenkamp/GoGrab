package ratelimit

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/time/rate"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newTestLimiter(r rate.Limit, burst int, ttl time.Duration) (*Limiter, *fakeClock) {
	clk := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	l := New(r, burst, WithTTL(ttl), withClock(clk.now))
	return l, clk
}

func TestAllow_BurstThenDeny(t *testing.T) {
	l, _ := newTestLimiter(rate.Every(time.Hour), 3, time.Hour)
	for i := 0; i < 3; i++ {
		if !l.Allow("a") {
			t.Fatalf("request %d should pass within burst", i)
		}
	}
	if l.Allow("a") {
		t.Fatal("4th request should be limited")
	}
	if !l.Allow("b") {
		t.Fatal("other key must have its own bucket")
	}
}

func TestAllow_RefillsOverTime(t *testing.T) {
	l, clk := newTestLimiter(rate.Every(time.Minute), 1, time.Hour)
	if !l.Allow("a") || l.Allow("a") {
		t.Fatal("expected allow then deny")
	}
	clk.advance(time.Minute)
	if !l.Allow("a") {
		t.Fatal("bucket should refill after one interval")
	}
}

func TestEvictsIdleKeys(t *testing.T) {
	l, clk := newTestLimiter(rate.Every(time.Second), 1, 10*time.Minute)
	for _, k := range []string{"a", "b", "c"} {
		l.Allow(k)
	}
	if n := l.Len(); n != 3 {
		t.Fatalf("Len = %d, want 3", n)
	}
	clk.advance(5 * time.Minute)
	l.Allow("c") // keeps c fresh
	clk.advance(6 * time.Minute)
	l.Allow("d") // triggers sweep: a,b idle 11m (> ttl), c idle 6m
	if n := l.Len(); n != 2 {
		t.Fatalf("after sweep Len = %d, want 2 (c, d)", n)
	}
}

func TestMaxKeysBound(t *testing.T) {
	clk := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	l := New(rate.Every(time.Second), 1, WithTTL(time.Hour), WithMaxKeys(100), withClock(clk.now))
	for i := 0; i < 1000; i++ {
		l.Allow(string(rune('a'+i%26)) + string(rune(i)))
	}
	if n := l.Len(); n > 100 {
		t.Fatalf("Len = %d, must never exceed MaxKeys", n)
	}
}

func TestMiddleware(t *testing.T) {
	l, _ := newTestLimiter(rate.Every(time.Hour), 1, time.Hour)
	key := func(r *http.Request) string { return r.Header.Get("X-Key") }
	h := l.Middleware(key)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))

	do := func(k string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		req.Header.Set("X-Key", k)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	if rec := do("x"); rec.Code != http.StatusNoContent {
		t.Fatalf("first: %d", rec.Code)
	}
	rec := do("x")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second: %d, want 429", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("429 must carry Retry-After")
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
}
