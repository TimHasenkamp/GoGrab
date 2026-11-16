// Package config parses environment variables into a typed Config struct.
// Called once from main; the result is passed explicitly — no globals.
package config

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/timhasenkamp/gograb/internal/clientip"
)

// LoadDotEnv looks for a `.env` file in the current working directory and
// imports KEY=VALUE lines into the process environment. Existing env vars are
// NOT overwritten — the real environment always wins. Comments (#) and blank
// lines are skipped. Surrounding ASCII quotes are stripped from the value.
//
// Returns the path that was loaded (empty if no .env was found) and any
// parse error.
func LoadDotEnv() (string, error) {
	const path = ".env"
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	defer f.Close()

	s := bufio.NewScanner(f)
	lineno := 0
	for s.Scan() {
		lineno++
		line := strings.TrimSpace(s.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			return path, fmt.Errorf(".env:%d: not a KEY=VALUE line", lineno)
		}
		key := strings.TrimSpace(line[:eq])
		val := strings.TrimSpace(line[eq+1:])
		// strip inline trailing comment if value isn't quoted
		if !strings.HasPrefix(val, `"`) && !strings.HasPrefix(val, `'`) {
			if hash := strings.Index(val, " #"); hash >= 0 {
				val = strings.TrimSpace(val[:hash])
			}
		}
		// strip matched surrounding quotes
		if len(val) >= 2 {
			if (val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'') {
				val = val[1 : len(val)-1]
			}
		}
		if _, set := os.LookupEnv(key); set {
			continue // never overwrite real env
		}
		_ = os.Setenv(key, val)
	}
	if err := s.Err(); err != nil {
		return path, err
	}
	return path, nil
}

type Config struct {
	ListenAddr           string
	PublicBaseURL        string
	LogLevel             string
	DatabaseURL          string
	DefaultTTL           time.Duration
	MaxCiphertextBytes   int
	RatePerMin           int
	RateBurst            int
	NotifyWebhookURL     string
	NotifyWebhookTimeout time.Duration
	DevUser              string // empty unless GOGRAB_DEV_USER is set
	MigrateOnBoot        bool   // GOGRAB_MIGRATE_ON_BOOT=1 → goose up before listening
	AllowSignup          bool   // GOGRAB_SIGNUP_ENABLED — open self-signup for anyone. Default false: only the first account (bootstrap) can sign up.
	SignupInviteToken    string // GOGRAB_SIGNUP_TOKEN — if set, required for every signup (incl. bootstrap). Min 16 chars.
	CookieSecure         bool   // GOGRAB_COOKIE_SECURE — sets Secure flag on session cookie. Default true; flip off for plain-HTTP local dev.
	SignupRatePerHour    int    // per-IP signup attempts allowed per hour (default 3)
	LoginRatePerMin      int    // per-IP login attempts allowed per minute (default 10)

	// TrustedProxies lists peers whose X-Forwarded-For is honoured
	// (GOGRAB_TRUSTED_PROXY_CIDRS). Empty = use the TCP peer address only.
	TrustedProxies []netip.Prefix

	// WebAuthn / session unlock
	RPDisplayName string   // "GoGrab"
	RPID          string   // e.g. "gograb.example.com" or "localhost" for dev
	RPOrigins     []string // e.g. ["https://gograb.example.com"] or dev origins
	SessionSecret []byte   // 32 random bytes for WebAuthn session-token AES key
	// SessionSecretGenerated is true when GOGRAB_SESSION_SECRET was unset and
	// a random per-process key is used: all sessions die on restart.
	SessionSecretGenerated bool

	// Branding shown on the public /r/{token} page. Operator-configured so the
	// customer sees a name they recognise instead of "GoGrab".
	BrandName    string // defaults to "GoGrab"
	BrandLogoURL string // optional; empty disables the logo image
	BrandColor   string // optional hex (#0f172a default); accent for headings/buttons
}

func Load() (Config, error) {
	c := Config{
		ListenAddr:       env("GOGRAB_LISTEN_ADDR", ":8080"),
		PublicBaseURL:    env("GOGRAB_PUBLIC_BASE_URL", "http://localhost:8080"),
		LogLevel:         env("GOGRAB_LOG_LEVEL", "info"),
		DatabaseURL:      env("GOGRAB_DATABASE_URL", ""),
		NotifyWebhookURL: env("GOGRAB_NOTIFY_WEBHOOK_URL", ""),
		DevUser:          env("GOGRAB_DEV_USER", ""),
	}
	var err error
	if c.MigrateOnBoot, err = envBool("GOGRAB_MIGRATE_ON_BOOT", false); err != nil {
		return c, err
	}
	if c.AllowSignup, err = envBool("GOGRAB_SIGNUP_ENABLED", false); err != nil {
		return c, err
	}
	c.SignupInviteToken = os.Getenv("GOGRAB_SIGNUP_TOKEN")
	if c.SignupInviteToken != "" && len(c.SignupInviteToken) < 16 {
		return c, fmt.Errorf("GOGRAB_SIGNUP_TOKEN: must be at least 16 characters")
	}
	if c.TrustedProxies, err = clientip.ParseCIDRs(os.Getenv("GOGRAB_TRUSTED_PROXY_CIDRS")); err != nil {
		return c, fmt.Errorf("GOGRAB_TRUSTED_PROXY_CIDRS: %w", err)
	}
	if c.LoginRatePerMin, err = envInt("GOGRAB_LOGIN_RATE_PER_MIN", 10); err != nil {
		return c, err
	}
	if c.CookieSecure, err = envBool("GOGRAB_COOKIE_SECURE", true); err != nil {
		return c, err
	}
	if c.SignupRatePerHour, err = envInt("GOGRAB_SIGNUP_RATE_PER_HOUR", 3); err != nil {
		return c, err
	}
	hours, err := envInt("GOGRAB_DEFAULT_TTL_HOURS", 72)
	if err != nil {
		return c, err
	}
	c.DefaultTTL = time.Duration(hours) * time.Hour
	if c.MaxCiphertextBytes, err = envInt("GOGRAB_MAX_CIPHERTEXT_BYTES", 65536); err != nil {
		return c, err
	}
	if c.RatePerMin, err = envInt("GOGRAB_RATE_PER_MIN", 20); err != nil {
		return c, err
	}
	if c.RateBurst, err = envInt("GOGRAB_RATE_BURST", 5); err != nil {
		return c, err
	}
	secs, err := envInt("GOGRAB_NOTIFY_WEBHOOK_TIMEOUT_SECONDS", 5)
	if err != nil {
		return c, err
	}
	c.NotifyWebhookTimeout = time.Duration(secs) * time.Second

	// WebAuthn relying party. RPID must match the registrable domain. For dev
	// (vite at localhost:5173 proxying to :8080) RPID="localhost" works.
	c.RPDisplayName = env("GOGRAB_RP_DISPLAY_NAME", "GoGrab")
	c.RPID = env("GOGRAB_RP_ID", "localhost")
	if origins := env("GOGRAB_RP_ORIGINS", "http://localhost:5173,http://localhost:8080"); origins != "" {
		for _, o := range strings.Split(origins, ",") {
			o = strings.TrimSpace(o)
			if o != "" {
				c.RPOrigins = append(c.RPOrigins, o)
			}
		}
	}

	// 32-byte session secret. If unset, a random one is generated per process —
	// in-flight WebAuthn ceremonies don't survive a restart, which is fine
	// because the begin/finish window is seconds long.
	if v := os.Getenv("GOGRAB_SESSION_SECRET"); v != "" {
		raw, err := base64.RawURLEncoding.DecodeString(v)
		if err != nil {
			raw, err = base64.StdEncoding.DecodeString(v)
		}
		if err != nil {
			return c, fmt.Errorf("GOGRAB_SESSION_SECRET: invalid base64: %w", err)
		}
		if len(raw) != 32 {
			return c, fmt.Errorf("GOGRAB_SESSION_SECRET: need 32 bytes, got %d", len(raw))
		}
		c.SessionSecret = raw
	} else {
		c.SessionSecretGenerated = true
		c.SessionSecret = make([]byte, 32)
		if _, err := rand.Read(c.SessionSecret); err != nil {
			return c, fmt.Errorf("gen session secret: %w", err)
		}
	}

	// Branding — all optional, with safe defaults.
	c.BrandName = env("GOGRAB_BRAND_NAME", "GoGrab")
	c.BrandLogoURL = env("GOGRAB_BRAND_LOGO_URL", "")
	c.BrandColor = env("GOGRAB_BRAND_COLOR", "")

	if c.DatabaseURL == "" {
		return c, fmt.Errorf("GOGRAB_DATABASE_URL is required")
	}
	// GOGRAB_DEV_USER disables authentication entirely. Refuse to start if
	// the instance is clearly a real (https) deployment.
	if c.DevUser != "" && strings.HasPrefix(strings.ToLower(c.PublicBaseURL), "https://") {
		return c, fmt.Errorf("GOGRAB_DEV_USER disables all authentication and must not be set when GOGRAB_PUBLIC_BASE_URL is https")
	}
	return c, nil
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) (int, error) {
	v := os.Getenv(k)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("env %s: %w", k, err)
	}
	return n, nil
}

func envBool(k string, def bool) (bool, error) {
	v := os.Getenv(k)
	if v == "" {
		return def, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, fmt.Errorf("env %s: %w", k, err)
	}
	return b, nil
}
