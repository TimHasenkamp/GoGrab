package audit

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/timhasenkamp/gograb/internal/clientip"
	"github.com/timhasenkamp/gograb/internal/db"
)

// fakeQ embeds db.Querier so only the method we exercise needs to be set.
// Calls to any other method will nil-deref panic — that's the desired
// "loud failure" if a test accidentally hits a path we didn't expect.
type fakeQ struct {
	db.Querier
	inserts atomic.Int32
	last    db.InsertAuditLogParams
	err     error
}

func (f *fakeQ) InsertAuditLog(_ context.Context, arg db.InsertAuditLogParams) error {
	f.inserts.Add(1)
	f.last = arg
	return f.err
}

func newLogger(buf *bytes.Buffer) *slog.Logger {
	if buf == nil {
		return slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelWarn}))
}

func TestLogger_InsertHappyPath(t *testing.T) {
	fq := &fakeQ{}
	l := New(fq, newLogger(nil))

	req := httptest.NewRequest("POST", "/test", nil)
	req.RemoteAddr = "10.0.0.5:55555"
	req.Header.Set("User-Agent", "test-agent/1.0")
	rid := uuid.New()
	opid := uuid.New()

	// Call the unexported synchronous insert directly so we don't have to race
	// with the background goroutine that Log() spawns.
	l.insert(context.Background(), build(Entry{
		Actor: "operator:alice", Action: "request.create",
		RequestID: &rid, OperatorID: &opid, Request: req,
		Metadata: map[string]any{"description": "x"},
	}))

	if got := fq.inserts.Load(); got != 1 {
		t.Fatalf("inserts = %d, want 1", got)
	}
	if fq.last.Actor != "operator:alice" || fq.last.Action != "request.create" {
		t.Errorf("actor/action mismatch: %+v", fq.last)
	}
	if fq.last.Ip == nil || fq.last.Ip.String() != "10.0.0.5" {
		t.Errorf("ip mismatch: %v", fq.last.Ip)
	}
	if fq.last.UserAgent == nil || *fq.last.UserAgent != "test-agent/1.0" {
		t.Errorf("user-agent mismatch: %v", fq.last.UserAgent)
	}
}

func TestLogger_InsertSwallowsDBError(t *testing.T) {
	buf := &bytes.Buffer{}
	fq := &fakeQ{err: errors.New("boom")}
	l := New(fq, newLogger(buf))

	// insert should not panic and should log a warning.
	l.insert(context.Background(), build(Entry{Actor: "x", Action: "y"}))

	if fq.inserts.Load() != 1 {
		t.Errorf("expected insert call even on error path")
	}
	if !bytes.Contains(buf.Bytes(), []byte("audit insert failed")) {
		t.Errorf("expected warning log, got: %s", buf.String())
	}
}

func TestLogger_IgnoresSpoofedXForwardedForWithoutResolver(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "198.51.100.1:1"
	req.Header.Set("X-Forwarded-For", "6.6.6.6")

	p := build(Entry{Actor: "customer", Action: "request.submit", Request: req})

	if p.Ip == nil || p.Ip.String() != "198.51.100.1" {
		t.Errorf("expected RemoteAddr, got %v", p.Ip)
	}
}

func TestLogger_UsesResolvedClientIP(t *testing.T) {
	trusted, _ := clientip.ParseCIDRs("127.0.0.0/8")
	rv := clientip.NewResolver(trusted)
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "127.0.0.1:1" // Traefik
	req.Header.Set("X-Forwarded-For", "6.6.6.6, 203.0.113.42")

	var p db.InsertAuditLogParams
	rv.Middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		p = build(Entry{Actor: "customer", Action: "request.submit", Request: r})
	})).ServeHTTP(httptest.NewRecorder(), req)

	if p.Ip == nil || p.Ip.String() != "203.0.113.42" {
		t.Errorf("expected right-most untrusted hop, got %v", p.Ip)
	}
}

func TestLogger_TruncatesLongUserAgent(t *testing.T) {
	tests := []struct {
		name string
		ua   string
	}{
		{"ascii", strings.Repeat("A", 500)},
		{"multibyte straddling the limit", strings.Repeat("A", 255) + "üüüü"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/", nil)
			req.Header.Set("User-Agent", tt.ua)

			p := build(Entry{Actor: "x", Action: "y", Request: req})

			if p.UserAgent == nil || len(*p.UserAgent) > 256 || !utf8.ValidString(*p.UserAgent) {
				t.Fatalf("bad UA: %v", p.UserAgent)
			}
		})
	}
}

func TestLogger_LogDoesNotTouchRequestAfterReturn(t *testing.T) {
	fq := &fakeQ{}
	l := New(fq, newLogger(nil))
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("User-Agent", "before")

	l.Log(context.Background(), Entry{Actor: "x", Action: "y", Request: req})
	req.Header.Set("User-Agent", "after") // handler returned; request is recycled

	l.Wait()
	if fq.last.UserAgent == nil || *fq.last.UserAgent != "before" {
		t.Fatalf("UA must be captured synchronously, got %v", fq.last.UserAgent)
	}
}
