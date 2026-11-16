// Command server is the GoGrab HTTP service: a single Go binary that embeds
// the built SvelteKit frontend and exposes the JSON API.
package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/time/rate"

	"github.com/timhasenkamp/gograb/internal/audit"
	"github.com/timhasenkamp/gograb/internal/clientip"
	"github.com/timhasenkamp/gograb/internal/config"
	"github.com/timhasenkamp/gograb/internal/db"
	"github.com/timhasenkamp/gograb/internal/handlers"
	"github.com/timhasenkamp/gograb/internal/notify"
	"github.com/timhasenkamp/gograb/internal/ratelimit"
	"github.com/timhasenkamp/gograb/internal/session"
	gogwebauthn "github.com/timhasenkamp/gograb/internal/webauthn"
	"github.com/timhasenkamp/gograb/web"
)

func main() {
	// Subcommands. Loaded config + db url are shared between all of them.
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "migrate", "prune-audit":
			if _, err := config.LoadDotEnv(); err != nil {
				fmt.Fprintln(os.Stderr, "fatal: dotenv:", err)
				os.Exit(1)
			}
			cfg, err := config.Load()
			if err != nil {
				fmt.Fprintln(os.Stderr, "fatal: config:", err)
				os.Exit(1)
			}
			log := newLogger(cfg.LogLevel)
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			var err2 error
			switch os.Args[1] {
			case "migrate":
				action := ""
				if len(os.Args) > 2 {
					action = os.Args[2]
				}
				err2 = runMigrateCommand(ctx, action, log, cfg.DatabaseURL)
			case "prune-audit":
				err2 = runPruneAuditCommand(ctx, os.Args[2:], log, cfg.DatabaseURL)
			}
			if err2 != nil {
				fmt.Fprintln(os.Stderr, "fatal:", os.Args[1]+":", err2)
				os.Exit(1)
			}
			return
		}
	}

	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "fatal:", err)
		os.Exit(1)
	}
}

func run() error {
	// Auto-load .env in the working directory so `go run` and `./gograb`
	// pick up local config without an external loader. Real env vars take
	// precedence; the file is optional.
	dotenvPath, dotenvErr := config.LoadDotEnv()

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := newLogger(cfg.LogLevel)
	if dotenvErr != nil {
		log.Warn("dotenv parse error", "err", dotenvErr)
	} else if dotenvPath != "" {
		log.Info("loaded .env", "path", dotenvPath)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("connect db: %w", err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return fmt.Errorf("ping db: %w", err)
	}
	if cfg.MigrateOnBoot {
		log.Info("applying migrations (GOGRAB_MIGRATE_ON_BOOT=1)")
		if err := runMigrations(ctx, pool, log); err != nil {
			return fmt.Errorf("migrate on boot: %w", err)
		}
		log.Info("migrations applied")
	}
	queries := db.New(pool)

	var notifier notify.Notifier = notify.Nop{}
	if cfg.NotifyWebhookURL != "" {
		notifier = notify.NewWebhook(cfg.NotifyWebhookURL, cfg.NotifyWebhookTimeout, log)
		log.Info("notify webhook enabled")
	}

	auditLog := audit.New(queries, log)
	deps := handlers.New(queries, notifier, auditLog, log, cfg.DefaultTTL, cfg.MaxCiphertextBytes)
	deps.WithBranding(handlers.Branding{
		Name:    cfg.BrandName,
		LogoURL: cfg.BrandLogoURL,
		Color:   cfg.BrandColor,
	})

	waSvc, err := gogwebauthn.New(gogwebauthn.Config{
		RPDisplayName: cfg.RPDisplayName,
		RPID:          cfg.RPID,
		RPOrigins:     cfg.RPOrigins,
		SessionSecret: cfg.SessionSecret,
	})
	if err != nil {
		return fmt.Errorf("init webauthn: %w", err)
	}
	deps.WithAuth(&handlers.AuthDeps{WebAuthn: waSvc})
	log.Info("webauthn ready", "rp_id", cfg.RPID, "origins", cfg.RPOrigins)

	sessMgr, err := session.NewManager(cfg.SessionSecret, cfg.CookieSecure)
	if err != nil {
		return fmt.Errorf("init session manager: %w", err)
	}
	deps.WithSession(&handlers.SessionDeps{
		Manager: sessMgr,
		Signup: handlers.SignupPolicy{
			Open:        cfg.AllowSignup,
			InviteToken: cfg.SignupInviteToken,
		},
	})
	log.Info("session manager ready",
		"cookie_secure", cfg.CookieSecure,
		"signup_open", cfg.AllowSignup,
		"signup_invite_required", cfg.SignupInviteToken != "",
		"trusted_proxies", len(cfg.TrustedProxies),
	)
	if cfg.SessionSecretGenerated && cfg.DevUser == "" {
		log.Warn("GOGRAB_SESSION_SECRET unset: using a random per-process key; all sessions end on restart")
	}
	if cfg.AllowSignup && cfg.SignupInviteToken == "" {
		log.Warn("GOGRAB_SIGNUP_ENABLED=true without GOGRAB_SIGNUP_TOKEN: anyone can create an operator account")
	}
	if len(cfg.TrustedProxies) == 0 {
		log.Info("no GOGRAB_TRUSTED_PROXY_CIDRS: X-Forwarded-For ignored, using TCP peer address for rate limits and audit")
	}

	mux := buildRouter(cfg, deps, log)
	resolver := clientip.NewResolver(cfg.TrustedProxies)

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           resolver.Middleware(handlers.SecurityHeaders(withRequestLog(log, mux))),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	// expiry sweeper
	go expirySweeper(ctx, queries, log)

	errCh := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", cfg.ListenAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case <-ctx.Done():
		log.Info("shutdown signal received")
	case err := <-errCh:
		return err
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err = srv.Shutdown(shutdownCtx)
	auditLog.Wait() // flush in-flight audit inserts before the pool closes
	return err
}

func buildRouter(cfg config.Config, deps *handlers.Deps, log *slog.Logger) http.Handler {
	mux := http.NewServeMux()

	// --- public API (rate-limited + scan-backoff, unauthenticated) ---
	publicRL := ratelimit.New(rate.Limit(float64(cfg.RatePerMin)/60.0), cfg.RateBurst)
	notFoundBackoff := handlers.NewNotFoundTracker()
	publicMW := chain(publicRL.Middleware(clientip.String), notFoundBackoff.Middleware)

	mux.Handle("GET /api/requests/{token}/meta", publicMW(http.HandlerFunc(deps.PublicMeta)))
	mux.Handle("POST /api/requests/{token}/submit", publicMW(http.HandlerFunc(deps.PublicSubmit)))

	// --- admin API (session cookie) ---
	var admin func(http.Handler) http.Handler
	if cfg.DevUser != "" {
		log.Warn("DEV MODE: admin endpoints bypass auth, fixed dev user", "user", cfg.DevUser)
		admin = chain(deps.DevSessionMiddleware(cfg.DevUser, cfg.DevUser+"@local"))
	} else {
		admin = chain(deps.SessionMiddleware(true))
	}

	mux.Handle("GET /api/admin/requests", admin(http.HandlerFunc(deps.AdminList)))
	mux.Handle("POST /api/admin/requests", admin(http.HandlerFunc(deps.AdminCreate)))
	mux.Handle("GET /api/admin/requests/{id}", admin(http.HandlerFunc(deps.AdminGet)))
	mux.Handle("POST /api/admin/requests/{id}/retrieve", admin(http.HandlerFunc(deps.AdminRetrieve)))
	mux.Handle("DELETE /api/admin/requests/{id}", admin(http.HandlerFunc(deps.AdminDelete)))

	// Adding more authenticators after the initial signup — session required.
	mux.Handle("GET /api/admin/auth/status", admin(http.HandlerFunc(deps.AuthStatus)))
	mux.Handle("POST /api/admin/auth/register/begin", admin(http.HandlerFunc(deps.AuthRegisterBegin)))
	mux.Handle("POST /api/admin/auth/register/finish", admin(http.HandlerFunc(deps.AuthRegisterFinish)))
	mux.Handle("GET /api/admin/auth/credentials", admin(http.HandlerFunc(deps.AuthListCredentials)))
	mux.Handle("DELETE /api/admin/auth/credentials/{id}", admin(http.HandlerFunc(deps.AuthDeleteCredential)))
	mux.Handle("POST /api/admin/auth/logout", admin(http.HandlerFunc(deps.AuthLogout)))

	// Login + signup — unauthenticated, rate-limited per client IP.
	signupRL := ratelimit.New(rate.Limit(float64(cfg.SignupRatePerHour)/3600.0), cfg.SignupRatePerHour,
		ratelimit.WithTTL(2*time.Hour)).Middleware(clientip.String)
	loginRL := ratelimit.New(rate.Limit(float64(cfg.LoginRatePerMin)/60.0), cfg.LoginRatePerMin).
		Middleware(clientip.String)
	mux.Handle("POST /api/admin/auth/login/begin", loginRL(http.HandlerFunc(deps.AuthLoginBegin)))
	mux.Handle("POST /api/admin/auth/login/finish", loginRL(http.HandlerFunc(deps.AuthLoginFinish)))
	mux.Handle("GET /api/admin/auth/signup/status", loginRL(http.HandlerFunc(deps.AuthSignupStatus)))
	mux.Handle("POST /api/admin/auth/signup/begin", signupRL(http.HandlerFunc(deps.AuthSignupBegin)))
	mux.Handle("POST /api/admin/auth/signup/finish", signupRL(http.HandlerFunc(deps.AuthSignupFinish)))
	mux.Handle("POST /api/admin/auth/signup/set-master", admin(http.HandlerFunc(deps.AuthSignupSetMaster)))

	mux.Handle("GET /api/admin/audit", admin(http.HandlerFunc(deps.AdminAudit)))

	// --- healthcheck ---
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	// --- static frontend (everything else) ---
	mux.Handle("/", spaHandler(log))
	return mux
}

// spaHandler serves the embedded SvelteKit output with an index.html fallback
// for client-side routes (/admin/*, /r/*). API and /healthz are handled by
// more-specific patterns above.
func spaHandler(log *slog.Logger) http.Handler {
	// The distroless image has no /etc/mime.types; register the PWA manifest
	// type explicitly so it is not served as text/plain.
	if err := mime.AddExtensionType(".webmanifest", "application/manifest+json"); err != nil {
		log.Warn("register mime type", "err", err)
	}
	sub, err := fs.Sub(web.FS, "build")
	if err != nil {
		log.Error("embed sub", "err", err)
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "frontend not embedded", http.StatusInternalServerError)
		})
	}

	fileServer := http.FileServer(http.FS(sub))
	indexBytes, indexErr := fs.ReadFile(sub, "index.html")

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := strings.TrimPrefix(r.URL.Path, "/")
		if clean == "" {
			clean = "index.html"
		}
		if f, err := sub.Open(clean); err == nil {
			info, statErr := f.Stat()
			_ = f.Close()
			if statErr == nil && !info.IsDir() {
				fileServer.ServeHTTP(w, r)
				return
			}
		}
		// fallback to index.html for SPA routes
		if indexErr != nil {
			http.Error(w, "frontend not built", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(indexBytes)
	})
}

// --- middleware -----------------------------------------------------------

func chain(mws ...func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	return func(h http.Handler) http.Handler {
		for i := len(mws) - 1; i >= 0; i-- {
			h = mws[i](h)
		}
		return h
	}
}

func withRequestLog(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sr := &statusRecorder{ResponseWriter: w, status: 200}
		next.ServeHTTP(sr, r)
		log.Info("http",
			"method", r.Method,
			"path", r.URL.Path,
			"status", sr.status,
			"dur_ms", time.Since(start).Milliseconds(),
			"ip", clientip.String(r),
		)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// --- background jobs ------------------------------------------------------

func expirySweeper(ctx context.Context, q db.Querier, log *slog.Logger) {
	tick := time.NewTicker(5 * time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			n, err := q.ExpirePendingRequests(ctx)
			if err != nil {
				log.Warn("expire sweep failed", "err", err)
				continue
			}
			if n > 0 {
				log.Info("expired pending requests", "count", n)
			}
		}
	}
}

// --- logging --------------------------------------------------------------

func newLogger(level string) *slog.Logger {
	var lvl slog.Level
	switch strings.ToLower(level) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: lvl}))
}
