# Auth hardening and adversarial audit

Date: 2026-11-29
Scope: account auth, session lifecycle, browser/API/WebSocket boundaries, tenant isolation and
payload-level attacks.
Browser: real Chrome through Playwright. API: live Go service with Mongo and Redis.

## Threat model

Assets:

- The owner's session and business data.
- Customer, invoice, stock, ledger and note records.
- Provider keys held only in the server environment.
- MongoDB and Redis, which live only on the private Compose network.

Primary threats tested:

1. Credential stuffing, brute force, timing enumeration and password-DoS.
2. JWT forgery, algorithm confusion, expiry bypass and replay after logout.
3. Cookie theft, insecure transport, JS-readable cookies and session fixation.
4. CSRF, CORS misconfiguration and cross-site WebSocket hijacking.
5. Cross-tenant IDOR on every record and export endpoint.
6. XSS through customer names and notes.
7. CSV formula injection in exports.
8. NoSQL/type-confusion payloads.
9. Rate-limit bypass through spoofed proxy headers.
10. Weak production secrets, insecure cookies and missing security headers.

## Result

**15/15 adversarial auth checks passed, 0 open findings.**

| Check | Result |
|---|---|
| Cookie is `__Host-`, Secure, HttpOnly, SameSite=Lax, Path=/, 7 days, no Domain | Pass |
| JWT and password hash never appear in auth responses | Pass |
| Logout revokes the JWT and clears both cookie names | Pass |
| Revocation survives a full Redis restart (MongoDB source of truth) | Pass |
| Tampered subject, `alg=none`, wrong key, expired, future `nbf`, missing `jti`, wrong issuer, unknown user | All 401 |
| CSRF via evil Origin and `Sec-Fetch-Site: cross-site` on writes | 403 |
| CSRF login and logout | 403 |
| CORS exact allowlist; evil origin gets no ACAO | Pass |
| Cross-tenant customer, invoice, QR, item, ledger, notes, delete and void | 404/403 |
| Cross-tenant search and CSV export leakage | None |
| NoSQL/type-confusion login and signup | 400 |
| 129-byte password; 1.1 MB body; text/plain JSON; unknown JSON field | 422 / 413 / 415 / 400 |
| XSS in customer name and note body | Does not execute |
| CSV formula in customer name | Escaped |
| API and web CSP, HSTS, nosniff, frame denial, no-store | Pass |
| Login rate limit per IP+account and per IP; X-Forwarded-For spoof ignored | 429 |
| Signup rate limit | 429 |
| WebSocket without auth, from a disallowed origin, and with a revoked JWT | Rejected |
| Weak production secret and `COOKIE_SECURE=false` | Refuse startup |
| `.env` permissions | 600 |

Full run: `node tests/e2e/audit-auth-security.mjs`.

## Hardening shipped

### Session and token

- Session cookies are `__Host-vocalflow_session` when Secure is enabled. This forbids a Domain
  attribute and subdomain injection.
- Production now refuses to start with the public development secret, a JWT secret shorter than
  32 bytes, or `COOKIE_SECURE=false`.
- Every JWT has a random `jti`.
- Logout writes the `jti` to a MongoDB `revoked_tokens` collection with a TTL index until natural
  expiry. Redis is no longer the revocation source of truth.
- Every authenticated request checks the revocation table; a revoked token is rejected even after a
  Redis restart.
- JWT parsing enforces HS256, issuer, issued-at, expiry, not-before and a 30-second leeway; tokens
  without `jti` are rejected.
- Tokens rotate on every login. The old token remains a separate session until logout/expiry.

### Credentials

- Argon2id increased to **64 MiB, 3 iterations, parallelism 2**.
- Signup rejects passwords over 128 bytes; existing hashes remain verifiable because parameters are
  stored in the PHC string.
- Login rejects oversized passwords before hashing.
- Login is limited to **5 attempts per IP+account / 15 minutes** and **30 per IP / 15 minutes**.
- Signup is limited to **30 per IP / hour**.
- Auth rate limiter failures now fail closed with 503 rather than silently disabling protection.
- Unknown emails still run the dummy Argon2 verification for timing equalisation.
- `TRUST_PROXY_HEADERS` defaults false; rate limits use `RemoteAddr` unless a trusted proxy is
  explicitly enabled.

### Browser boundaries

- Unsafe methods reject a disallowed `Origin` and `Sec-Fetch-Site: cross-site`.
- CORS remains an exact allowlist with credentials only for allowed origins; `Vary: Origin` is always
  sent.
- WebSocket handshakes already require auth and an allowed Origin; unauthenticated, cross-origin and
  revoked-token upgrades are now explicitly tested.
- JSON endpoints require `application/json`, reject unknown fields and cap bodies at 1 MiB.
- API responses set `Cache-Control: no-store` for `/v1/*` and the voice WebSocket.
- API security headers: no-sniff, frame denial, no-referrer, restrictive Permissions-Policy,
  `default-src 'none'` CSP and HSTS when Secure.
- Web security headers: CSP with self-only script/style/img/font sources plus the baked API/WS
  origins, `wasm-unsafe-eval` for VAD/ONNX, frame denial, HSTS, no-sniff, referrer and permissions
  policy.

### Data and exports

- All record endpoints are scoped by `business_id`; cross-tenant IDOR tests cover customers, bills,
  QR, items, ledger, notes, note deletion, void, search and CSV export.
- XSS in names/notes is rendered as text; CSP is a second layer.
- CSV export prefixes formula-leading cells with an apostrophe so spreadsheet formula injection does
  not execute.

### Operations

- `.env` is mode 600 and gitignored.
- Production startup refuses insecure cookie settings and weak secrets.
- Deploy checklist documents `COOKIE_SECURE`, `TRUST_PROXY_HEADERS`, `.env` permissions, and the
  private Mongo/Redis network.

## Remaining professional-grade roadmap

These are not auth bypasses today, but are required for a mature production posture:

1. **Email verification.** Signup currently trusts the email address. Add verification before the
   account can own a business, to stop account squatting and typo-lockout.
2. **Password reset and change.** Add token-based reset with single-use, short-lived tokens; changing
   the password should revoke all sessions for that user.
3. **Session management UI.** List active sessions, device/IP/last-seen, and revoke individual
   sessions or all other sessions. This needs a durable session table keyed by `jti`.
4. **MFA.** TOTP or WebAuthn for the owner, with recovery codes. Mandatory for high-value accounts.
5. **Progressive lockout.** Rate limits exist, but add exponential backoff and alerting for repeated
   failures across rotating IPs.
6. **Signup abuse controls.** CAPTCHA or proof-of-work plus email verification to stop automated
   account creation.
7. **JWT key rotation.** Add `kid`, overlapping signing keys and a rotation runbook.
8. **CSP nonces.** Remove `'unsafe-inline'` from script/style CSP by using per-request nonces.
9. **Auth audit log.** Write durable login success/failure, logout, rate-limit and revocation events
   with request ID, IP and user ID; do not log passwords or tokens.
10. **Secret manager.** Move JWT/provider secrets out of `.env` into a managed secret store; add
    rotation and access audit.
11. **Mongo/Redis auth.** They are private today; add authentication and TLS before any topology
    where the Docker network is shared or the host is multi-tenant.
12. **Dependency/container scanning.** Add `govulncheck`, npm audit, image scanning and a CI gate.
13. **External penetration test.** Commission an independent test before handling real merchant
    money at scale.

## Deliberate trade-offs

- Logout revokes the current session only; other devices remain signed in. A full “sign out all”
  action belongs with the session-management UI.
- Account deletion remains support/CLI driven so invoices and ledgers are not destroyed by accident.
- The web CSP keeps `'unsafe-inline'` because Next.js emits inline bootstrap markup; a nonce-based CSP
  is the next step, not a reason to omit CSP now.
- Email verification is intentionally deferred from the MVP; it is the highest-priority remaining
  auth item.
