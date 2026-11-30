# Deploying

The MVP target is the owner's VPS: **4 vCPU / 8 GB**, HTTPS terminated outside this stack.

## What the stack expects

| Requirement | Why |
|---|---|
| HTTPS in front of `web:3000` and the API | Browsers refuse `getUserMedia` outside a secure context; Secure cookies also need HTTPS |
| `JWT_SECRET` ≥ 32 bytes | Production refuses short or development secrets |
| `COOKIE_SECURE=true` | Production refuses insecure session cookies |
| Mongo and Redis not published | Neither has authentication in this stack |
| The API reachable by the browser | `NEXT_PUBLIC_API_URL` is baked into the web build; changing it needs a rebuild |
| `TRUST_PROXY_HEADERS=true` behind Caddy | Rate limits need the real client IP; only enable when the proxy overwrites `X-Forwarded-For` |

## Compose

```bash
cp .env.example .env      # JWT_SECRET, APP_ENV=production, COOKIE_SECURE=true, ALLOWED_ORIGINS
chmod 600 .env
docker compose up -d --build

# After editing a provider key or secret in .env, recreate the API. A plain
# `docker compose restart api` does not reload environment values.
docker compose up -d --force-recreate api
```

If the public API lives on its own hostname (recommended), build the web image with that origin:

```bash
NEXT_PUBLIC_API_URL=https://api.example.com docker compose up -d --build web
```

And allow the web origin in the API:

```bash
ALLOWED_ORIGINS=https://app.example.com
```

## Proxy

Point the proxy at `127.0.0.1:3000` for the app and `127.0.0.1:8080` for the API. Two hostnames is
simpler than path-prefix routing, because the API sets a cookie and CORS must allow credentials with
an exact origin.

A working Caddyfile is in `deploy/Caddyfile.example`; Caddy handles Let's Encrypt automatically.

The API and web services expose healthchecks, and `web` waits for `api` to be healthy. Resource
limits are set for a 4 vCPU / 8 GB box (api 1.5 CPU / 1 GB, web 0.5 / 512 MB, mongo 1.0 / 1 GB,
redis 0.25 / 128 MB).

## Auth checklist

- Session cookies are `__Host-vocalflow_session`, `Secure`, `HttpOnly`, `SameSite=Lax`.
- Logout revokes the JWT ID in MongoDB; revocation survives Redis restarts.
- Login is limited to 5 attempts per IP+account / 15 minutes and 30 per IP / 15 minutes.
- Signup is limited to 30 per IP / hour.
- Production refuses `COOKIE_SECURE=false`, short `JWT_SECRET` values and the public dev secret.
- TLS/HSTS must also be enforced by the proxy. Caddy's headers are in `deploy/Caddyfile.example`.
- Mongo and Redis have no authentication; keep them on the private Compose network. Add Mongo
  auth/Redis AUTH before exposing the host to untrusted networks.

## Backups

There is no automated backup (decision T21). `scripts/backup.sh` does a gzipped `mongodump` and
keeps 7 days:

```bash
./scripts/backup.sh                 # writes backups/vocalflow-YYYY-MM-DD-HHMM.gz
# cron: 0 2 * * * cd /srv/vocalflow && ./scripts/backup.sh

# restore
docker compose exec -T mongo mongorestore --archive --gzip < backups/<file>.gz
```

## Release checklist

- [ ] `make check` passes
- [ ] `make eval` passes (50 cases, zero money errors)
- [ ] `make load` passes (50 concurrent turns, no failures)
- [ ] `make e2e` passes against the deployed URL (API_BASE/WEB_BASE)
- [ ] `JWT_SECRET` is ≥ 32 random bytes, `APP_ENV=production`, `COOKIE_SECURE=true`
- [ ] `.env` is mode 600 and not in git
- [ ] `TRUST_PROXY_HEADERS=true` only if Caddy overwrites `X-Forwarded-For`
- [ ] HTTPS verified on a real Android phone, microphone works
- [ ] `mongodump` taken
- [ ] `/readyz` returns `{"status":"ok"}` with `stt.available: true`
- [ ] Healthchecks green: `docker compose ps`
- [ ] A backup exists and a restore has been rehearsed once
