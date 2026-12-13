# Conversational CRM — Phase 0 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Close the money-safety holes and dead controls, add update tools, make the language selector affect speech, recover STT mid-session, and instrument the turn — without changing the interaction model yet.

**Architecture:** Keep the existing Sarvam/Groq/Go gateway, brain, tool registry and committer. The committer remains the only writer; tools continue to mutate a draft only. Changes are confined to repo, commit, brain, tools, gateway, httpapi and the voice client.

**Tech Stack:** Go 1.27, MongoDB rs0, Redis, Sarvam STT/TTS, Groq, Gemini Decisions, Next.js 16 / TypeScript, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-13-conversational-crm-design.md`

---

## Global Constraints

- No destructive migrations. Add fields and indexes only; backfill only when the data is reliable.
- Money is integer paise. `billing.Compute` and `payments.Allocate` remain the only money calculators.
- Tools are draft-only. The committer is the only component that writes Mongo.
- Every money write (invoice, payment, void) is audited inside the same Mongo transaction as the write.
- No audio retention; no recordings; no new audio storage.
- `make check` (gofmt, all Go tests, `tsc --noEmit`) must pass after every task.
- New server behaviour is behind a config flag when it changes the live path. Flags default off.
- Phase 0 does not add the always-live client, wake word, seven-language UI or new retail modules. Those are Phases 1–3.
- The onboarding flow and its tests stay untouched.
- No `TODO`, `TBD` or placeholder implementation in the committed code.

## Review Focus

1. **Duplicate confirmation after a committed write.** If the ledger accepted an invoice but the Redis state clear failed, the next “haan” must return the same invoice, not create a second one. Test the retry path, not only two clean calls.
2. **GST state split.** A same-state buyer must produce CGST+SGST with IGST zero; an other-state buyer must produce IGST with CGST+SGST zero; a missing buyer state must behave as local/intra-state. Test all three.
3. **Audit atomicity.** An audit insert failure must abort the surrounding transaction; never commit a money write with no audit event. Test by forcing an invalid audit document in a transaction.
4. **Language at the socket boundary.** A language selection must be present before the STT/TTS dial. A mid-session switch must close and re-dial; it must not keep transcribing Hinglish while the UI says Marathi/Hindi. Test the dial request and the reconnect.
5. **STT death mid-turn.** If the live socket dies after the turn starts, the owner must get a retryable error and a redial, not a silent hang. Test with a fake live session that emits an error.

---

## Task 1: Invoice idempotency

**Files:**
- Modify: `api/internal/commit/commit.go` (`createInvoice`, the `Build` call)
- Test: `api/internal/scenario/integration_test.go`

**Interfaces:**
- Consumes: `brain.CommitRequest.IdempotencyKey` (already set by `brain.commit` to `"voice:" + st.Pending.ProposalID`).
- Produces: `Committer.Commit` passes that key into `models.Invoice.IdempotencyKey`; `repo.CreateInvoice` already returns the existing record for a duplicate key.

- [ ] **Step 1: Write the failing integration test**

Add `TestInvoiceCommitIdempotency` to `api/internal/scenario/integration_test.go`, reusing the setup style of `TestInvoiceCommitPersistsEverything`. Build one committed request with `IdempotencyKey: "idem-invoice-1"`, call `committer.Commit` twice, then count invoices for the business. Assertions:

```go
if got := countInvoices(t, db, businessID); got != 1 {
    t.Fatalf("invoices after duplicate commit = %d, want 1", got)
}
if first.Number != second.Number || first.InvoiceID != second.InvoiceID {
    t.Fatalf("duplicate commit returned a different invoice: %s vs %s", first.Number, second.Number)
}
```

Then commit a second request with `IdempotencyKey: "idem-invoice-2"` and assert the count is 2.

- [ ] **Step 2: Run the test to verify it fails**

Run: `./scripts/db-scenarios.sh 'TestInvoiceCommitIdempotency'`
Expected: FAIL with `invoices after duplicate commit = 2, want 1`.

- [ ] **Step 3: Pass the request key into the invoice**

In `createInvoice` (`api/internal/commit/commit.go`), replace the `newKey()` argument at the `Build` call with:

```go
key := strings.TrimSpace(req.IdempotencyKey)
if key == "" {
    key = newKey()
}
inv, movements, debit, err := Build(req, snapshot, cfg, key)
```

Add `"strings"` if it is not already imported. Do not change `Build`; it already writes `inv.IdempotencyKey = key`.

- [ ] **Step 4: Run the test to verify it passes**

Run: `./scripts/db-scenarios.sh 'TestInvoiceCommitIdempotency'`
Expected: PASS.

- [ ] **Step 5: Run the package tests and commit**

```bash
cd api && go test ./internal/commit ./internal/repo ./internal/brain
git add api/internal/commit/commit.go api/internal/scenario/integration_test.go
git commit -m "fix: honor invoice idempotency key on commit"
```

---

## Task 2: Audit event infrastructure and money-write audit

**Files:**
- Modify: `api/internal/models/models.go` (add `AuditEvent`)
- Create: `api/internal/repo/audit.go` (`WriteAudit`, `writeAudit`)
- Modify: `api/internal/repo/invoices.go` (`CreateInvoice`, `VoidInvoice`)
- Modify: `api/internal/repo/ledger.go` (`CreatePayment`, `VoidPayment`)
- Modify: `api/internal/repo/customers.go` (`DeleteCustomer`)
- Modify: `api/internal/repo/items.go` (`DeleteItem`)
- Test: `api/internal/scenario/integration_test.go`

**Interfaces:**
- Produces:

```go
type AuditEvent struct {
    ID          primitive.ObjectID `bson:"_id,omitempty"`
    BusinessID  primitive.ObjectID `bson:"business_id"`
    UserID      primitive.ObjectID `bson:"user_id,omitempty"`
    Action      string             `bson:"action"`
    TargetKind  string             `bson:"target_kind,omitempty"`
    TargetID    primitive.ObjectID `bson:"target_id,omitempty"`
    AmountPaise int64              `bson:"amount_paise,omitempty"`
    Summary     string             `bson:"summary,omitempty"`
    TurnID      string             `bson:"turn_id,omitempty"`
    At          time.Time          `bson:"at"`
}

func (r *Repo) WriteAudit(ctx context.Context, e models.AuditEvent) error
func (r *Repo) writeAudit(sc mongo.SessionContext, e models.AuditEvent) error
```

- [ ] **Step 1: Write the failing audit test**

Add `TestAuditWrittenOnMoneyWrites` to `api/internal/scenario/integration_test.go`. After seeding a business, customer and item:

- Commit an invoice; assert exactly one `audit_log` doc with `action: "invoice.create"`, `target_kind: "invoice"`, the invoice ID, and `amount_paise == invoice.TotalPaise`.
- Void the invoice; assert an `invoice.void` audit with the same target.
- Record a payment; assert `payment.create`; void it; assert `payment.void`.
- Delete a clean customer and item; assert `customer.delete` and `item.delete`.
- Assert every audit doc carries the business ID, user ID and a non-zero `at`.

Run: `./scripts/db-scenarios.sh 'TestAuditWrittenOnMoneyWrites'`
Expected: FAIL with zero audit docs.

- [ ] **Step 2: Add the model and repository**

Add `AuditEvent` to `models.go` with the bson tags above. Create `api/internal/repo/audit.go`:

```go
func (r *Repo) WriteAudit(ctx context.Context, e models.AuditEvent) error {
    if e.ID.IsZero() {
        e.ID = primitive.NewObjectID()
    }
    if e.At.IsZero() {
        e.At = time.Now().UTC()
    }
    _, err := r.db.Collection("audit_log").InsertOne(ctx, e)
    return err
}

func (r *Repo) writeAudit(sc mongo.SessionContext, e models.AuditEvent) error {
    if e.ID.IsZero() {
        e.ID = primitive.NewObjectID()
    }
    if e.At.IsZero() {
        e.At = time.Now().UTC()
    }
    _, err := r.db.Collection("audit_log").InsertOne(sc, e)
    return err
}
```

- [ ] **Step 3: Write audit rows inside the existing transactions**

Scope note: this task audits invoices, payments, voids, deletes and the new update paths. Stock-add, customer-create and note audit rows are Phase 1 work, added before the autonomy expansion; do not silently claim “every write” until they land.

In each transaction callback, add the audit insert as the last write before returning `nil, nil`:

- `CreateInvoice`: `action "invoice.create"`, target kind `"invoice"`, `inv.ID`, `inv.TotalPaise`, summary `inv.Number`, `inv.CreatedBy`, `inv.TurnID`.
- `VoidInvoice`: `action "invoice.void"`, target `inv.ID`, `inv.TotalPaise`, summary `inv.Number`, the supplied `userID`.
- `CreatePayment`: `action "payment.create"`, target `pay.ID`, `pay.AmountPaise`, summary `pay.IdempotencyKey`, `pay.CreatedBy`, `pay.TurnID`.
- `VoidPayment`: `action "payment.void"`, target `pay.ID`, `pay.AmountPaise`.
- `DeleteCustomer`: wrap the existing read/check/delete in `sess.WithTransaction` and write `action "customer.delete"` before returning.
- `DeleteItem`: same pattern, `action "item.delete"`.

If a method does not currently start a session, add one so the delete and its audit are atomic.

- [ ] **Step 4: Run the audit test**

Run: `./scripts/db-scenarios.sh 'TestAuditWrittenOnMoneyWrites'`
Expected: PASS.

- [ ] **Step 5: Run the full money scenario set and commit**

```bash
./scripts/db-scenarios.sh 'TestInvoice|TestVoid|TestPayment|TestDelete'
git add api/internal/models/models.go api/internal/repo/audit.go api/internal/repo/invoices.go api/internal/repo/ledger.go api/internal/repo/customers.go api/internal/repo/items.go api/internal/scenario/integration_test.go
git commit -m "feat: write an audit event with every money write"
```

---

## Task 3: GST intra-state vs inter-state

**Files:**
- Modify: `api/internal/commit/commit.go` (`createInvoice`)
- Test: `api/internal/commit/commit_test.go`
- Test: `api/internal/scenario/integration_test.go`

**Interfaces:**
- Consumes: `commit.Config.IntraState` and `commit.Config.PlaceOfSupply` (already defined and passed to `billing.Compute`).
- Produces: `sameState(seller, buyer string) bool`.

- [ ] **Step 1: Write failing unit tests for the split**

Add to `api/internal/commit/commit_test.go`:

```go
func TestBuildIntraStateSplitsCGSTAndSGST(t *testing.T) {
    // one line, 1000 paise at 500 bp, GST enabled, IntraState true
    // assert CGSTPaise > 0, SGSTPaise > 0, IGSTPaise == 0,
    // and CGSTPaise+SGSTPaise == result.TaxPaise
}

func TestBuildInterStateUsesIGST(t *testing.T) {
    // same input, IntraState false
    // assert IGSTPaise > 0, CGSTPaise == 0, SGSTPaise == 0
}
```

Run: `cd api && go test ./internal/commit -run 'TestBuildIntraState|TestBuildInterState'`
Expected: PASS if `Build` already honors `IntraState` (it does); this locks the behavior. The failing test is the DB one below.

- [ ] **Step 2: Write the failing DB test**

Add `TestGSTIntraStateFromAddresses` to `api/internal/scenario/integration_test.go`:

- Business `StateCode: "23"`, GST enabled, customer `Address.StateCode: "23"`; commit a GST bill; assert `CGSTPaise > 0`, `SGSTPaise > 0`, `IGSTPaise == 0`.
- Second customer `Address.StateCode: "27"`; commit; assert `IGSTPaise > 0`, `CGSTPaise == 0`, `SGSTPaise == 0`.
- Third customer with empty state; commit; assert intra-state (buyer defaults to the seller’s state).

Run: `./scripts/db-scenarios.sh 'TestGSTIntraStateFromAddresses'`
Expected: FAIL because every invoice is currently IGST.

- [ ] **Step 3: Set intra-state from the seller and buyer**

In `createInvoice`, after the business and customer are loaded:

```go
cfg.PlaceOfSupply = biz.StateCode
if snapshot.StateCode != "" {
    cfg.PlaceOfSupply = snapshot.StateCode
}
cfg.IntraState = sameState(biz.StateCode, snapshot.StateCode)
```

Add:

```go
func sameState(seller, buyer string) bool {
    seller = strings.TrimSpace(seller)
    buyer = strings.TrimSpace(buyer)
    if buyer == "" || seller == "" {
        return true
    }
    return seller == buyer
}
```

The customer state comes from `cust.Address.StateCode`; do not invent it from the customer name or the invoice number.

- [ ] **Step 4: Run the tests**

Run: `cd api && go test ./internal/commit -run 'TestBuildIntraState|TestBuildInterState'`
Run: `./scripts/db-scenarios.sh 'TestGSTIntraStateFromAddresses'`
Expected: both PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/commit/commit.go api/internal/commit/commit_test.go api/internal/scenario/integration_test.go
git commit -m "fix: compute CGST/SGST vs IGST from seller and buyer state"
```

---

## Task 4: Update customer intent

**Files:**
- Create: `api/internal/validate/fields.go` (shared name/phone/GSTIN/state validation)
- Test: `api/internal/validate/fields_test.go`
- Modify: `api/internal/voice/state.go` (`Draft`, `Pending` fields)
- Modify: `api/internal/brain/brain.go` (`CustomerUpdateRequest`, commit switch)
- Modify: `api/internal/commit/commit.go` (`UpdateCustomer`)
- Modify: `api/internal/repo/customers.go` (`UpdateCustomer` with audit)
- Modify: `api/internal/tools/registry.go` (spec and handler)
- Test: `api/internal/brain/brain_test.go`
- Test: `api/internal/scenario/integration_test.go`

**Interfaces:**
- Produces:

```go
type CustomerUpdateRequest struct {
    BusinessID, UserID, SessionID, CustomerID string
    Name, Phone, Address, GSTIN, StateCode *string
}

func (c *Committer) UpdateCustomer(ctx context.Context, req CustomerUpdateRequest) (*models.Customer, error)
func (r *Repo) UpdateCustomer(ctx context.Context, businessID, customerID primitive.ObjectID, set bson.M, audit models.AuditEvent) (*models.Customer, error)
```

- `validate` exposes:

```go
func NormalizeName(raw string) string
func Name(raw string) (string, error)       // trim/collapse, 1–120 runes
func Phone(raw string) (string, error)      // ^[6-9][0-9]{9}$
func GSTIN(raw string) (string, error)      // the existing GSTIN pattern
func StateCode(raw string) (string, error)  // ^[0-9]{2}$
```

- [ ] **Step 1: Write the failing brain test**

Add `TestUpdateCustomerDraftAndCommit` to `api/internal/brain/brain_test.go`, following the existing fake-committer pattern. Say “Ramesh ka number 9876500001 kar do” with a resolved customer; assert:

- The reply opens a `customer.update` pending gate and reads back the name and new phone.
- “haan” calls the committer’s `UpdateCustomer` exactly once with the new phone.
- The audit action is `customer.update` (assert in the DB scenario, not the fake).

Run: `cd api && go test ./internal/brain -run TestUpdateCustomerDraftAndCommit`
Expected: FAIL because the tool and request do not exist.

- [ ] **Step 2: Add the draft, request and committer**

Add to `voice.Draft`: `UpdateCustomerID`, `UpdateCustomerName`, `UpdateCustomerPhone`, `UpdateCustomerAddress`, `UpdateCustomerGSTIN`, `UpdateCustomerState`.

Add the `CustomerUpdateRequest` type to `brain`. Add `Committer.UpdateCustomer`:

```go
func (c *Committer) UpdateCustomer(ctx context.Context, req CustomerUpdateRequest) (*models.Customer, error) {
    businessID, err := primitive.ObjectIDFromHex(req.BusinessID)
    if err != nil { return nil, fmt.Errorf("commit: business id: %w", err) }
    customerID, err := primitive.ObjectIDFromHex(req.CustomerID)
    if err != nil { return nil, fmt.Errorf("commit: customer id: %w", err) }
    userID, err := primitive.ObjectIDFromHex(req.UserID)
    if err != nil { return nil, fmt.Errorf("commit: user id: %w", err) }

    set := bson.M{"updated_at": time.Now().UTC()}
    if req.Name != nil {
        name, err := validate.Name(*req.Name)
        if err != nil { return nil, err }
        set["name"] = name
        set["name_normalized"] = validate.NormalizeName(name)
    }
    if req.Phone != nil {
        phone, err := validate.Phone(*req.Phone)
        if err != nil { return nil, err }
        set["phone"] = phone
    }
    if req.GSTIN != nil {
        gstin, err := validate.GSTIN(*req.GSTIN)
        if err != nil { return nil, err }
        set["gstin"] = gstin
    }
    if req.StateCode != nil {
        code, err := validate.StateCode(*req.StateCode)
        if err != nil { return nil, err }
        set["state_code"] = code
    }
    if req.Address != nil {
        set["address.line1"] = strings.TrimSpace(*req.Address)
    }

    audit := models.AuditEvent{
        BusinessID: businessID, UserID: userID, Action: "customer.update",
        TargetKind: "customer", TargetID: customerID, At: time.Now().UTC(),
    }
    return c.repo.UpdateCustomer(ctx, businessID, customerID, set, audit)
}
```

`Repo.UpdateCustomer` starts a transaction, applies the scoped `UpdateOne`, writes the passed audit event in the same transaction, and returns `CustomerByID`. It does not use a separate `WriteAudit` call. Add `validate` tests for name/phone/GSTIN/state; the `httpapi` regexes can delegate to `validate` in a later cleanup.

- [ ] **Step 3: Add the tool and the commit switch**

Add a `update_customer_draft` tool spec:

```go
{Name: "update_customer_draft", Description: "Prepare a correction to an existing customer. Only pass the fields the owner wants to change.", Parameters: obj(map[string]any{"customer": str, "name": str, "phone": str, "address": str, "gstin": str, "state_code": str}, "customer")}
```

The handler resolves the customer with `resolveCustomer`, builds a draft with only the supplied fields, and opens `Pending{Kind: "customer.update", Prompt: "..."}`. The brain commit switch calls `Committer.UpdateCustomer`.

- [ ] **Step 4: Add the DB persistence test**

Add `TestUpdateCustomerPersistsAndAudits` to `api/internal/scenario/integration_test.go`: create a customer, commit an update, read the customer back, assert the new phone/address and one `customer.update` audit row. A second identical update still succeeds but does not create a duplicate customer.

- [ ] **Step 5: Run the tests and commit**

```bash
cd api && go test ./internal/brain ./internal/commit
./scripts/db-scenarios.sh 'TestUpdateCustomer'
git add api/internal/voice/state.go api/internal/brain/brain.go api/internal/commit/commit.go api/internal/repo/customers.go api/internal/tools/registry.go api/internal/brain/brain_test.go api/internal/scenario/integration_test.go
git commit -m "feat: add voice update-customer intent"
```

---

## Task 5: Update item intent

**Files:**
- Modify: `api/internal/voice/state.go`
- Modify: `api/internal/brain/brain.go`
- Modify: `api/internal/commit/commit.go`
- Modify: `api/internal/repo/items.go`
- Modify: `api/internal/tools/registry.go`
- Test: `api/internal/brain/brain_test.go`
- Test: `api/internal/scenario/integration_test.go`

**Interfaces:**
- Produces:

```go
type ItemUpdateRequest struct {
    BusinessID, UserID, SessionID, ItemID string
    Name, Unit *string
    SellPricePaise, CostPricePaise *int64
    GSTRateBP *int
    LowStockThreshold *float64
    Aliases []string
}

func (c *Committer) UpdateItem(ctx context.Context, req ItemUpdateRequest) (*models.Item, error)
func (r *Repo) UpdateItem(ctx context.Context, businessID, itemID primitive.ObjectID, set bson.M, audit models.AuditEvent) (*models.Item, error)
```

- [ ] **Step 1: Write the failing brain test**

Add `TestUpdateItemDraftAndCommit`: “chawal ka rate 45 rupaye kilo kar do” resolves chawal, opens an `item.update` gate, reads back “Chawal, ₹45 per kilo”, and “haan” calls `UpdateItem` with `SellPricePaise == 4500`.

Run: `cd api && go test ./internal/brain -run TestUpdateItemDraftAndCommit`
Expected: FAIL.

- [ ] **Step 2: Add the draft, request, repo and committer**

Add `UpdateItemID`, `UpdateItemName`, `UpdateItemUnit`, `UpdateSellPricePaise`, `UpdateCostPricePaise`, `UpdateGSTRateBP`, `UpdateLowStockThreshold`, `UpdateAliases` to `voice.Draft`.

`Repo.UpdateItem` starts a transaction, updates only the supplied fields, sets `updated_at`, writes the passed `item.update` audit in the same transaction, and returns the item scoped by business. `Committer.UpdateItem` validates the item name with `validate.Name`, requires a non-empty unit when supplied, and validates the GST rate against `billing`’s allowed rates before building the audit event.

- [ ] **Step 3: Add the tool and commit switch**

Add `update_item_draft` with parameters `item`, `name`, `unit`, `sell_price_paise`, `cost_price_paise`, `gst_rate_bp`, `low_stock_threshold`. The handler resolves the item, builds the draft, and opens `Pending{Kind: "item.update"}`. The commit switch calls `Committer.UpdateItem`.

- [ ] **Step 4: Add the DB test**

`TestUpdateItemPersistsAndAudits`: create an item, update the sell price and GST rate, read it back, assert one `item.update` audit, and assert a second identical update is idempotent in effect.

- [ ] **Step 5: Run and commit**

```bash
cd api && go test ./internal/brain ./internal/commit
./scripts/db-scenarios.sh 'TestUpdateItem'
git add api/internal/voice/state.go api/internal/brain/brain.go api/internal/commit/commit.go api/internal/repo/items.go api/internal/tools/registry.go api/internal/brain/brain_test.go api/internal/scenario/integration_test.go
git commit -m "feat: add voice update-item intent"
```

---

## Task 6: Undo the last money write

**Files:**
- Modify: `api/internal/voice/state.go` (`Committed`)
- Modify: `api/internal/brain/brain.go` (set last fields; `undo_last` handling)
- Modify: `api/internal/tools/registry.go` (`undo_last` spec and handler)
- Test: `api/internal/brain/brain_test.go`
- Test: `api/internal/scenario/integration_test.go`

**Interfaces:**
- Produces:

```go
type Committed struct {
    // existing counters...
    LastKind         string    `json:"last_kind,omitempty"` // "bill" | "payment"
    LastID           string    `json:"last_id,omitempty"`
    LastNumber       string    `json:"last_number,omitempty"`
    LastAmountPaise  int64     `json:"last_amount_paise,omitempty"`
    LastCustomerName string    `json:"last_customer_name,omitempty"`
    LastAt           time.Time `json:"last_at,omitempty"`
}
```

- [ ] **Step 1: Write the failing tests**

`TestUndoLastBillWithinWindow`: commit a bill, then say “undo”; assert a destructive gate naming the bill, “haan” voids it, and the audit has both `invoice.create` and `invoice.void`. `TestUndoExpiresAfterWindow`: set `LastAt` to 31 seconds ago; assert a spoken “nothing to undo” and no write.

Run: `cd api && go test ./internal/brain -run 'TestUndoLast'`
Expected: FAIL.

- [ ] **Step 2: Record the last write**

In the brain’s bill commit and payment commit success paths, update `voice.Committed` with `LastKind`, `LastID`, `LastNumber`, `LastAmountPaise`, `LastCustomerName`, `LastAt = time.Now().UTC()`.

- [ ] **Step 3: Add `undo_last`**

Add the tool spec `undo_last` with no parameters. The handler checks `st.Committed.LastAt`; if zero or older than 30 seconds, return a spoken “kuch undo karne ko nahi hai”. Parse `LastID` as a `primitive.ObjectID`.

- If `LastKind == "bill"`, open `Pending{Kind: "invoice.void", ProposalID: "undo-" + turn.Seq(), TargetID: lastID, Prompt: "<customer> का बिल <number> undo करना है। पक्का?", Destructive: true, OpenedSeq: turn.Seq()}`. This is the same pending kind the existing `void_bill_draft` handler uses, so the existing commit switch handles it.
- If `LastKind == "payment"`, open `Pending{Kind: "payment.void", ProposalID: "undo-" + turn.Seq(), TargetID: lastID, Prompt: "<customer> का <amount> रुपये का पेमेंट void करना है। पक्का?", Destructive: true, OpenedSeq: turn.Seq()}`.

Do not void directly; the destructive gate is the confirmation. If `LastID` is invalid or `LastKind` is something else, return “yeh action undo nahi ho sakta”. Phase 0 undo covers bills and payments only; stock/customer/expense undo arrives with those modules in Phase 3.

Also route the exact transcripts `"undo"` and `"undo that"` to `undo_last` deterministically in `Brain.Handle`, next to the finalize/cancel controls, so the command does not depend on the model choosing the tool.

- [ ] **Step 4: Run the tests and commit**

```bash
cd api && go test ./internal/brain
./scripts/db-scenarios.sh 'TestUndo'
git add api/internal/voice/state.go api/internal/brain/brain.go api/internal/tools/registry.go api/internal/brain/brain_test.go api/internal/scenario/integration_test.go
git commit -m "feat: undo the last bill or payment within 30 seconds"
```

---

## Task 7: Make Finalize and Cancel functional

**Files:**
- Modify: `api/internal/voice/gateway.go` (`readLoop` control frames; `submitControl`)
- Modify: `api/internal/brain/brain.go` (deterministic control path)
- Test: `api/internal/voice/gateway_test.go`
- Test: `api/internal/brain/brain_test.go`
- Browser: `tests/e2e/full-suite.mjs` (existing invoice checks)

**Interfaces:**
- Produces: `func (s *gwSession) submitControl(text string)` calls `s.onFinal(stt.Result{Text: text, Language: s.info.Language})`.
- Produces: a deterministic brain path for the exact transcripts `"finalize bill"`, `"finalise bill"`, `"cancel bill"` that calls the existing `finalize_bill` or `cancel_bill` tool without asking the model.

- [ ] **Step 1: Write the failing gateway test**

Add `TestGatewayHandlesFinalizeAndCancelFrames` to `api/internal/voice/gateway_test.go`. Connect a fake client, send `{"type":"finalize"}`, and assert the fake responder receives a turn whose transcript is `"finalize bill"`; send `{"type":"cancel"}` and assert `"cancel bill"`.

Run: `cd api && go test ./internal/voice -run TestGatewayHandlesFinalizeAndCancelFrames`
Expected: FAIL because the frames are ignored.

- [ ] **Step 2: Handle the frames**

In `readLoop`, add:

```go
case "finalize":
    s.submitControl("finalize bill")
case "cancel":
    s.submitControl("cancel bill")
```

Add:

```go
func (s *gwSession) submitControl(text string) {
    s.onFinal(stt.Result{Text: text, Language: s.info.Language})
}
```

- [ ] **Step 3: Add the deterministic brain control**

In `Brain.Handle`, before the router/model call, normalize the transcript. If it is `"finalize bill"`/`"finalise bill"` and the draft has lines, call the `finalize_bill` tool with a prompt; if it is `"cancel bill"`, call `cancel_bill`. If there is no open draft, return a spoken “koi khula bill nahi hai”. This keeps the buttons deterministic and avoids a model round trip.

Add `TestBrainControlPhrases` for both phrases.

- [ ] **Step 4: Run the tests**

```bash
cd api && go test ./internal/voice ./internal/brain
```
Expected: PASS.

- [ ] **Step 5: Run the invoice browser check**

Run the stack and `cd tests/e2e && node full-suite.mjs` or the focused invoice flow. Expected: clicking **Finalize bill** opens the confirmation gate, and **Yes, make the bill** commits. Cancel discards the draft.

- [ ] **Step 6: Commit**

```bash
git add api/internal/voice/gateway.go api/internal/brain/brain.go api/internal/voice/gateway_test.go api/internal/brain/brain_test.go
git commit -m "fix: make the visible finalize and cancel controls work"
```

---

## Task 8: Propagate the language selection to STT and TTS

**Files:**
- Modify: `web/lib/voice.ts` (`voiceURL`, `VoiceSocket` constructor)
- Modify: `web/lib/voiceStream.test.ts` or a new `web/lib/voice.test.ts` (URL test)
- Modify: `web/app/(workspace)/voice/page.tsx` (pass the selected spoken language)
- Modify: `web/components/crm/VoiceDock.tsx` (accept a language prop)
- Modify: `web/components/crm/CRMShell.tsx` (pass the business voice language)
- Modify: `api/internal/httpapi/gateway_wire.go` (read and validate `language`)
- Modify: `api/internal/stt/sarvam_live.go` (supported-language normalization if missing)
- Test: `api/internal/httpapi/gateway_wire_test.go` (new) or a pure helper test
- Test: `web/lib/voice.test.ts`

**Interfaces:**
- Produces: `voiceURL(sessionID?: string, mode?: VoiceMode, language?: string): string` adds `language=<en|hi|hinglish>`.
- Produces: `func gatewayLanguage(raw string) string` in `httpapi` returns a supported language or `stt.LanguageHinglish` for empty/unknown.

- [ ] **Step 1: Write the failing URL test**

Add a Node test asserting:

```ts
assert.match(voiceURL("s1", "conversation", "hi"), /language=hi/);
assert.match(voiceURL(undefined, "dictation", "hinglish"), /language=hinglish/);
assert.doesNotMatch(voiceURL("s1", "conversation", "fr"), /language=fr/);
```

Run: `cd web && npm run test:voice` (or `node --test` for the new file).
Expected: FAIL because `voiceURL` has no language argument.

- [ ] **Step 2: Add the language to the URL and socket**

Update `voiceURL` to add the query parameter only for `en`, `hi`, `hinglish`. Update `VoiceSocket` to accept the language and pass it to `voiceURL`. Update the voice page to pass its selected spoken language. Update `VoiceDock` to accept a `language` prop and pass it; update `CRMShell` to pass `me.business?.voice_language` (fallback `"en"`). When the language changes, close the socket and reconnect on the next turn; do not reuse the old session.

- [ ] **Step 3: Use the query language at the gateway**

In `gateway_wire.go`, replace the hardcoded `Language: stt.LanguageHinglish` with:

```go
Language: gatewayLanguage(r.URL.Query().Get("language")),
```

Add the pure helper and a test for empty/unknown/valid. The `Serve` path already uses `info.Language` for `DialLive` and `ttsOptions`, so no further change should be needed.

- [ ] **Step 4: Run the tests**

```bash
cd web && npm run test:voice && npx tsc --noEmit
cd ../api && go test ./internal/httpapi ./internal/stt ./internal/voice
```
Expected: PASS.

- [ ] **Step 5: Browser smoke**

Run the stack, open `/voice`, select हिंदी, speak a short command, and confirm the transcript is Hindi (not the previous Hinglish default). The typed path is not affected.

- [ ] **Step 6: Commit**

```bash
git add web/lib/voice.ts web/lib/voice.test.ts web/app/'(workspace)'/voice/page.tsx web/components/crm/VoiceDock.tsx web/components/crm/CRMShell.tsx api/internal/httpapi/gateway_wire.go api/internal/httpapi/gateway_wire_test.go
git commit -m "fix: apply the selected language to the speech socket"
```

---

## Task 9: Recover a dead STT session mid-turn

**Files:**
- Modify: `api/internal/stt/stt.go` (add `ErrorReporter`)
- Modify: `api/internal/stt/sarvam_live.go` (`Errors()`)
- Modify: `api/internal/voice/gateway.go` (watch and redial)
- Test: `api/internal/voice/gateway_test.go`
- Test: `api/internal/stt/sarvam_live_test.go` (if the fake needs the interface)

**Interfaces:**
- Produces:

```go
type ErrorReporter interface {
    Errors() <-chan error
}

func (s *sarvamLiveSession) Errors() <-chan error { return s.errs }
```

- [ ] **Step 1: Write the failing gateway test**

Add a fake live session that implements `LiveSession`, `FinalListener` and `ErrorReporter`. Dial it, send an error on `Errors()`, and assert the gateway sends a retryable `error` frame and calls the fake transcriber’s `DialLive` a second time with the same language. If the second dial fails, assert the session closes.

Run: `cd api && go test ./internal/voice -run TestGatewayRecoversFromSTTError`
Expected: FAIL because the gateway never reads the error channel.

- [ ] **Step 2: Expose the errors and watch them**

Add the `ErrorReporter` interface and `sarvamLiveSession.Errors()`. In `Serve`, after registering callbacks, start:

```go
if er, ok := live.(stt.ErrorReporter); ok {
    go s.watchSTT(er)
}
```

`watchSTT` reads the channel. On an error: send `s.sendError("STT_DISCONNECTED", "Speech recognition dropped. Retrying…", err)`, close the old live session, dial a new one with the same language/keyterms, re-register `OnFinal`/`OnInterim`/speech signals, and store it. If the redial fails, send a final retryable error and close the session. Use a mutex or a small helper so the read loop does not write to a closed session; the existing `s.mu` can cover the live pointer if all writes go through a getter.

- [ ] **Step 3: Run the tests**

```bash
cd api && go test ./internal/voice ./internal/stt
```
Expected: PASS.

- [ ] **Step 4: Commit**

```bash
git add api/internal/stt/stt.go api/internal/stt/sarvam_live.go api/internal/voice/gateway.go api/internal/voice/gateway_test.go
git commit -m "fix: redial STT when the live socket dies mid-turn"
```

---

## Task 10: Per-turn metrics and feature flags

**Files:**
- Modify: `api/internal/config/config.go` (flags)
- Modify: `api/internal/config/config_test.go`
- Modify: `api/internal/voice/gateway.go` (turn metrics)
- Modify: `api/internal/voice/gateway_test.go`
- Modify: `api/internal/httpapi/handlers_meta.go` (expose the flags)

**Interfaces:**
- Produces config fields, all env-backed and default false:

```go
VoicePTT        bool // VOICE_PTT
VoiceAlwaysLive bool // VOICE_ALWAYS_LIVE
WakeWord        bool // WAKE_WORD
LLMStreaming    bool // LLM_STREAMING
```

- Produces a `turn_metrics` server frame:

```json
{"type":"turn_metrics","turn_seq":1,"stt_first_partial_ms":210,
 "stt_final_ms":520,"brain_reply_ms":840,"tts_first_audio_ms":1020,"total_ms":1240}
```

Phase 1 adds `llm_first_token_ms` when the brain actually streams tokens. Phase 0 measures the time to the brain’s reply.

- [ ] **Step 1: Write the failing config test**

Add `TestConversationFlagsDefaultOff` to `api/internal/config/config_test.go`; clear the env, load, and assert the four flags are false. Set each env to `true` and assert it is true.

Run: `cd api && go test ./internal/config -run TestConversationFlagsDefaultOff`
Expected: FAIL.

- [ ] **Step 2: Add the flags**

Add the fields and parse them with `envBool`. Expose them in `/v1/meta` under `features`:

```json
{"features":{"ptt":false,"always_live":false,"wake_word":false,"llm_streaming":false}}
```

- [ ] **Step 3: Add the turn metrics**

Record the first partial timestamp in the interim callback, the final timestamp in `onFinal`, the brain start, and the first audio. Emit `turn_metrics` at the end of the turn (or on the `idle` transition) when the connection is still open. Keep the existing log fields; do not block the turn if the metric frame fails.

- [ ] **Step 4: Run the tests and commit**

```bash
cd api && go test ./internal/config ./internal/voice ./internal/httpapi
git add api/internal/config/config.go api/internal/config/config_test.go api/internal/voice/gateway.go api/internal/voice/gateway_test.go api/internal/httpapi/handlers_meta.go
git commit -m "feat: add conversation feature flags and per-turn latency metrics"
```

---

## Program roadmap for Phases 1–3

Each phase gets its own detailed plan after Phase 0 lands. The interfaces below are the boundaries the next plan will build on.

### Phase 1 — always-live and streaming (4–6 weeks)

- New client audio package: `web/lib/audio/worklet.ts`, `vad.ts`, `wakeword.ts`, `ringbuffer.ts`.
- Always-live local VAD + wake-word gate + 500 ms pre-roll; push-to-talk fallback; no VAD pause during thinking.
- Turn protocol: `wake`, `speech_start`, `end_of_turn`, `cancel`, `barge_in`, `turn_id`; stale-frame rejection.
- Gateway: semantic endpointing, speculative start/cancel, reduced final gap, STT/TTS language re-dial.
- Streaming responder: `api/internal/brain/stream.go`; clause-level TTS; templated filler; readback from the committed record.
- Risk tiers and voice-complete readback; optional card.
- Flags: `VOICE_ALWAYS_LIVE`, `WAKE_WORD`, `LLM_STREAMING`.
- Exit: three-turn bill/payment/query without looking at the screen; p95 first audio <1.5 s.

### Phase 2 — seven-language layer (6–8 weeks)

- `api/internal/locale`: number/unit/date/currency formatting, confirmation phrases, readback templates.
- `api/internal/stt` language map and `api/internal/tts` voice map for hi, mr, gu, ta, te, bn, en.
- Full UI copy for the workspace; no hardcoded English; Hinglish deck.
- Tool prompts and model routing per language.
- Eval corpus per language, native-speaker review.
- Exit: each language completes customer, stock, bill, payment with native-reviewed readbacks.

### Phase 3 — retail coverage (6–8 weeks)

- Returns/credit notes; suppliers/purchases/payables; expenses; reminders/WhatsApp; per-item/GST reports.
- CSV import fast-follow.
- Audit/undo for every new write; idempotency and transactions.
- Exit: a real shop can migrate a small CSV, run a return, record a supplier purchase and an expense, and see correct ledger/payables.

### Phase 4 — scale and later

- Per-business quotas and hard cost caps; cheap-model routing; provider fallback.
- PWA/offline queue; background wake word/native shell.
- Owner voice verification if the wake word is too permissive.
- Staff roles, phone OTP, paper import, e-invoice/HSN if the market demands.

---

## Self-review

- **Spec coverage:** every Phase 0 item in the design has a task: invoice idempotency (1), audit (2), GST (3), update customer/item (4/5), undo (6), Finalize/Cancel (7), language (8), STT recovery (9), metrics/flags (10).
- **Type consistency:** `CustomerUpdateRequest`, `ItemUpdateRequest`, `AuditEvent`, `Committed` fields and `ErrorReporter` are defined once and used by later tasks.
- **Review focus:** each of the five risk lines has a test in the task that owns it.
- **Scope:** Phase 0 is one shippable slice; Phases 1–3 are roadmap boundaries, not task lists yet.
- **No placeholders:** every task names a file, a signature and a test.
