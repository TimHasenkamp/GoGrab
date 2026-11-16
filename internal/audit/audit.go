// Package audit writes append-only audit log entries for security-relevant
// actions: who did what, from which IP, with which user-agent, and when.
//
// All writes go through Logger.Log which is fire-and-forget on a background
// goroutine: a failed audit insert must never block or fail the operation
// being audited. The background insert uses a detached context so request
// cancellation doesn't cancel the audit write.
package audit

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/timhasenkamp/gograb/internal/clientip"
	"github.com/timhasenkamp/gograb/internal/db"
	"github.com/timhasenkamp/gograb/internal/textutil"
)

// Entry is the input to Logger.Log. Request is optional — when set, IP and
// User-Agent are extracted from it. Metadata is marshalled to JSONB.
type Entry struct {
	Actor      string
	Action     string
	RequestID  *uuid.UUID
	OperatorID *uuid.UUID
	Request    *http.Request
	Metadata   map[string]any
}

// Logger wraps the queries needed to insert audit rows.
type Logger struct {
	queries db.Querier
	log     *slog.Logger
	wg      sync.WaitGroup
}

func New(q db.Querier, log *slog.Logger) *Logger {
	return &Logger{queries: q, log: log}
}

// Log enqueues an audit entry. Returns immediately; insertion happens
// asynchronously. Failures are logged via slog and do not propagate.
//
// Everything derived from e.Request is captured synchronously: net/http may
// reuse the request once the handler returns.
func (l *Logger) Log(_ context.Context, e Entry) {
	p := build(e)
	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		l.insert(ctx, p)
	}()
}

// Wait blocks until all in-flight audit inserts have finished. Call it on
// shutdown before closing the DB pool.
func (l *Logger) Wait() { l.wg.Wait() }

// build converts an Entry into insert params. The client IP comes from
// clientip (resolved once per request with trusted-proxy rules); raw
// X-Forwarded-For is never consulted here.
func build(e Entry) db.InsertAuditLogParams {
	var ip *netip.Addr
	var ua *string
	if e.Request != nil {
		if addr := clientip.Addr(e.Request); addr.IsValid() {
			ip = &addr
		}
		if v := e.Request.UserAgent(); v != "" {
			s := textutil.Truncate(v, 256)
			ua = &s
		}
	}
	meta := []byte("{}")
	if len(e.Metadata) > 0 {
		if b, err := json.Marshal(e.Metadata); err == nil {
			meta = b
		}
	}
	return db.InsertAuditLogParams{
		Actor:      e.Actor,
		Action:     e.Action,
		RequestID:  e.RequestID,
		OperatorID: e.OperatorID,
		Ip:         ip,
		UserAgent:  ua,
		Metadata:   meta,
	}
}

func (l *Logger) insert(ctx context.Context, p db.InsertAuditLogParams) {
	if err := l.queries.InsertAuditLog(ctx, p); err != nil {
		l.log.Warn("audit insert failed", "err", err, "action", p.Action)
	}
}
