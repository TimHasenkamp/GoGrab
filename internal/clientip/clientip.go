// Package clientip resolves the real client address of an HTTP request.
//
// X-Forwarded-For is attacker-controlled unless the TCP peer is a proxy we
// trust: a reverse proxy such as Traefik *appends* the address it saw, so the
// left-most entries are whatever the client chose to send. Resolver therefore
// only consults X-Forwarded-For when RemoteAddr is inside a trusted CIDR, and
// then walks the header right-to-left, returning the first hop that is not
// itself a trusted proxy.
//
// The resolved address is stored on the request context by Middleware so that
// every consumer (rate limiters, 404 backoff, audit log, request log) sees the
// same value.
package clientip

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// Resolver turns a request into a client address.
type Resolver struct {
	trusted []netip.Prefix
}

// ParseCIDRs parses a comma-separated list of CIDRs or bare IPs. Empty input
// yields an empty list (= trust no proxy).
func ParseCIDRs(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.Contains(part, "/") {
			p, err := netip.ParsePrefix(part)
			if err != nil {
				return nil, fmt.Errorf("trusted proxy %q: %w", part, err)
			}
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(part)
		if err != nil {
			return nil, fmt.Errorf("trusted proxy %q: %w", part, err)
		}
		a = a.Unmap()
		out = append(out, netip.PrefixFrom(a, a.BitLen()))
	}
	return out, nil
}

// NewResolver builds a Resolver that trusts X-Forwarded-For only from peers
// inside one of the given prefixes.
func NewResolver(trusted []netip.Prefix) *Resolver {
	return &Resolver{trusted: trusted}
}

func (rv *Resolver) isTrusted(a netip.Addr) bool {
	for _, p := range rv.trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// Resolve returns the client address for r. The zero Addr is returned only
// if RemoteAddr itself cannot be parsed.
func (rv *Resolver) Resolve(r *http.Request) netip.Addr {
	peer, ok := parseHostPort(r.RemoteAddr)
	if !ok {
		return netip.Addr{}
	}
	if !rv.isTrusted(peer) {
		return peer
	}

	var hops []string
	for _, line := range r.Header.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(line, ",")...)
	}

	// Walk right-to-left. `last` is the closest-to-us address we have
	// verified so far; it is the answer if the chain ends or turns to garbage.
	last := peer
	for i := len(hops) - 1; i >= 0; i-- {
		a, ok := parseHop(hops[i])
		if !ok {
			return last
		}
		if !rv.isTrusted(a) {
			return a
		}
		last = a
	}
	return last
}

func parseHostPort(s string) (netip.Addr, bool) {
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().Unmap(), true
	}
	if a, err := netip.ParseAddr(s); err == nil {
		return a.Unmap(), true
	}
	return netip.Addr{}, false
}

func parseHop(s string) (netip.Addr, bool) {
	s = strings.TrimSpace(s)
	if a, ok := parseHostPort(s); ok {
		return a, true
	}
	// "[v6]" without port
	if host, _, err := net.SplitHostPort(s + ":0"); err == nil {
		if a, err := netip.ParseAddr(host); err == nil {
			return a.Unmap(), true
		}
	}
	return netip.Addr{}, false
}

type ctxKey struct{}

// Middleware resolves the client address once and stores it on the context.
func (rv *Resolver) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a := rv.Resolve(r); a.IsValid() {
			r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, a))
		}
		next.ServeHTTP(w, r)
	})
}

// FromContext returns the address stored by Middleware.
func FromContext(ctx context.Context) (netip.Addr, bool) {
	a, ok := ctx.Value(ctxKey{}).(netip.Addr)
	return a, ok
}

// Addr returns the resolved client address, falling back to RemoteAddr
// (never to headers) when Middleware is not in the chain.
func Addr(r *http.Request) netip.Addr {
	if a, ok := FromContext(r.Context()); ok {
		return a
	}
	a, _ := parseHostPort(r.RemoteAddr)
	return a
}

// String returns the resolved client address as a string key. Without
// Middleware in the chain it falls back to RemoteAddr (never to headers), so
// a misconfigured chain fails safe.
func String(r *http.Request) string {
	if a := Addr(r); a.IsValid() {
		return a.String()
	}
	return r.RemoteAddr
}
