# Deploy

How the CI → image-push → SSH-deploy pipeline works, and what to set up
on the prod host before the first run.

## TL;DR

```bash
git commit -m "feat: something nice [deploy]"
git push
```

GitHub Actions runs CI. If green AND `[deploy]` is in the commit message,
the deploy job builds a multi-arch image, pushes it to GHCR with two tags
(`sha-XXXXXXX` and `main`), then SSHes to prod and runs `docker compose
pull && docker compose up -d`. Migrations apply automatically on boot
(`GOGRAB_MIGRATE_ON_BOOT=1`).

`workflow_dispatch` is also exposed: trigger from the GitHub Actions UI
when you want to redeploy without a new commit. Optional `sha:` input lets
you pin a specific revision.

## What runs when

| Trigger | CI | Image build | Deploy |
|---|---|---|---|
| Push to any branch / PR | ✓ | – | – |
| Push to main *without* `[deploy]` | ✓ | – | – |
| Push to main *with* `[deploy]` in commit msg | ✓ | ✓ | ✓ |
| GitHub Actions UI → "Run workflow" on Deploy | – | ✓ | ✓ |

Red CI = no deploy. Always. (`workflow_run` only fires the deploy job when
the CI run completed with `conclusion == 'success'`.)

## First-time prod setup

These steps run **once** when you bring up a fresh server. After that the
CI pipeline handles all updates.

### 1. Server prerequisites

- Hetzner CAX (or any Linux VPS with Docker + docker compose plugin).
- DNS A/AAAA-record for `gograb.example.com` → server IP.
- Traefik (or an equivalent reverse proxy) listening on the `proxy`
  external Docker network with TLS terminated.
- A user with `docker` group membership (or use `root`).

### 2. Lay out the app directory

```bash
ssh tim@prod
sudo mkdir -p /opt/gograb
sudo chown -R $USER:$USER /opt/gograb
cd /opt/gograb

# Pull the compose file from the repo (or scp it from your laptop)
curl -L https://raw.githubusercontent.com/TimHasenkamp/GoGrab/main/docker-compose.yml \
  -o docker-compose.yml

# Create .env with real values
cat > .env <<'EOF'
# --- Required ---
GOGRAB_HOST=gograb.example.com            # the public hostname
POSTGRES_PASSWORD=<openssl rand -base64 32>
GOGRAB_SESSION_SECRET=<head -c 32 /dev/urandom | basenc --base64url | tr -d '='>

# --- Traefik integration ---
TRAEFIK_CERTRESOLVER=letsencrypt          # name of your traefik cert resolver

# --- Auth ---
# Login is built into the app. The first /admin/signup creates the operator
# account, then signup closes automatically. Strongly recommended for a
# publicly reachable host: set an invite token BEFORE the first start so
# nobody can race you to that first account.
GOGRAB_SIGNUP_TOKEN=<openssl rand -base64 24>

# --- Branding (optional) ---
GOGRAB_BRAND_NAME=GoGrab
GOGRAB_BRAND_LOGO_URL=
GOGRAB_BRAND_COLOR=

# --- Notifications (optional) ---
GOGRAB_NOTIFY_WEBHOOK_URL=

# --- Postgres ---
POSTGRES_USER=gograb
POSTGRES_DB=gograb
EOF
chmod 600 .env
```

`GOGRAB_HOST` is the single source of truth for the hostname — compose
derives `GOGRAB_PUBLIC_BASE_URL`, `GOGRAB_RP_ID`, `GOGRAB_RP_ORIGINS` and
the Traefik rules from it. Required env vars (compose refuses to start
without them): `GOGRAB_HOST`, `POSTGRES_PASSWORD`, `GOGRAB_SESSION_SECRET`.

### Auth

GoGrab handles auth itself — no external IDP needed.

- `/admin/signup` creates an operator account. On a fresh install the first
  completed signup becomes the admin: pick a username, register a WebAuthn
  authenticator (YubiKey, Passkey, Hello…), get a session cookie. The
  operator row and its first credential are created atomically, so a
  half-finished signup leaves nothing behind that someone else could claim.
- `/admin/login` brings an existing account back. Same authenticator → session
  cookie → unlocked Master-KEK.
- The session cookie is HMAC-signed with `GOGRAB_SESSION_SECRET`, HttpOnly,
  Secure, SameSite=Lax, 30-day rolling expiry.
- Signup policy:
  - default: only the very first account can be created, then signup closes;
  - `GOGRAB_SIGNUP_TOKEN=<secret>`: every signup (including the first) needs
    the token — hand out `https://<host>/admin/signup?invite=<secret>`;
  - `GOGRAB_SIGNUP_ENABLED=true`: anyone may sign up (not recommended).
- Signup (3/h) and login (10/min) are rate-limited per client IP. The client
  IP is taken from `X-Forwarded-For` only when the TCP peer is inside
  `GOGRAB_TRUSTED_PROXY_CIDRS` (compose default: docker networks + loopback),
  and then the right-most untrusted hop is used — a client cannot spoof it.

### 3. GHCR pull access

If your repo is **public** (default), no auth needed.

If **private**, log Docker into GHCR on prod with a PAT that has
`read:packages`:

```bash
echo "$GHCR_PAT" | docker login ghcr.io -u TimHasenkamp --password-stdin
```

### 4. Traefik network

```bash
docker network ls | grep proxy || docker network create proxy
```

### 5. First pull + up

```bash
cd /opt/gograb
docker compose pull
docker compose up -d
docker compose logs -f app   # watch for "listening" + "webauthn ready"
```

Open `https://gograb.example.com/admin/signup` → pick a username → register
your first authenticator → you're logged in. Then go straight to
`/admin/security` and add a **backup authenticator** before doing anything
else (losing your only key locks you out permanently — there is no reset).

## GitHub secrets to set

Once for the repo (Settings → Secrets and variables → Actions → Repository
secrets):

| Secret | Value |
|---|---|
| `PROD_SSH_HOST` | IP or hostname of the prod box, e.g. `203.0.113.42` |
| `PROD_SSH_USER` | The user the deploy job SSHes as. Must own `/opt/gograb` and be in the `docker` group. |
| `PROD_SSH_KEY` | Private key (full PEM, multi-line). Paste verbatim. |
| `PROD_SSH_PORT` | *optional*, defaults to 22 |

Generate a dedicated deploy key:

```bash
ssh-keygen -t ed25519 -f ./deploy_key -N '' -C 'github-actions-deploy'
# Copy the .pub side to the prod user's ~/.ssh/authorized_keys
ssh-copy-id -i ./deploy_key.pub tim@prod
# Add the private side (./deploy_key) to PROD_SSH_KEY
```

Lock the key down on prod (optional, recommended):

```ssh
# In ~/.ssh/authorized_keys on prod, prefix the key with:
command="cd /opt/gograb && docker compose pull && docker compose up -d --remove-orphans && docker image prune -f",no-pty,no-agent-forwarding,no-port-forwarding ssh-ed25519 AAAA... github-actions-deploy
```

That restricts the key to *only* run the deploy command — full SSH access
isn't granted, just `pull → up → prune`. Trade-off: you'd lose flexibility
in the workflow's script block.

## How to deploy

### Routine deploy (most of the time)

Write `[deploy]` somewhere in the commit message:

```bash
git commit -m "feat(forms): support hidden fields [deploy]"
git push
```

CI runs (2-3 min) → deploy job builds + pushes (3-5 min on first run, ~1
min with cache) → SSH-up on prod (10-30 sec).

### Redeploy without code changes

GitHub Actions UI → Deploy workflow → "Run workflow" → pick the SHA or
leave blank for latest.

### Pin an older revision

Same as above, set the `sha:` input to the desired commit SHA.

Or on the prod box directly:

```bash
cd /opt/gograb
IMAGE_TAG=sha-abc1234 docker compose up -d
```

The compose file defaults to `:main` but accepts an `IMAGE_TAG` override.

## How to roll back

The current Image stays in GHCR as `sha-XXXXXXX` for at least 90 days
(GHCR's default retention). To roll back:

```bash
ssh tim@prod
cd /opt/gograb
IMAGE_TAG=sha-<previous-good-sha> docker compose up -d
```

Or via GitHub UI → Deploy → "Run workflow" → enter the older SHA.

## What gets deployed

The CI workflow builds `web/build/` for the embed step. The Docker build
in `deploy.yml` re-runs that build inside the multi-stage Dockerfile, so
there's no "stale frontend" trap: the image is always self-consistent with
the SHA being deployed.

## Migrations

`GOGRAB_MIGRATE_ON_BOOT=1` is set in the compose file. On every `up`, the
app opens the DB, applies any pending `migrations/*.sql` files via goose,
then starts the HTTP listener. Idempotent — applying twice is a no-op.

If a migration needs special attention (rare), run it manually first:

```bash
ssh tim@prod
cd /opt/gograb
docker compose exec app /app/gograb migrate status
docker compose exec app /app/gograb migrate up
```

## What does NOT get deployed

- The `.env` file on prod. Compose loads from `/opt/gograb/.env` at runtime.
  Update env vars by editing the file manually + `docker compose up -d` to
  apply.
- The Postgres data volume. Mounted at `gograb-pg`, survives container
  recreates. Take backups separately (e.g. `pg_dump` via cron).
- The Traefik / Authentik config. Those live in their own
  docker-compose.yml elsewhere on the host.

## Backups

Not automated yet. Recommended cron on prod:

```bash
# /etc/cron.daily/gograb-backup
#!/bin/sh
set -e
cd /opt/gograb
docker compose exec -T postgres pg_dump -U gograb gograb \
  | gzip > /var/backups/gograb-$(date +%F).sql.gz
find /var/backups -name 'gograb-*.sql.gz' -mtime +30 -delete
```

Restore (very-not-tested-on-prod): `gunzip -c <file>.sql.gz | docker compose exec -T postgres psql -U gograb -d gograb`.

## Monitoring

`/healthz` returns `200 OK` for a Traefik healthcheck or external uptime
monitor. Hook it up via Better Uptime / Uptimerobot / etc.

`docker compose logs app` is structured JSON. Pipe to your log
aggregator (Better Stack Logs, Grafana Loki, Axiom) when traffic
warrants.
