# GoGrab

[![CI](https://github.com/timhasenkamp/gograb/actions/workflows/ci.yml/badge.svg)](https://github.com/timhasenkamp/gograb/actions/workflows/ci.yml)
[![CodeQL](https://github.com/timhasenkamp/gograb/actions/workflows/codeql.yml/badge.svg)](https://github.com/timhasenkamp/gograb/actions/workflows/codeql.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

Self-hosted, DSGVO-compliant **secret-request** service — the reverse of Yopass.

An operator creates a one-time *request link*, sends it to a customer, and the
customer enters a secret into a simple page. The secret is **encrypted in the
customer's browser** with a key the server never sees, retrievable exactly
once by the operator with a single WebAuthn tap (no link-juggling).

> ⚠️ **Alpha software, no external audit.** The crypto flow is documented and
> the dependencies are upstream-standard (`go-webauthn`, Web Crypto API), but
> nothing here has been independently reviewed. Use for low-to-moderate-stakes
> handoffs. Read [SECURITY.md](SECURITY.md) before deploying.

## How it works

```
   ┌───────────┐                                          ┌──────────────┐
   │ Operator  │  (1) generate AES-256 key in browser     │   Customer   │
   │ (browser) │  (2) wrap with master-KEK                │   (browser)  │
   └─────┬─────┘     post {wrapped_key, iv} to server     └──────┬───────┘
         │                                                       │
         │ (3) share URL: https://host/r/TOKEN#KEY ─────────────►│
         │                                                       │
         │                                       (4) encrypt secret with KEY
         │                                       (5) post {ciphertext, iv}
         │◄──────── server stores ciphertext ────────────────────┘
         │
   (6) WebAuthn-tap → master-KEK in memory
   (7) /retrieve → server returns {ciphertext, wrapped_key} then PURGES
   (8) browser unwraps key, decrypts, shows plaintext
```

The server holds wrapped material between submit and retrieve, nothing else.
A DB leak yields no plaintext. The operator unlocks the master-KEK once per
session via a hardware-bound WebAuthn-PRF tap; subsequent retrievals are
single-click.

## Stack

- Go 1.25 stdlib `net/http` with `http.ServeMux` pattern routing, `pgx/v5`,
  [`sqlc`](https://sqlc.dev/), [`goose`](https://github.com/pressly/goose)
- [`go-webauthn`](https://github.com/go-webauthn/webauthn) for the WebAuthn
  ceremonies; PRF extension for the operator unlock
- SvelteKit 2 with `adapter-static` + Svelte 5 Runes + TypeScript strict
- TailwindCSS for the admin SPA; vanilla scoped CSS for the public submit page
- Built-in WebAuthn signup/login — no external IDP, session via HMAC-signed cookie
- Distroless static container, multi-arch (linux/amd64 + linux/arm64)

## Project layout

```
cmd/server/          single Go binary, embeds web/build via go:embed
internal/audit/      append-only audit-log dispatcher
internal/auth/       authenticated-user context plumbing
internal/config/     env-driven config
internal/db/         sqlc-generated queries
internal/handlers/   HTTP handlers + signup/login + security headers + 404 backoff
internal/notify/     webhook dispatcher
internal/session/    HMAC-signed session-cookie manager
internal/token/      crypto/rand URL-safe token generator
internal/webauthn/   go-webauthn wrapper + Operator User adapter
migrations/          goose .sql migrations
web/                 SvelteKit project; web/web.go owns the //go:embed
Dockerfile           multi-arch build: node → go → distroless
docker-compose.yml   app + postgres + Traefik labels (single router, app handles auth)
.github/workflows/   CI, multi-arch release, CodeQL
```

## Quickstart (local dev)

```bash
# 1. Postgres
docker run --name gograb-pg \
  -e POSTGRES_USER=gograb -e POSTGRES_PASSWORD=gograb -e POSTGRES_DB=gograb \
  -p 5433:5432 -d postgres:16-alpine

# 2. Migrations — embedded in the binary, no separate goose install needed
export GOGRAB_DATABASE_URL="postgres://gograb:gograb@localhost:5433/gograb?sslmode=disable"
go run ./cmd/server migrate up
# (or `gograb migrate status` / `down` / `version` once the binary is built)

# 3. Frontend build (populates web/build/ for go:embed)
make build-web

# 4. Run the server with a dev user (auto-creates an operator on first hit,
#    bypasses the login flow so you can iterate without re-tapping the key)
GOGRAB_DEV_USER=alice GOGRAB_COOKIE_SECURE=false make run

# In another shell, run vite for hot-reload of the admin UI:
cd web && npm run dev
# → open http://localhost:5173/admin and register your YubiKey at /admin/security
```

To exercise the real login/signup flow locally instead, omit `GOGRAB_DEV_USER`
and visit `/admin/signup`.


You need a WebAuthn authenticator that supports the **PRF extension**:
- YubiKey 5+ with firmware ≥ 5.7
- Apple Passkeys (iOS 18 / macOS 15+)
- Windows Hello with TPM 2.0 (Win 11 23H2+)
- Bitwarden Browser Extension ≥ 2024.3.0

## Environment

See [`.env.example`](./.env.example). Required: `GOGRAB_DATABASE_URL`. Set
`GOGRAB_DEV_USER` to bypass the login flow for local development. In
production, also set:

- `GOGRAB_RP_ID` = your public hostname (e.g. `gograb.example.com`)
- `GOGRAB_RP_ORIGINS` = the full HTTPS origin
- `GOGRAB_SESSION_SECRET` = 32 random bytes, base64url-encoded, stable across
  restarts (also signs the login session cookie)
- A real `POSTGRES_PASSWORD` (rotate from the `CHANGEME` default)
- `GOGRAB_TRUSTED_PROXY_CIDRS` = the network your reverse proxy connects from
- Signup is closed after the first account by default. Set `GOGRAB_SIGNUP_TOKEN`
  before the first start of a public instance; see [docs/DEPLOY.md](docs/DEPLOY.md#auth)

## Deployment

CI builds the image; deploy SSHes to prod whenever `[deploy]` is in the
commit message. Full walkthrough including first-time prod setup, secrets,
rollback and monitoring in [docs/DEPLOY.md](docs/DEPLOY.md).

The shipping artifact is `ghcr.io/timhasenkamp/gograb:main` (multi-arch,
distroless) plus Postgres. The compose file (`docker-compose.yml`) pulls
the image directly; no local build needed on prod. `GOGRAB_MIGRATE_ON_BOOT=1`
is on by default so DB migrations apply themselves on every container start.

Manual / first-time setup:

```bash
# docker-compose
cp .env.example .env           # fill in real values; see docs/DEPLOY.md
docker compose pull
docker compose up -d
```

The compose file ships a single Traefik router on `${GOGRAB_HOST}` — the Go
app gates `/admin/*` + `/api/admin/*` internally via its session cookie, so
no forward-auth middleware is needed.

## API

**Admin** (session cookie required):

| Method | Path                                       | Purpose |
|--------|--------------------------------------------|---------|
| POST   | `/api/admin/requests`                      | Create request, wrapped key in body |
| GET    | `/api/admin/requests`                      | List operator's requests |
| GET    | `/api/admin/requests/{id}`                 | Metadata |
| POST   | `/api/admin/requests/{id}/retrieve`        | Return ciphertext + wrapped_key, purge on success |
| DELETE | `/api/admin/requests/{id}`                 | Cancel |
| GET    | `/api/admin/auth/status`                   | Has credentials? PRF salt |
| POST   | `/api/admin/auth/register/{begin,finish}`  | Add another authenticator to the current account |
| GET    | `/api/admin/auth/credentials`              | List operator's credentials |
| DELETE | `/api/admin/auth/credentials/{id}`         | Revoke (refuses last) |
| POST   | `/api/admin/auth/logout`                   | Clear session cookie |
| GET    | `/api/admin/audit`                         | Audit log |

**Auth bootstrap** (no session required):

| Method | Path                                       | Purpose |
|--------|--------------------------------------------|---------|
| POST   | `/api/admin/auth/signup/{begin,finish}`    | Create account + first authenticator; sets session cookie |
| POST   | `/api/admin/auth/login/{begin,finish}`     | Authenticate existing account; sets session cookie + returns wrapped Master-KEK |

**Public** (rate-limited + 404-backoff):

| Method | Path                                    | Purpose |
|--------|-----------------------------------------|---------|
| GET    | `/api/requests/{token}/meta`            | Description + status |
| POST   | `/api/requests/{token}/submit`          | Submit ciphertext + iv |

All JSON. Errors as `{error, message}`.

## Security model

See [SECURITY.md](SECURITY.md) for the short version,
[docs/THREAT_MODEL.md](docs/THREAT_MODEL.md) for the full one with assets +
adversaries + trust seams, and [docs/RUNBOOK.md](docs/RUNBOOK.md) for
operator playbooks. Key points:

- Server never sees plaintext, master-KEK, PRF outputs, or per-request keys.
- DB stores wrapped material only.
- Operator unlock is hardware-bound via WebAuthn-PRF — phishing-resistant.
- Browser-served JS is the trust boundary: a compromised server can still
  exfiltrate plaintext by serving malicious JS. This is inherent to all
  browser-side E2E crypto.

## Contributing

Issues + PRs welcome. CI runs `go build/vet/test`, `npm run check`, and
`npm run build` on every push and PR. CodeQL runs weekly + on PRs.

Vulnerability reports: see [SECURITY.md](SECURITY.md) — please don't open
public issues for security problems.

## License

[MIT](LICENSE)
