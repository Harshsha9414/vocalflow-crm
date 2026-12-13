# Voice UX

Version 1.1 · 2026-11-27

The conversation *is* the product. This document is the specification a developer implements and a
copywriter reviews — not inspiration.

---

## 0. The language gate (before onboarding)

The app cannot ask "which language?" by voice, because it does not yet know the language. So the
only text-first screen in the entire product comes first, immediately after signup:

```
┌──────────────────────────────────────────────┐
│                                              │
│            अपनी भाषा चुनिए                     │
│            Choose your language              │
│                                              │
│  ┌────────────────────────────────────────┐  │
│  │              हिंदी                      │  │   ← 72 px tall
│  └────────────────────────────────────────┘  │
│  ┌────────────────────────────────────────┐  │
│  │              English                   │  │
│  └────────────────────────────────────────┘  │
│  ┌────────────────────────────────────────┐  │
│  │        Hinglish  (हिंदी + English)      │  │
│  └────────────────────────────────────────┘  │
│                                              │
│            🔊  सुनकर चुनें                    │   ← optional, after first tap
└──────────────────────────────────────────────┘
```

- Labels are rendered **in their own script**. A user who reads only Devanagari must be able to find
  "हिंदी" without reading English.
- The choice is stored on the business (`ui_language`) and is changeable later from the header.
- No progress bar, no other field on this screen. One decision.
- If the user does nothing for 20 seconds, a slow pulse animation runs on the Hindi button (the
  plurality choice) — it hints without forcing.

Everything after this screen is spoken in the chosen language.

---

## 1. Turn anatomy

```
   ┌─────────┐  tap   ┌───────────┐ speech ┌──────────┐ silence ┌──────────────┐
   │  idle   │───────▶│ listening │───────▶│capturing │────────▶│ transcribing │
   └─────────┘        └───────────┘        └──────────┘ 350 ms  └──────┬───────┘
                                                                       │
   ┌───────────────────────────────────────────────────────────────────┘
   ▼
 parsing ──ambiguous──▶ clarifying ──answer──▶ parsing
   │
   ▼
 proposing ──"nahi" / tap No──▶ listening (context carried)
   │
   "haan" / tap Yes
   ▼
 committing ──▶ committed
```

Non-negotiable rules:

1. **A turn never spans two intents.** "Rakesh ka bill banao aur stock bhi kam kar do" → the bill
   intent wins; the app says what it's doing and asks about the rest afterwards.
2. **A turn ends in exactly one of four states:** committed, clarified, abandoned ("cancel"),
   or failed (escalated to type-in). Never "half-done".
3. **Context carries forward** for 10 minutes or until an explicit subject change: last customer,
   last item, last invoice. "Uska number badal do" must work.

---

## 2. The proposal card — "freeze and repeat"

Every write intent produces a **proposal**: a read-only card, visually locked until confirmed.

```
┌──────────────────────────────────────────────┐
│  🔒  नया ग्राहक  ·  New customer              │
│                                              │
│  राकेश शर्मा                                  │  ← 32 px, Devanagari, high contrast
│  98765 43210                                 │  ← grouped, monospace, 24 px
│  शर्मा हार्डवेयर, एम.जी. रोड                   │
│  ─────────────────────────────────────────   │
│  ⚠ 2 फ़ील्ड पक्के नहीं हैं (देखें)              │
│                                              │
│  ┌──────────────┐      ┌──────────────┐      │
│  │  ✓ हाँ, सेव  │      │  ✎ बदलें      │      │  ← 56 px tall
│  └──────────────┘      └──────────────┘      │
└──────────────────────────────────────────────┘
```

- **Numbers are the hero.** Quantities, rates, totals at 1.5× body size, right-aligned.
- **Money is never abbreviated.** ₹4,725.00, never ₹4.7k.
- **Uncertain fields are marked, not hidden.** ⚠ opens a per-field fix list.
- **The card is the only origin of a write.** No background saves.
- **Dismissing abandons.** It does not save.

### What is read aloud (TTS on)

| Field class | Read aloud? | Example |
|---|---|---|
| Money (rate, total, tax) | **Always** | "chaar hazaar saat sau pachchees rupaye" |
| Quantity + unit | **Always** | "paanch sau kilo gehu" |
| Customer identity | Always if they have an outstanding balance | "Rakesh Sharma, jinka baaki pachaas hazaar hai" |
| Name, address, email, notes | No — card only | |
| Item name | Once, inside the quantity phrase | "paanch sau kilo gehu" |
| GST breakup | No — card only, unless asked | |

This is decision V2. Reading every field turns a 40-second bill into a 4-minute one, and users stop
listening at field three — worse than not reading at all.

---

## 3. Billing: rate mode vs total mode

There is **no discount field** (P9). A negotiated price is expressed as a total, not a discount on a
list price. Every bill line is therefore in one of two modes:

### 3.1 Rate mode — the rate is authoritative

> "Sharma ji ke liye 10 kilo chawal, das rupaye per kilo"

```
qty = 10 kg · rate = ₹10.00/kg · amount = ₹100.00
```

Cue words: **"per kilo"**, **"kilo ke hisaab se"**, **"rate"**, **"das rupaye kilo"**.

### 3.2 Total mode — the amount is authoritative

> "Sharma ji ke liye 10 kilo chawal, total sau rupaye"

```
qty = 10 kg · amount = ₹100.00 · rate = ₹10.00/kg (derived, informational)
```

Cue words: **"total"**, **"poore"**, **"kul"**, **"sau rupaye mein"**, **"bill sau rupaye"**,
**"total bill amount"**.

### 3.3 The rules

| Situation | Behaviour |
|---|---|
| Explicit cue in either direction | Use that mode, no question |
| No cue, an amount was spoken | **Always ask exactly one question** (D1), showing both readings: "₹40 per kg (total ₹20,000), or ₹40 in total?" The answer is a one-turn clarification, then the card |
| Total mode with 1 line | Accepted; rate derived for display only |
| Total mode with 2+ lines | **Ask** which item the total belongs to — never distribute silently |
| Total mode, total not divisible by qty | Store the amount as authoritative; display the rate to 2 decimals with a "derived" marker; never let the row's arithmetic drift from the printed total |

**Why total mode stores the amount, not a computed rate:** ₹100 ÷ 3 kg = ₹33.333… and any stored
rate will eventually produce a row that doesn't add up. The amount is what the customer agreed to
pay; the rate is a derived display value. This is asserted in tests: for every total-mode line,
`line_amount == the stored amount` exactly.

### 3.4 GST in total mode

Tax is computed **inside** the total (inclusive), not added on top, because the user said "total
₹100" — that is the number the customer pays.

```
taxable = round(amount × 10000 / (10000 + gst_rate_bp))
tax     = amount − taxable
```

The card shows both the inclusive total and the extracted GST, so the owner can see the split. If
the business wants tax-exclusive pricing, that is a business setting (`gst_inclusive: true|false`),
defaulting to **inclusive** for total-mode lines.

### 3.5 Round-off

Invoice totals round to the nearest rupee with an explicit `round_off_paise` line on the PDF and the
card. It is the only adjustment on an invoice — there is no discount row.

### 3.6 Walk-in bills

> "Do kilo chawal, cash"

No customer is named. The bill attaches to the business's single **Cash Customer** (`is_walkin`),
which is never shown in the customer list or search. Three consequences the UI must handle:

- The proposal card shows **"कैश ग्राहक · Cash customer"** as the buyer, so the owner can see at a
  glance that this bill has no khata attached.
- The bill can still be settled, voided, and reported on; it simply cannot be chased for payment.
- If the owner later says "Rakesh ke naam karo", the invoice is **not edited** (P20). It is voided
  and reissued — with a spoken explanation: "Bill dobara banega, purana cancel ho jayega."

### 3.7 Opening balances and opening stock

Migrating off a paper khata happens on day one, not after three months of re-entry.

| Utterance | Writes | Card label |
|---|---|---|
| "Rakesh ka puraana baaki paanch hazaar" | `ledger_entries` debit, `reason: opening` | "पुराना बकाया · Opening balance" |
| "Paanch sau kilo gehu, opening stock" | `stock_movements` type `opening` | "शुरुआती स्टॉक · Opening stock" |

Both are ordinary append-only entries with their own type, so every report and reconciliation sees
them without a special case. Opening entries are allowed only during the first 30 days after
onboarding; afterwards the app suggests a normal adjustment instead, because an "opening" balance
entered six months later is almost always a mistake.

### 3.8 Navigation, undo, lists, and push-to-talk

**Navigation.** Six destinations are reachable by voice: `dashboard`, `new bill`, `customers`,
`stock`, `ledger`, `reports`. The intent is matched before any data intent, so "bill kholo" never
gets parsed as "create a bill with no lines".

**Undo.** "Undo karo" reverses the last committed action if it was committed less than 30 seconds
ago. The reversal is a **new** entry (opposite stock movement, reversing ledger entry, invoice
marked void), never a delete. After 30 seconds the app says: "Ab sirf cancel karke dobara bana
sakte hain" and offers the void path. Undo never applies to a payment that has already been
allocated across invoices — that needs an explicit statement correction.

**Lists.** Spoken answers are capped at three items, then "aur bataun?" The screen always shows the
full list. This is a working-memory limit, not a technical one: a person holding a phone at a
counter cannot retain eight names and amounts.

**Push-to-talk.** Long-press the mic to capture a single utterance and release to send. It exists
for the loud-shop case where VAD fires on a horn or a shout, and for users who prefer explicit
control. It is a fallback, never the default.

---

## 4. Silent Mode

When no TTS provider is configured (`TTS_PROVIDER=off`, or `auto` with no Sarvam key):

- Every spoken prompt becomes a **text prompt**, same position, same size, same wording.
- Confirmation is the proposal card with **हाँ / नहीं** buttons, ≥ 56 px tall.
- Spoken "haan" / "nahi" / "yes" / "no" still works, because STT is on. The buttons are the fallback,
  not the primary path.
- A quiet badge reads **"आवाज़ बंद · Voice off"**, with a one-line explanation on tap:
  "TTS के लिए Sarvam key चाहिए। अभी सब कुछ स्क्रीन पर दिखेगा।"
- Silent Mode must look *intentional*, not broken. No dead speaker icon.

**Known cost, stated plainly:** Silent Mode requires reading. Mitigations: 18 px minimum text, ₹ and
quantities as the largest elements, icons beside every action label, and the spoken "haan" path that
never requires reading a button.

---

## 5. Copy deck

Both languages maintained. Hindi is business Hindi (Hinglish register), not literary Hindi.

### 5.1 Onboarding — silent cards

Onboarding speaks nothing. Each question is text on a card; the owner taps **Speak answer**,
**Type answer**, or **Skip this step**. A voice answer is transcribed, sent to the LLM (except UPI,
which is parsed deterministically), and shown on a verification card with **Confirm**, **Say again**
and **Edit**. Nothing is saved until Confirm.

| # | Hindi | English | When |
|---|---|---|---|
| O1 | अपनी भाषा चुनिए | Choose your language | Language gate; tap or speak |
| O2 | आपके धंधे का नाम क्या है? | What is your business called? | Company-name question |
| O3 | मैंने सुना: **{transcript}** · धंधे का नाम: **{name}** | I heard: **{transcript}** · Business name: **{name}** | Company-name card |
| O4 | आपका धंधा क्या बेचता है? | What does your business sell? | Industry question |
| O5 | मैंने सुना: **{transcript}** · श्रेणी: **{industry}** | I heard: **{transcript}** · Industry: **{industry}** | Industry card |
| O6 | आपकी UPI ID क्या है? | What is your UPI ID? | UPI question |
| O7 | मैंने सुना: **{transcript}** · UPI ID: **{upi}** | I heard: **{transcript}** · UPI ID: **{upi}** | UPI card |
| O8 | — | Opening your shop… | After Confirm |

The card always shows the raw transcript, so the owner can see what was heard. **Type answer** is
available on every step, even when the microphone or STT is unavailable.

Skip defaults: language `en`, business name "`<owner>'s Shop`", industry `other`, UPI deferred. A
skipped value can be changed later in Settings.

UPI capture is skippable and repeatable from Settings. A misheard VPA is worse than a missing one:
if the deterministic parser cannot produce a valid VPA, the card asks for Retry or Edit rather than
storing a guess. The UPI transcript is never sent to the LLM.

### 5.2 Working turns

| # | Hindi | English | When |
|---|---|---|---|
| W1 | बोलिए… | Listening… | Mic open |
| W2 | सुन रहा हूँ… | Listening… | Capturing |
| W3 | एक सेकंड… | One second… | Slow path |
| W4 | समझ नहीं आया। फिर से बोलिए — जैसे "राकेश शर्मा, नौ आठ सात छह…" | Didn't catch that. Say it again — for example "Rakesh Sharma, nine eight seven six…" | 1st failure |
| W5 | फिर भी समझ नहीं आया। नीचे लिखकर बता दीजिए। | Still not getting it. Please type it below. | 2nd failure |
| W6 | हाँ, सेव कर दिया। | Saved. | Commit success |
| W7 | रद्द कर दिया। कुछ और? | Cancelled. Anything else? | Abandon |
| W8 | ये रकम गलत लग रही है। एक बार फिर बताइए। | That amount doesn't look right. Tell me once more. | Validation failure |
| W9 | **{a}** पहले, या **{b}** पहले? | **{a}** first, or **{b}** first? | Two intents in one breath |
| W10 | पैसा पहले से जमा है — **{amount}**. इस बिल में लगा दिया। | You already have **{amount}** on account — applied to this bill. | Advance applied |
| W11 | पिछला काम वापस कर दिया। | Undone. | Undo success |
| W12 | **{name}** का पुराना बकाया कितना है? | What's **{name}**'s existing outstanding balance? | Opening balance |
| W13 | बिल दोबारा बनेगा, पुराना रद्द हो जाएगा। ठीक है? | The bill will be reissued and the old one cancelled. Okay? | Correcting a named bill |

### 5.3 Disambiguation

| # | Hindi | English | When |
|---|---|---|---|
| D1 | **{r}** रुपये प्रति **{unit}**, या **कुल {t}** रुपये? | **₹{r}** per **{unit}**, or **₹{t}** in total? | Rate vs total |
| D2 | **{name}** पहले से मौजूद है, बकाया **{amount}** है। पुराना अपडेट करें, या नया जोड़ें? | **{name}** already exists with **{amount}** outstanding. Update, or add as new? | Duplicate phone |
| D3 | स्टॉक में सिर्फ़ **{qty} {unit}** है। फिर भी **{asked}** बेचें? | Only **{qty} {unit}** in stock. Sell **{asked}** anyway? | Negative stock |
| D4 | कौन सा **{item}**? — {a}, {b} | Which **{item}**? — {a}, {b} | Fuzzy item match |
| D5 | **{word}** समझ नहीं आया। क्या आप **{guess}** कह रहे हैं? | I didn't get **{word}**. Did you mean **{guess}**? | Low-confidence token |
| D6 | **{total}** रुपये किस चीज़ के? — {line1}, {line2} | Which item is **₹{total}** for? — {line1}, {line2} | Total mode, multi-line |

### 5.4 Queries

| # | Hindi | English |
|---|---|---|
| Q1 | **{item}** का स्टॉक **{qty} {unit}** बचा है। | **{qty} {unit}** of **{item}** left. |
| Q2 | **{customer}** का बकाया **{amount}** है। | **{customer}** has **{amount}** outstanding. |
| Q3 | आज की बिक्री **{amount}** हुई, **{n}** बिल। | Today's sales: **{amount}**, **{n}** bills. |
| Q4 | इस महीने **{amount}** की बिक्री हुई। | This month: **{amount}** in sales. |
| Q5 | ये चीज़ें कम हो रही हैं — {list}. | Running low — {list}. |

### 5.5 Coaching and errors

| # | Hindi | English | When |
|---|---|---|---|
| E1 | आवाज़ नहीं आ रही। माइक की अनुमति दें। | No audio. Please allow microphone access. | Permission denied |
| E2 | आस-पास शोर है। थोड़ा पास आकर बोलिए। | It's noisy. Come a little closer and speak. | Low SNR |
| E3 | इंटरनेट धीमा है। एक सेकंड रुकिए। | Slow connection. One moment. | Provider timeout |
| E4 | कुछ गड़बड़ हो गई। आपका डेटा सुरक्षित है। फिर से कोशिश करें। | Something went wrong. Your data is safe. Try again. | 5xx |

E4 always says the data is safe. The most damaging thing a financial tool can do is leave a shop
owner unsure whether a bill was recorded.

---

## 6. Intent catalogue

| Intent | Canonical | Accepted variants (examples) | Required slots |
|---|---|---|---|
| `customer.create` | add customer | "naya grahak jodo", "customer add karo", "Rakesh Sharma jodo", "नया ग्राहक" | name *(or phone)* |
| `customer.update` | update customer | "Rakesh ka number badal do", "address theek karo" | customer ref + field |
| `customer.find` | find customer | "Rakesh ko dhoondo", "Rakesh ka number" | customer ref |
| `stock.add` | add stock | "500 kilo gehu aaya", "stock mein daalo", "maal aaya" | item, qty, unit |
| `stock.adjust` | adjust stock | "10 kilo kharab ho gaya", "stock kam karo" | item, qty, unit, reason |
| `stock.query` | how much stock | "kitna gehu bacha hai", "gehu stock", "stock batao" | item |
| `invoice.create` | make a bill | "bill banao", "Rakesh ka bill", "invoice banao" | customer + ≥1 line |
| `invoice.addLine` | add item to bill | "das kilo chawal das rupaye kilo", "total sau rupaye" | item, qty, mode |
| `invoice.finalize` | finish bill | "bas", "bill pakka karo" | — |
| `invoice.markPaid` | mark paid | "Rakesh ne paisa de diya", "payment aa gayi" | customer/invoice, amount |
| `payment.record` | record payment | "das hazaar jama karo" | customer, amount |
| `ledger.query` | balance | "Rakesh ka kitna baaki hai", "baaki batao" | customer |
| `sales.query` | sales total | "aaj ki sale kitni hui", "is mahine ki bikri" | period |
| `pdf.get` | send bill | "bill ka PDF bhejo", "print karo" | invoice ref |
| `export.get` | export | "Excel mein do", "CSV bhejo" | dataset |
| `nav.open` | open screen | "naya bill kholo", "grahak list", "dashboard", "stock kholo" | destination |
| `undo` | undo | "undo karo", "last wala hatao", "wapas karo" | — |
| `customer.openingBalance` | opening balance | "Rakesh ka puraana baaki paanch hazaar" | customer, amount |
| `invoice.walkin` | cash bill | "cash bill", "bina naam ka bill", "walk-in bill" | ≥1 line |
| `confirm` | yes | "haan", "theek hai", "sahi hai", "yes", "ok", "save karo" | — |
| `deny` | no | "nahi", "galat hai", "no", "cancel", "ruko" | — |
| `edit` | change it | "badlo", "galat hai", "edit karo" | — |

Anything outside this table falls to the LLM extractor, then to `clarify`.

---

## 7. Disambiguation rules

### 7.1 Hindi number words

| Spoken | Value | | Spoken | Value |
|---|---|---|---|---|
| ek / do / teen | 1–3 | | sava | 1.25× |
| paanch / chhah / saat | 5–7 | | dedh | 1.5× |
| aath / nau / das | 8–10 | | dhai | 2.5× |
| pandrah / bees / pachchees | 15/20/25 | | paune | (n − 0.25)× |
| pachaas / sau / dhai sau | 50/100/250 | | sava sau | 125 |
| hazaar / dedh hazaar | 1,000/1,500 | | lakh | 100,000 |
| chalis / nabbey | 40/90 | | aadha | 0.5× |

Units: `nag` = piece, `darjan` = 12, `peti` = box, `bori` = bag, `thaili` = small bag. A unit not in
the conversion table is stored verbatim — never dropped.

### 7.2 Names

- Never "correct" a name into a dictionary word. "Rakesh" must not become "Rakes".
- If confidence < 0.75, ask D5 with the top two candidates.
- Store as spoken. Display Devanagari only if STT returned Devanagari or the user's language is
  Hindi; never transliterate silently.
- **Phone is the identity anchor, not the name.** Two "Rakesh Sharma" with different phones are two
  customers.

### 7.3 Phone numbers

- Read back grouped `98765 43210`, never as one blob.
- Audio confirms only the last four digits; the card shows all ten.
- Reject < 10 digits with a re-prompt. Never truncate or pad.

---

## 8. Error recovery ladder

| Attempt | Behaviour | Cost |
|---|---|---|
| 1 | Re-ask with a **different** example, narrowed to the missing slot | 0 extra taps |
| 2 | Re-ask once more, slower, offering the two best guesses | 0 extra taps |
| 3 | **Type-in panel** slides up | one keyboard |

The panel:

- Pre-filled with the best transcript, cursor at end — never empty.
- One field if the intent is simple; a small form if it's an invoice.
- Submitting produces the **same proposal card**. Same confirmation, same commit path.
- Collapses automatically after the next successful voice turn.

At every clarification, **at most two options are spoken** (V15). The screen may show three or more,
but only two are ever read aloud — a third spoken choice is noise, not help.

---

## 9. Barge-in and echo

1. Keep the mic open during TTS; `echoCancellation: true` is the first line of defence.
2. Ignore the first **150 ms** of input after playback starts (AEC convergence).
3. Require **≥ 200 ms** of speech-like energy above the adaptive noise floor to interrupt.
4. On interrupt, stop playback within **200 ms**.
5. After transcription, discard as echo if the utterance is (a) a substring of what the assistant
   just said, or (b) > 80% token overlap with it. Otherwise it's a real turn.
6. If discarded, resume from the start of the current **sentence**, not mid-word and not from the
   beginning of the message.

No AEC available (some Android WebViews) → degrade to half-duplex: mute while speaking, show a
"बोलने के लिए टैप करें" interrupt button. Barge-in becomes one tap rather than broken.

---

## 10. Noise

| Layer | Action |
|---|---|
| Capture | `echoCancellation`, `noiseSuppression`, `autoGainControl`, mono, 16 kHz |
| Client denoise | RNNoise (WASM) before VAD |
| VAD | Silero; threshold calibrated from the first 1.5 s of ambient noise |
| Endpointing | 350 ms silence; 700 ms when the noise floor is high |
| Server | Optional GTCRN enhancement before STT when SNR is flagged low |
| Behaviour | If SNR stays low for 2 turns, prompt E2 once. Do not nag |
| Manual fallback | Long-press the mic for push-to-talk when VAD keeps misfiring (V12) |

**Honest limit:** a whisper in a loud shop cannot be made reliable by software. We optimise for
"normal voice, moderate noise", coach once, and escalate to type-in without blaming the user.

---

## 11. First run

The tap-to-start screen does four jobs before any audio plays:

1. One line of explanation: "बोलकर अपना हिसाब रखें।"
2. Requests the mic **at the moment of the tap**, so the permission prompt has context.
3. Shows a 3-second waveform demo, so "listening" is visibly different from "frozen".
4. Language was already chosen upstream — do not ask twice.

There is **no wake word** (V16). Listening begins after the tap and stops on the session's "रोकें"
control. An always-listening wake word was rejected: it invites a privacy objection we don't need,
drains battery, and misfires on a shop's television.

The app never speaks unprompted on entering a screen (V14). It speaks results, questions and
warnings — nothing else.

Mic denied → E1 plus a large "फिर कोशिश करें" button and a text alternative. Never a dead screen.

---

## 12. Accessibility

- Body ≥ 18 px; primary amounts 24–32 px.
- Tap targets ≥ 48 px; primary actions ≥ 56 px.
- Contrast ≥ 4.5:1 text, ≥ 3:1 large text and controls.
- Every icon has a text label. No icon-only actions.
- Type-in panel fully keyboard operable and labelled.
- Indian digit grouping: ₹1,23,456.00.
- Errors never rely on colour alone — glyph plus word.
- The transcript is always visible, so a user can point at what was heard and say "yeh galat hai".

---

## 13. What the user should feel

> "It heard me. It repeated it back. It was right. It saved."

Three seconds of certainty, fifty times a day. Everything above protects that feeling — the
confirmation gate, the tone, the refusal to guess, and the insistence that the data is safe when
something breaks.
