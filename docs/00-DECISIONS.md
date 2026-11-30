# Decision log

Every decision below is locked for the MVP. Each one records *why*, and what it costs us, so we
don't re-litigate it in week three. Reversals are allowed, but they need a new ADR.

Status: **locked** · last updated 2026-11-29

> **Addendum (2026-11-29):** the voice stack changed after the first field test. See
> [`adr/0010-voice-stack-2026.md`](adr/0010-voice-stack-2026.md). In short: English-first UI,
> voice-only onboarding after signup, local Parakeet TDT 0.6B instead of Moonshine, Deepgram as the
> preferred remote STT, Groq/Qwen transcript cleanup, a Settings screen, and a visible listening
> animation. The old rows below remain as the historical rationale.

---

## Product

| # | Decision | Rationale | Cost / consequence |
|---|---|---|---|
| P1 | Four modules only: **customers, stock, invoicing, sales-with-udhaar** | Anything wider cannot be finished well by a small team, and the four cover the whole ledger a shop actually keeps | Pipeline/leads are explicitly out; if a user asks for "sales pipeline", that is a different product |
| P2 | "Sales management" means **Indian billing + udhaar + ledger + payment tracking** — not a pipeline | Matches how a kirana/wholesale owner already thinks: bill, udhaar, jama | We inherit real accounting rules: FY numbering, CGST/SGST/IGST, partial payments |
| P3 | **GST invoices, toggleable per business** | One flow serves both a registered trader and a small shop that issues simple bills | GST fields and place-of-supply logic must be right from day one. HSN was later dropped entirely (P19) |
| P4 | Invoice delivery = **PDF with UPI QR embedded** | The PDF is the artefact the customer keeps; the QR means the shop gets paid at the counter | WhatsApp sharing is deferred; UPI is *display only* (no payment gateway, no reconciliation) |
| P5 | Stock = **quantity + movements (sale / purchase / adjustment) + low-stock threshold** | A number alone cannot explain a mismatch, and owners argue about mismatches | Every sale must decrement stock atomically; negative stock needs a policy |
| P6 | Voice **read queries** are in scope, including "aap ki sale kitni hui" | It is the demo that sells the product, and it reuses the same pipeline | Needs a query intent set + safe answer templates (no free-form LLM prose about money) |
| P7 | **Single owner per business** | Removes roles, invitations, and permission-aware UI for the MVP | No cashier logins; a shop with two billers must share one login |
| P8 | **No sales-pipeline / leads / CRM-funnel features** | Out of scope by P1/P2 | — |

## Voice UX

| # | Decision | Rationale | Cost / consequence |
|---|---|---|---|
| V1 | **Tap-to-start** once per session to unlock audio | Browsers will not play audio or open a mic without a user gesture. Non-negotiable | One tap is the floor, not a failure of the vision |
| V2 | **Confirmation is tiered**: read back money, quantity, and any ambiguous field; show the full frozen record on screen | Reading back a six-line invoice aloud takes 40 seconds and users stop listening | Requires a confidence/ambiguity model per field, not a blanket read-back |
| V3 | **Silent Mode** when `TTS_PROVIDER=off`: prompts render as text, confirmation is a **Yes / No** pair | Keeps the no-key demo complete instead of broken | The user must be able to read the screen — the weakest link for low-literacy users. Mitigated by iconography and large Devanagari, and by the fact that TTS is one env var away |
| V4 | **UI language is chosen at onboarding** (Hindi / English / Hinglish-label) | Owner may read Devanagari, or may prefer English labels; guessing is worse than asking | Two copy decks, both maintained; every new string lands twice |
| V5 | **Barge-in**: if the user speaks while TTS is playing, stop TTS within ~200 ms | Owners interrupt; talking over them is the fastest way to lose trust | Needs AEC plus a server-side "ignore input while speaking" gate to avoid self-interruption |
| V6 | **Between one and two failed attempts, then a type-in panel** | A silent failure is worse than a keyboard | The panel is an escape hatch, never the primary path |
| V7 | **One intent per utterance**, up to ~30 s | Two commands in one breath produces half-executed states | App must detect and ask "pehle kaunsa?" rather than guessing order |
| V8 | **Never guess on money or quantity.** One clarifying question, then commit | A wrong price silently stored is unrecoverable trust damage | Slightly slower for the ambiguous 10% of utterances |

## AI

| # | Decision | Rationale | Cost / consequence |
|---|---|---|---|
| A1 | **Fallback STT = Moonshine v2 Tiny Streaming (English)** — 26M params, int8 ONNX, in-process in the Go binary via `sherpa-onnx` Go bindings | Purpose-built for live voice (no 30 s padding window), ~10× real-time on one CPU core, no key, no Python sidecar | English only, and noticeably weaker on Indian-accented English than the benchmark numbers suggest. Must never be trusted for money without confirmation |
| A2 | **Production STT = Sarvam** (Saarika/Saaras) | Natively handles Hindi, English, and Hinglish code-mixing — which is how the users actually speak | Requires a key and internet; per-minute cost. The MVP calls it per utterance over REST; streaming is a later optimisation |
| A3 | **Wispr Flow is not used** | Dictation-shaped output (polished prose, not verbatim), and no advantage on Indian code-mixing | — |
| A4 | **Parsing is deterministic-first, LLM-second** | A deterministic parser is <10 ms, free, testable, and covers ~80% of utterances after a lexicon is tuned | We must maintain a Hinglish lexicon and grammar; this is real ongoing work, not a one-off |
| A5 | **Local LLM = Qwen3-0.6B-Instruct GGUF on llama.cpp**, Compose profile `local-llm`, JSON-schema-constrained | Works with zero keys, ~400 MB, 2 CPU cores, OpenAI-compatible so the same client code works | 1–2 s per extraction on CPU → fallback only, never the hot path. Thinking mode must be disabled |
| A6 | **Constrained decoding everywhere** (cloud structured outputs, llama.cpp JSON schema) | Guarantees the shape; on a 0.6B model this is the difference between usable and garbage | Shape ≠ truth. Semantic validation is still mandatory |
| A7 | **TTS is off by default without a key** | Owner's call; keeps the keyless build honest | Silent Mode (V3) |
| A8 | **No audio retention** — transcripts only | Privacy by default; voice recordings of business dealings are sensitive | We lose the ability to debug recognition failures. Mitigated by capturing *transcript + confidence + failure code*, which is enough for most triage. Fine-tuning later needs a consented recording programme |

## Platform

| # | Decision | Rationale | Cost / consequence |
|---|---|---|---|
| T1 | **Phone/OTP is replaced by email + password, no verification email** | Avoids an SMS gateway *and* SMTP dependency; both would break the zero-config promise | Weak identity, no password reset without email. Acceptable for MVP, must change before scale |
| T2 | **MongoDB, single-node replica set inside Compose** | Flexible documents per business (a customer may have only a name), and a replica set gives multi-document transactions | Replica-set init is an extra one-shot container; ops are more involved than standalone |
| T3 | **JSON-schema validation on every collection** | Schemaless without a floor rots into unreadable data and broken read-backs | Slightly less flexible than pure schemaless; the flexibility we actually need is *optional fields*, not *arbitrary shapes* |
| T4 | **Redis for session, idempotency, rate limits, hot cache** — not as a source of truth | Sub-millisecond turn state; safe to flush | Turn state must be reconstructible from Mongo + the client |
| T5 | **Idempotency key on every write** | Voice turns get retried by the client, the network, and the user ("phir se bolo") | One extra header and a unique index |
| T6 | **Day-one targets: Android Chrome + desktop Chrome/Firefox. iOS Safari is not a target** | Safari's mic/AEC behaviour is a separate workstream; Android is the actual device | iPhone users get a degraded or blocked experience; state it in the UI |
| T7 | **Deployment target: local `docker compose up`** | Demo-first; no cloud account required to evaluate | CPU sizing assumes a laptop-class machine (2–4 cores). Cloud hosting is a later ADR |
| T8 | **Everything is INR, financial year Apr–Mar** | One currency, one calendar, no configuration screen | Multi-currency and multi-FY books are out |
| T9 | **Money stored as integer paise**, never float | Floating point rupees produce ₹0.01 mismatches that destroy trust in totals | Every boundary must convert; enforced by a `Money` type |

## Round 2 — resolved 2026-11-27

| # | Decision | Rationale | Cost / consequence |
|---|---|---|---|
| P9 | **No discount field anywhere.** A negotiated price is a *total*, not a discount on a list price. Lines are `rate` mode (rate authoritative) or `total` mode (amount authoritative) | Owners say "das kilo, total sau rupaye" — they think in a final amount, not a percentage off a price they never quoted | Two line shapes; total mode restricted to single-line bills; rate is derived and display-only in total mode |
| P10 | **Language gate before onboarding**: हिंदी / English / Hinglish, labels in their own script | The app cannot ask the language question by voice before it knows the language | One text-first screen. It is the only one |
| P11 | **PDF invoice labels are bilingual**, values as entered, GST terms in English | The owner reads Hindi, the accountant expects English GST terms | Every invoice template carries two label sets |
| P12 | **Invoice totals round to the nearest rupee**, with a visible round-off line | Standard on Indian invoices; the line keeps it auditable | One adjustment on the invoice — and it is the only one, since there are no discounts |
| P13 | **CSV export** for customers, items and invoices (UTF-8 BOM) | The user is escaping Excel; letting them back out is both a trust signal and an accountant requirement | One more code path per dataset, plus Excel-compat testing with Devanagari |
| P14 | **Demo data is opt-in** via a "demo bharo" button, tagged `is_demo: true` | Fake rows in a real shop's books are worse than an empty app | Seed and purge endpoints; every query must not accidentally include demo rows |
| P15 | **UPI ID is captured during onboarding by voice**, skippable and editable later | The QR must work on the first bill, not "after you visit settings" | A misheard VPA is worse than a missing one: validate the pattern and re-ask |
| T10 | **No self-serve password reset.** Admin sets a temp password via CLI | No SMTP, and no verification email by T1 | A locked-out owner needs a human. Acceptable pre-scale, must change before growth |
| T11 | **Unlimited concurrent sessions** per user | Kicking an owner off mid-bill is hostile; phone + shop desktop is normal | No session registry to build; JWT expiry is the only control |
| A9 | **Local LLM is opt-in** (Compose profile `local-llm`, default off) | 400 MB and 2 cores would tax the default laptop demo, and the deterministic parser covers most turns | Keyless users get no local LLM unless they pass a flag; documented in the README |

---

## Round 3 — resolved 2026-11-28

Where Round 3 contradicts an earlier row, Round 3 wins. The earlier row is left in place so the
history stays auditable — same rule as the ledger.

| # | Decision | Supersedes | Consequence |
|---|---|---|---|
| P16 | **Walk-in sales are allowed.** Each business gets one auto-created customer named "Cash Customer", flagged `is_walkin` | — | Cash sales still hit reports and the ledger without polluting the named-customer list |
| P17 | **Overpayment is held as a customer advance**, not rejected | FR-INV/§7 draft | A credit ledger entry with `reason: advance`; the next bill offsets it automatically |
| P18 | **Opening balances and opening stock are entered by voice** ("Rakesh ka puraana baaki 5000", "500 kilo opening stock") | — | Migrating off a paper khata works on day one; opening entries are their own ledger/movement types |
| P19 | **HSN/SAC is never asked for.** No field on items, lines, or the PDF | PRD FR-INV-02 draft | Removes a compliance burden *and* a compliance feature. A real accountant may reject an invoice without HSN — accepted trade-off, recorded |
| P20 | **Issued invoices are immutable.** Corrections are void + reissue | — | Auditable books; no edit path to build or misuse |
| P21 | **Void with reversal only.** No credit notes, no partial returns | — | Reversal writes opposite ledger and stock entries; the original stays visible |
| P22 | **Credit sales without a phone number warn once, then allow** | — | Collection risk is surfaced, but the owner's decision is never blocked |
| P23 | **Customer GSTIN is captured only for B2B bills** ("GST bill" cue) | — | B2C stays fast; B2B invoices carry a buyer GSTIN |
| P24 | **Unknown item → propose creation, one confirm** | — | "Naya item 'chawal' banaun?" then item + line are created together; no silent SKU sprawl |
| P25 | **One base unit per item plus an optional pack conversion** (1 bori = 50 kg) | — | Covers most shops without a unit matrix; arbitrary multi-unit pricing is deferred |
| P26 | **Cost price is stored; no profit report in the MVP** | — | Margin data exists for later; no valuation policy to defend yet |
| P27 | **No customer merge.** Offer edit/rename instead | — | Merging ledgers is destructive and needs its own design |
| P28 | **Negative stock is allowed on explicit confirmation** | — | Real sales aren't blocked by lagging stock entry; the movement is recorded |
| V9 | **Voice navigation across six destinations** ("naya bill kholo", "grahak list") | — | The product is navigable without a mouse, not just dictatable |
| V10 | **Voice undo within 30 seconds**, implemented as a reversing entry — never a delete | — | Covers the "oops" case without breaking the append-only ledger |
| V11 | **Lists are read as top 3, then "aur bataun?"** | — | Turns stay short; the screen holds the full list |
| V12 | **Push-to-talk via long-press** as a fallback | — | An escape hatch when VAD misfires in a loud shop |
| V13 | **Names are stored as heard**; rendered per UI language. No transliteration | — | Avoids mangling the field where errors hurt most |
| V14 | **No proactive speech.** Speak only results, questions and warnings | — | No greetings, no screen narration |
| V15 | **Max 2 clarification options spoken at once** | — | Working-memory limit, not a technical one |
| V16 | **No wake word.** Listening starts after the tap | — | No always-listening privacy question, no TV false triggers |
| T12 | **The VPS is the MVP target**: 4 vCPU / 8 GB, HTTPS, pilot-facing | T7 (local only) | Local Compose remains the dev path; the local LLM profile is viable but contends for cores |
| T13 | **No CI.** `make eval` is run by hand before each deploy | — | The zero-money-error gate becomes a release checklist item, not an automated one |
| T14 | **Structured logs only** — no Sentry, no PostHog | — | Turn IDs and per-stage latency in logs; no third-party PII flow |
| T15 | **shadcn/ui + Tailwind, light theme only, no PWA** | — | One theme tuned for counter readability; install/offline deferred |
| T16 | **No India-only residency requirement** | — | DPDP consent still shipped; hosting region documented rather than promised |
| T17 | **DPDP consent screen at signup** — terms, privacy, and a plain line that voice goes to Sarvam when configured | — | One screen, Hindi + English, before the language gate |
| T18 | **One business per account; rename any time** | — | No business switcher, no tenant ambiguity; invoices keep their snapshot |
| T19 | **7-day sliding session; passwords minimum 8 characters, no complexity theatre** | T1 partial | Matches a counter device; length over symbol rules |
| T20 | **Account deletion via support/CLI only**, after a mandatory export | — | Nobody deletes a shop's books at 2 a.m. |
| T21 | **Backups are manual** (`mongodump`, documented) | — | Accepted operational risk for the pilot |
| A10 | **Cloud LLM is Groq** (OpenAI-compatible, LPU latency) | — | Fits the sub-second budget; same client as the local provider |
| A11 | **Entity resolution never lets a model choose an ID** — the model returns names, the server resolves them | — | A hallucinated ObjectId would write to the wrong customer's ledger |

---

## Explicitly deferred

Discounts and promotional pricing · WhatsApp invoice sharing · e-invoice/IRN · payment gateway
reconciliation · multi-user roles · purchase orders · batch/expiry tracking · iOS Safari · audio
retention and custom model fine-tuning · offline mode · regional languages beyond Hindi/English ·
app store builds.
