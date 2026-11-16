package clientip

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func mustCIDRs(t *testing.T, s string) []netip.Prefix {
	t.Helper()
	p, err := ParseCIDRs(s)
	if err != nil {
		t.Fatalf("ParseCIDRs(%q): %v", s, err)
	}
	return p
}

func TestParseCIDRs(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantLen int
		wantErr bool
	}{
		{"empty", "", 0, false},
		{"whitespace only", "  ,  ", 0, false},
		{"single cidr", "172.16.0.0/12", 1, false},
		{"list with spaces", "172.16.0.0/12, 127.0.0.0/8 ,::1/128", 3, false},
		{"bare ipv4 becomes /32", "10.0.0.1", 1, false},
		{"bare ipv6 becomes /128", "::1", 1, false},
		{"garbage", "not-an-ip", 0, true},
		{"bad mask", "10.0.0.0/99", 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseCIDRs(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if len(got) != tt.wantLen {
				t.Fatalf("len = %d, want %d (%v)", len(got), tt.wantLen, got)
			}
		})
	}

	p := mustCIDRs(t, "10.0.0.1")
	if !p[0].Contains(netip.MustParseAddr("10.0.0.1")) || p[0].Contains(netip.MustParseAddr("10.0.0.2")) {
		t.Fatalf("bare IP should be a single-host prefix, got %v", p[0])
	}
}

func TestResolve(t *testing.T) {
	proxies := "172.16.0.0/12,127.0.0.0/8"
	tests := []struct {
		name    string
		trusted string
		remote  string
		xff     []string // multiple header lines allowed
		want    string
	}{
		{"no proxies trusted ignores xff", "", "203.0.113.7:5555", []string{"1.2.3.4"}, "203.0.113.7"},
		{"untrusted peer ignores spoofed xff", proxies, "203.0.113.7:5555", []string{"1.2.3.4"}, "203.0.113.7"},
		{"trusted peer, no xff", proxies, "172.18.0.5:40000", nil, "172.18.0.5"},
		{"trusted peer, single hop", proxies, "172.18.0.5:40000", []string{"198.51.100.9"}, "198.51.100.9"},
		{"client-prepended spoof is ignored", proxies, "172.18.0.5:40000", []string{"6.6.6.6, 198.51.100.9"}, "198.51.100.9"},
		{"skips chained trusted proxies", proxies, "172.18.0.5:40000", []string{"198.51.100.9, 127.0.0.1, 172.20.0.2"}, "198.51.100.9"},
		{"multiple header lines are concatenated", proxies, "172.18.0.5:40000", []string{"6.6.6.6", "198.51.100.9"}, "198.51.100.9"},
		{"all hops trusted returns left-most", proxies, "172.18.0.5:40000", []string{"172.20.0.9, 127.0.0.1"}, "172.20.0.9"},
		{"garbage hop stops the walk", proxies, "172.18.0.5:40000", []string{"6.6.6.6, garbage, 172.20.0.2"}, "172.20.0.2"},
		{"ipv6 peer", "::1/128", "[::1]:8080", []string{"2001:db8::1"}, "2001:db8::1"},
		{"ipv4-mapped ipv6 peer is unmapped", proxies, "[::ffff:172.18.0.5]:1", []string{"198.51.100.9"}, "198.51.100.9"},
		{"xff with port", proxies, "172.18.0.5:1", []string{"198.51.100.9:1234"}, "198.51.100.9"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rv := NewResolver(mustCIDRs(t, tt.trusted))
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tt.remote
			for _, v := range tt.xff {
				req.Header.Add("X-Forwarded-For", v)
			}
			got := rv.Resolve(req)
			if got.String() != tt.want {
				t.Fatalf("Resolve = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMiddlewareAndString(t *testing.T) {
	rv := NewResolver(mustCIDRs(t, "172.16.0.0/12"))

	var seen string
	var ctxAddr netip.Addr
	var ok bool
	h := rv.Middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen = String(r)
		ctxAddr, ok = FromContext(r.Context())
	}))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "172.18.0.5:1"
	req.Header.Set("X-Forwarded-For", "6.6.6.6, 198.51.100.9")
	h.ServeHTTP(httptest.NewRecorder(), req)

	if seen != "198.51.100.9" || !ok || ctxAddr.String() != "198.51.100.9" {
		t.Fatalf("seen=%q ctx=%v ok=%v", seen, ctxAddr, ok)
	}
}

func TestString_WithoutMiddlewareNeverTrustsHeaders(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "203.0.113.7:5555"
	req.Header.Set("X-Forwarded-For", "1.2.3.4")
	if got := String(req); got != "203.0.113.7" {
		t.Fatalf("String = %q, want RemoteAddr host", got)
	}
	if _, ok := FromContext(req.Context()); ok {
		t.Fatal("FromContext should be empty without middleware")
	}
}

func TestString_UnparsableRemoteAddr(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "pipe"
	if got := String(req); got != "pipe" {
		t.Fatalf("String = %q, want raw RemoteAddr", got)
	}
}
