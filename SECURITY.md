# Security Policy

Vocalflow handles real money records for real shops, so security reports are taken seriously.

## Reporting a vulnerability

**Please do not open a public GitHub issue for a security problem.**

Email **sleeksolsmedia@gmail.com** with:

- A description of the issue and its impact
- Steps to reproduce (or a proof of concept)
- Affected files/paths, if known

You will get an acknowledgement within 72 hours, and a fix or a plan within a reasonable
timeline depending on severity. Once a fix is released, the report will be credited in the
release notes (unless you prefer otherwise).

## Scope

**In scope:**

- The Go API (`api/`) — auth, sessions, voice WebSocket gateway, committer
- The Next.js frontend (`web/`) — auth flows, XSS, data exposure
- Docker Compose / deployment configuration (`deploy/`, `docker-compose.yml`)

**Out of scope:**

- Vulnerabilities in third-party provider services (Sarvam, Groq, Google) — report to them
- Social engineering of shop owners
- Missing rate limiting on self-hosted instances behind your own reverse proxy (documented hardening steps exist in `deploy/README.md`)

## Design guarantees you can rely on

- API keys are read from the environment only; none are committed, and history has been audited
- Recorded voice clips and voiceprints never enter git by policy
- Money writes are transactional, idempotent (session-scoped keys) and audited inside the same
  transaction, so a committed write always has an audit row
- Production mode refuses development secrets, `COOKIE_SECURE=false` and short JWT secrets
  (see `deploy/README.md`)
