package config

import (
	"net/netip"
	"strings"
	"testing"
)

func setBase(t *testing.T) {
	t.Helper()
	t.Setenv("GOGRAB_DATABASE_URL", "postgres://x")
}

func TestLoad_SecurityDefaults(t *testing.T) {
	setBase(t)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.AllowSignup {
		t.Error("open signup must be OFF by default (only first-account bootstrap)")
	}
	if c.SignupInviteToken != "" {
		t.Error("no invite token by default")
	}
	if len(c.TrustedProxies) != 0 {
		t.Error("no proxy is trusted by default")
	}
	if c.LoginRatePerMin <= 0 {
		t.Error("login must be rate limited by default")
	}
	if !c.CookieSecure {
		t.Error("cookies must be Secure by default")
	}
}

func TestLoad_TrustedProxies(t *testing.T) {
	setBase(t)
	t.Setenv("GOGRAB_TRUSTED_PROXY_CIDRS", "172.16.0.0/12, 127.0.0.1")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(c.TrustedProxies) != 2 || !c.TrustedProxies[1].Contains(netip.MustParseAddr("127.0.0.1")) {
		t.Fatalf("TrustedProxies = %v", c.TrustedProxies)
	}
}

func TestLoad_Errors(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantSub string
	}{
		{"bad cidr", map[string]string{"GOGRAB_TRUSTED_PROXY_CIDRS": "nope"}, "GOGRAB_TRUSTED_PROXY_CIDRS"},
		{"short invite token", map[string]string{"GOGRAB_SIGNUP_TOKEN": "short"}, "GOGRAB_SIGNUP_TOKEN"},
		{
			"dev user on https deployment",
			map[string]string{"GOGRAB_DEV_USER": "dev", "GOGRAB_PUBLIC_BASE_URL": "https://grab.example.com"},
			"GOGRAB_DEV_USER",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setBase(t)
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), tt.wantSub) {
				t.Fatalf("err = %v, want mention of %s", err, tt.wantSub)
			}
		})
	}
}

func TestLoad_DevUserOnLocalhostIsFine(t *testing.T) {
	setBase(t)
	t.Setenv("GOGRAB_DEV_USER", "dev")
	if _, err := Load(); err != nil {
		t.Fatalf("dev user on default http://localhost must be allowed: %v", err)
	}
}

func TestLoad_SessionSecretGeneratedFlag(t *testing.T) {
	setBase(t)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !c.SessionSecretGenerated || len(c.SessionSecret) != 32 {
		t.Fatalf("generated=%v len=%d", c.SessionSecretGenerated, len(c.SessionSecret))
	}
	t.Setenv("GOGRAB_SESSION_SECRET", strings.Repeat("A", 43)) // 32 bytes base64url
	c, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.SessionSecretGenerated {
		t.Fatal("explicit secret must not be flagged as generated")
	}
}
