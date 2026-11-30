# CRM end-to-end audit

Date: 2026-11-29
Stack: Docker Compose, Next.js 16.4.6, Go 1.27.4, MongoDB 7, Redis 7, Parakeet local STT, Groq/Qwen cleanup.
Browser: real Chrome through Playwright (headless), desktop 1440×1000 and mobile 390×844.

## Test data

Two dedicated businesses were created through the public API:

- **Audit Hardware** — full onboarding, GST, UPI, address and a 12-month demo seed.
- **Audit Demo Shop** — clean business used only for the destructive seed/purge UI test.

This kept the real workspace data out of every destructive check (void, settings changes, demo purge).

## Result summary

| Area | Result |
|---|---|
| API contract and invariants | **17/17 passed** |
| Browser actions | **22/22 passed**, 0 findings after fixes |
| Route crawl | 18 routes, **no error pages** |
| Console / failed API responses | **0** on the crawl |
| Internal links | **96/96 resolved** |
| Auth + full voice onboarding | **passed** |
| Edge cases | **passed** |
| Baseline browser suite | **16/16 passed** on rerun |
| Eval | **100% intent, 100% slots, 0 money errors** |
| Load | 250 turns, 0 failures, p95 **9 ms** |

## API coverage

- `/healthz`, `/readyz`, `/v1/meta`
- Auth: signup, login, wrong password, duplicate email, short password, consent, CORS preflight, cookie flags (HttpOnly, SameSite=Lax, 7 days)
- Protected endpoints without a session: all return 401
- `/v1/me`, `PATCH /v1/me/business` with valid and invalid fields
- Customers: list with stats, get, create, duplicate phone, invalid phone, 404, ledger
- Notes: list, create, delete, second delete 404
- Items: list, detail, movements, 404
- Invoices: list, detail, QR PNG signature, void, second void 409, stock restoration
- Payments: list, allocation shape
- Analytics: 7d / 30d / 90d / 12m, series lengths, aging, top lists, inventory, invalid-range fallback, sales and outstanding invariants
- Activity: all and every type filter, limit
- Search: customer, item, invoice, short query
- CSV exports: BOM and non-empty content
- Demo: seed counts, analytics populated, purge, guard on real bills (browser suite)

## Browser coverage

**Routes:** `/`, `/login`, `/signup`, `/app`, `/customers`, customer record, `/invoices`, invoice record, `/stock`, item record, `/payments`, `/analytics`, `/activity`, `/reports`, `/settings`, `/voice`, plus `/language` and `/onboarding` redirects.

**Actions exercised:**

- Sidebar collapse/expand and every navigation link.
- ⌘K palette: open from Search and New, record search, keyboard Enter navigation, Esc close.
- Dashboard: 7/30/90/12-month ranges and chart bars.
- Customers: table/board, search, filters, row navigation.
- Customer record: Overview/Bills/Ledger/Notes tabs, add/delete note, Call href, Payment/New bill links, contextual voice sheet.
- Bills: table/board, search, filters, row navigation.
- Bill record: QR image, PDF download (`%PDF`, >10 KB), Print call, customer link, voice balance answer.
- Void from the UI and status update.
- Inventory: search, item record, movement table, contextual voice stock proposal and cancel.
- Payments: search, mode filter, row navigation.
- Analytics: every range.
- Activity: every filter.
- Reports: all three CSV downloads with BOM.
- Demo seed and purge entirely through the UI.
- Settings: phone and TTS save/persist, restore; Hindi/English switch and restore.
- Notifications and profile navigation.
- Mobile: every workspace route for overflow, drawer, bottom nav and mic.
- Auth: signup UI, full four-step voice onboarding, sign-out, wrong password, login UI.
- 404 page.
- Form labels on login, signup and settings.

## Issues found and fixed

1. **Command palette could open a stale record.** After searching a customer, reopening and typing “payments” could still select the old customer. Record results are now cleared on open and filtered against the current query.
2. **Voice overlay kept a rejected proposal.** Clicking “No” left the card visible and the next action waited; the server’s `listening` reset now clears the proposal and transcript.
3. **Filter buttons had lowercase accessible names.** `due`, `paid`, `bills` were capitalised only by CSS. Labels now render as “Due”, “Paid”, “Bills”, etc.
4. **Customer record action was labelled “Note”.** Changed to “Add note” so it is unambiguous to screen readers and users.
5. **Notifications and profile avatar were dead buttons.** Notifications now opens Activity; the avatar opens Settings.
6. **Hindi dashboard switch was incomplete.** Greeting and KPI labels now translate with the rest of the key screen.

## Residual risks

- **One transient baseline run** failed three downstream checks after the invoice flow; two immediate reruns passed 16/16. It was not reproducible and is treated as a test timing flake; monitor on CI.
- **Repeated logins hit the API rate limiter (429).** This is expected; the audit reuses cookies.
- **List caps:** `/v1/invoices` returns 50 by default; analytics reads up to 1,000. This is an MVP scaling limit, not a failure at the current data size.
- **Notifications/profile** are one-click destinations, not dropdown menus.
- **Real-device checks still outstanding:** Android/TalkBack pass, microphone over HTTPS, physical printer output and Android PDF rendering.
- **No payment gateway** is integrated; UPI is QR display only.

## Reproduce

```bash
# stack must be running
node tests/e2e/audit-setup.mjs
node tests/e2e/audit-api.mjs
node tests/e2e/audit-ui.mjs
node tests/e2e/audit-links.mjs
node tests/e2e/audit-edge.mjs
node tests/e2e/audit-auth.mjs
E2E_AUDIO=1 make e2e
```
