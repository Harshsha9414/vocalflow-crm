//go:build integration || live_smoke

// Package voiceeval is the offline, deterministic end-to-end evaluation of the
// conversational voice stack. It drives the real Gateway, Brain, tool registry,
// verifier, committer and three-tier memory against a real MongoDB, replacing
// only STT, TTS and the embedder with deterministic stubs.
package voiceeval

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"vocalflow/api/internal/brain"
	"vocalflow/api/internal/commit"
	"vocalflow/api/internal/memory"
	"vocalflow/api/internal/models"
	"vocalflow/api/internal/repo"
	"vocalflow/api/internal/tools"
	"vocalflow/api/internal/voice"
)

// fixedGate is the deterministic Decisions replacement: every confirmation is
// accepted. The gate's own precision is covered by the decision tests; here the
// question is whether the state machine routes to it correctly.
type fixedGate struct{}

func (fixedGate) Confirm(context.Context, string, string, string) (brain.Outcome, float64, error) {
	return brain.Accept, 0.99, nil
}
func (fixedGate) Destructive(context.Context, string, string) (brain.Outcome, float64, error) {
	return brain.Accept, 0.99, nil
}

type chatRecord struct {
	System   string
	Messages []brain.Message
	Tools    []tools.Spec
}

// scriptedChat is the deterministic language model. The test queues exactly the
// tool calls and spoken lines a real model would produce, then asserts the
// pipeline did the rest. Every request is recorded so prompt size and the
// cacheable prefix can be measured without guessing.
type scriptedChat struct {
	mu      sync.Mutex
	queue   []brain.ChatResponse
	records []chatRecord
}

func (c *scriptedChat) plan(responses ...brain.ChatResponse) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.queue = append([]brain.ChatResponse(nil), responses...)
}

func (c *scriptedChat) pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.queue)
}

func (c *scriptedChat) mark() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.records)
}

func (c *scriptedChat) since(mark int) []chatRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	if mark > len(c.records) {
		mark = len(c.records)
	}
	return append([]chatRecord(nil), c.records[mark:]...)
}

func (c *scriptedChat) Complete(_ context.Context, req brain.ChatRequest) (brain.ChatResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.records = append(c.records, chatRecord{
		System:   req.System,
		Messages: append([]brain.Message(nil), req.Messages...),
		Tools:    append([]tools.Spec(nil), req.Tools...),
	})
	if len(c.queue) == 0 {
		return brain.ChatResponse{Content: "ठीक है।"}, nil
	}
	resp := c.queue[0]
	c.queue = c.queue[1:]
	return resp, nil
}

func tool(id, name, args string) brain.ChatResponse {
	return brain.ChatResponse{ToolCalls: []brain.ToolCall{{ID: id, Name: name, Arguments: args}}}
}

func say(text string) brain.ChatResponse { return brain.ChatResponse{Content: text} }

// hashEmbedder is a deterministic bag-of-words vector. Stopwords are dropped so
// a retrieval query shares its meaningful tokens with the fact it should recall.
type hashEmbedder struct{}

var stopwords = map[string]bool{
	"ka": true, "ko": true, "ki": true, "ke": true, "se": true,
	"me": true, "mein": true, "hai": true, "kitna": true, "kya": true,
	"aur": true, "kar": true, "do": true, "bhi": true, "to": true,
	"ho": true, "ek": true, "par": true, "batao": true,
}

func (hashEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	const dims = 64
	vec := make([]float32, dims)
	for _, tok := range tokenize(text) {
		if stopwords[tok] {
			continue
		}
		h := fnv.New32a()
		_, _ = h.Write([]byte(tok))
		vec[h.Sum32()%dims]++
	}
	var norm float64
	for _, v := range vec {
		norm += float64(v * v)
	}
	if norm == 0 {
		return vec, nil
	}
	norm = math.Sqrt(norm)
	for i := range vec {
		vec[i] /= float32(norm)
	}
	return vec, nil
}

func tokenize(text string) []string {
	lower := strings.ToLower(text)
	fields := strings.FieldsFunc(lower, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r))
	})
	return fields
}

type fixture struct {
	db     *mongo.Database
	client *mongo.Client

	mgr      *voice.Manager
	brain    *brain.Brain
	rp       *repo.Repo
	chat     *scriptedChat
	gate     *fixedGate
	mem      *memory.Engine
	memStore *memory.MongoStore
	book     *scriptBook
	bizID    primitive.ObjectID
	userID   primitive.ObjectID
	custID   primitive.ObjectID
	itemID   primitive.ObjectID
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	uri := os.Getenv("MONGO_URI")
	if uri == "" {
		uri = "mongodb://mongo:27017/?replicaSet=rs0"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatalf("mongo connect: %v", err)
	}
	if err := client.Ping(ctx, nil); err != nil {
		t.Fatalf("mongo ping: %v", err)
	}

	dbName := "vf_voiceeval_" + primitive.NewObjectID().Hex()
	db := client.Database(dbName)
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = db.Drop(c)
		_ = client.Disconnect(c)
	})

	bizID, userID := primitive.NewObjectID(), primitive.NewObjectID()
	custID, itemID := primitive.NewObjectID(), primitive.NewObjectID()

	mustInsert(t, db, "businesses", bson.M{
		"_id": bizID, "name": "Eval Shop", "invoice_prefix": "VF",
		"gst_enabled": false, "gst_inclusive": false, "state_code": "27",
	})
	mustInsert(t, db, "customers", bson.M{
		"_id": custID, "business_id": bizID, "name": "Shyam", "name_normalized": "shyam",
		"balance_paise": int64(0), "is_walkin": false,
	})
	mustInsert(t, db, "items", bson.M{
		"_id": itemID, "business_id": bizID, "name": "biscuits", "name_normalized": "biscuits",
		"unit": "packet", "unit_kind": "count", "qty_on_hand": 1000.0,
		"sell_price_paise": int64(2000), "gst_rate_bp": 0,
	})

	mgr := voice.NewManager(voice.NewMemStore())
	rp := repo.New(db)
	chat := &scriptedChat{}
	gate := &fixedGate{}
	memStore := memory.NewMongoStore(db)
	if err := memStore.EnsureIndexes(ctx); err != nil {
		t.Fatalf("memory indexes: %v", err)
	}
	mem := memory.NewEngine(memStore, hashEmbedder{})

	f := &fixture{
		db: db, client: client, mgr: mgr, rp: rp, chat: chat, gate: gate,
		mem: mem, memStore: memStore, book: &scriptBook{},
		bizID: bizID, userID: userID, custID: custID, itemID: itemID,
	}

	f.brain = &brain.Brain{
		Registry: &tools.Registry{
			CRM:     tools.NewRepoCRM(rp),
			Manager: mgr,
			Memory:  mem,
		},
		Chat:      chat,
		Gate:      gate,
		Committer: commit.New(rp, commit.Config{}),
		Manager:   mgr,
		Memory:    mem,
		Summaries: memStore,
	}

	f.seedMemory(t)
	return f
}

// seedMemory installs the 10 facts and 4 prior session summaries the plateau
// test must keep bounded.
func (f *fixture) seedMemory(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	facts := []string{
		"Shyam udhaar pandrah din",
		"Shyam udhaar bees din",
		"Shyam stock biscuits",
		"udhaar stock note",
		"Shyam udhaar",
		"stock biscuits kam",
		"Ramesh udhaar saat din",
		"Sita udhaar mahina",
		"dukaan Monday band",
		"GST bill tees rupaye",
	}
	for i, fact := range facts {
		if _, err := f.mem.Save(ctx, memory.Memory{
			ID:         fmt.Sprintf("seed-%02d", i),
			BusinessID: f.bizID.Hex(),
			Fact:       fact,
		}); err != nil {
			t.Fatalf("seed fact %d: %v", i, err)
		}
	}
	summaries := []string{
		"Session 1: Shyam ko 750 rupees ka bill bana.",
		"Session 2: Shyam se 200 rupees jama hue.",
		"Session 3: biscuits ka stock kam tha.",
		"Session 4: dukaan Monday ko band rahi.",
	}
	for i, text := range summaries {
		if err := f.memStore.SaveSummary(ctx, f.bizID.Hex(), text, time.Now().Add(-time.Duration(i)*time.Hour)); err != nil {
			t.Fatalf("seed summary %d: %v", i, err)
		}
	}
}

func mustInsert(t *testing.T, db *mongo.Database, coll string, doc bson.M) {
	t.Helper()
	if _, err := db.Collection(coll).InsertOne(context.Background(), doc); err != nil {
		t.Fatalf("insert %s: %v", coll, err)
	}
}

func (f *fixture) invoices(t *testing.T) []models.Invoice {
	t.Helper()
	invoices, err := f.rp.ListInvoices(context.Background(), f.bizID, 50)
	if err != nil {
		t.Fatalf("list invoices: %v", err)
	}
	return invoices
}

func (f *fixture) invoiceByTotal(t *testing.T, total int64) *models.Invoice {
	t.Helper()
	invoices := f.invoices(t)
	for i := range invoices {
		if invoices[i].TotalPaise == total {
			inv := invoices[i]
			return &inv
		}
	}
	t.Fatalf("no invoice with total %d", total)
	return nil
}

func (f *fixture) balance(t *testing.T) int64 {
	t.Helper()
	c, err := f.rp.CustomerByID(context.Background(), f.bizID, f.custID)
	if err != nil {
		t.Fatalf("customer: %v", err)
	}
	return c.BalancePaise
}

func staticPrefix(system string) string {
	if i := strings.Index(system, "\n\nOpen draft: "); i >= 0 {
		return system[:i]
	}
	return system
}

func prefixHash(system string, specs []tools.Spec) string {
	toolsJSON, _ := json.Marshal(specs)
	buf := append([]byte(staticPrefix(system)), 0)
	buf = append(buf, toolsJSON...)
	sum := sha256.Sum256(buf)
	return hex.EncodeToString(sum[:])
}

func promptSize(r chatRecord) int {
	msg, _ := json.Marshal(r.Messages)
	return len(r.System) + len(msg)
}

// TestVoiceEval is the single entry point the Makefile runs. The subtests share
// one database because the workflow deliberately builds on the facts and bills
// earlier phases created.
func TestVoiceEval(t *testing.T) {
	f := newFixture(t)

	t.Run("PromptPlateauAndPrefixHash", f.testPromptPlateau)
	t.Run("ShopkeeperWorkflowAndBargeIn", f.testWorkflowAndBargeIn)
	t.Run("ReadToolLatency", f.testReadLatency)
}

// testPromptPlateau runs a 16-turn session with memory seeded above both caps.
// The cacheable prefix must never change, and the full prompt must stop growing
// by turn 8.
func (f *fixture) testPromptPlateau(t *testing.T) {
	const turns = 16
	sentence := f.book.add("Shyam udhaar stock")
	h := f.openHarness(t, "ses-plateau")
	defer h.close()

	var sizes []int
	var hashes []string
	var tokens []int

	for i := 0; i < turns; i++ {
		mark := f.chat.mark()
		st := h.turn(sentence)
		if st.Draft.Kind != "" || len(st.Draft.Lines) != 0 {
			t.Fatalf("turn %d leaked a draft: %+v", i+1, st.Draft)
		}
		calls := f.chat.since(mark)
		if len(calls) == 0 {
			t.Fatalf("turn %d made no model call", i+1)
		}
		if i == 0 {
			// Prove the tiers are actually populated, not merely bounded:
			// the retrieved fact and a prior-session summary must be present.
			if !strings.Contains(calls[0].System, "Shyam udhaar") {
				t.Fatal("seeded facts did not reach the prompt")
			}
			if !strings.Contains(calls[0].System, "Session 1:") {
				t.Fatal("seeded session summaries did not reach the prompt")
			}
		}
		for _, call := range calls {
			hashes = append(hashes, prefixHash(call.System, call.Tools))
		}
		sizes = append(sizes, promptSize(calls[0]))
		tokens = append(tokens, promptSize(calls[0])/4)
	}

	for i := 1; i < len(hashes); i++ {
		if hashes[i] != hashes[0] {
			t.Fatalf("cacheable prefix changed on call %d: %s != %s", i+1, hashes[i], hashes[0])
		}
	}

	for i := 7; i < turns; i++ {
		if i > 7 && sizes[i] > sizes[i-1] {
			t.Fatalf("prompt grew after turn 8: turn %d = %d bytes, turn %d = %d bytes", i, sizes[i-1], i+1, sizes[i])
		}
		if i > 7 && tokens[i] > tokens[i-1] {
			t.Fatalf("prompt tokens grew after turn 8: turn %d = %d, turn %d = %d", i, tokens[i-1], i+1, tokens[i])
		}
	}
	if sizes[7] != sizes[turns-1] {
		t.Fatalf("prompt did not plateau: turn 8 = %d bytes, turn 16 = %d bytes", sizes[7], sizes[turns-1])
	}
	t.Logf("prompt plateau: turn 8 = turn 16 = %d bytes (~%d tokens), prefix %s", sizes[7], tokens[7], hashes[0][:12])
}

func (f *fixture) testWorkflowAndBargeIn(t *testing.T) {
	h := f.openHarness(t, "ses-flow")
	defer h.close()

	// --- Multi-turn Hinglish bill -------------------------------------------
	f.chat.plan(
		tool("c1", "start_bill", `{"customer":"Shyam"}`),
		say("Shyam का बिल खोल दिया।"),
	)
	st := h.turn(f.book.add("Shyam ka bill banao"))
	if st.Draft.Kind != "bill" || st.Draft.CustomerName != "Shyam" {
		t.Fatalf("start_bill draft = %+v", st.Draft)
	}

	f.chat.plan(
		tool("c2", "add_bill_item", `{"item":"biscuits","qty":20,"unit":"packet","rate_paise":3000,"mode":"rate"}`),
		say("बीस packet biscuits जोड़ दिए।"),
	)
	st = h.turn(f.book.add("20 packet biscuits 30 rupaye packet"))
	if len(st.Draft.Lines) != 1 || st.Draft.Lines[0].Qty != "20" || st.Draft.Lines[0].RatePaise != 3000 {
		t.Fatalf("add line draft = %+v", st.Draft.Lines)
	}

	// --- Mid-draft modification --------------------------------------------
	f.chat.plan(
		tool("c3", "update_bill_line", `{"item":"biscuits","qty":25}`),
		say("पच्चीस packet कर दिए।"),
	)
	st = h.turn(f.book.add("25 packet kar do"))
	if st.Draft.Lines[0].Qty != "25" {
		t.Fatalf("modified qty = %q, want 25", st.Draft.Lines[0].Qty)
	}

	f.chat.plan(
		tool("c4", "finalize_bill", `{"prompt":"Shyam का 25 packet biscuits का बिल, 750 रुपये। ठीक है?"}`),
		say("बिल तैयार है। हाँ बोलिए।"),
	)
	st = h.turn(f.book.add("bas pakka karo"))
	if st.Pending == nil || st.Pending.Kind != "bill.commit" {
		t.Fatalf("finalize pending = %+v", st.Pending)
	}

	// Voice-only confirmation: the gate, not a card click.
	st = h.turn(f.book.add("haan"))
	if st.Draft.Kind != "" || st.Pending != nil {
		t.Fatalf("commit left state behind: draft=%+v pending=%+v", st.Draft, st.Pending)
	}
	invs := f.invoices(t)
	if len(invs) != 1 {
		t.Fatalf("invoices after commit = %d, want 1", len(invs))
	}
	first := invs[0]
	if first.TotalPaise != 75000 || len(first.Lines) != 1 || first.Lines[0].Qty != 25 || first.Lines[0].RatePaise != 3000 {
		t.Fatalf("committed invoice = %+v", first)
	}

	// --- Composite bill + FIFO payment -------------------------------------
	f.chat.plan(
		tool("c5", "bill_with_payment_draft", `{"customer":"Shyam","items":[{"item":"biscuits","qty":10,"unit":"packet","rate_paise":3000,"mode":"rate"}],"amount_paise":20000,"mode":"cash"}`),
		say("बिल और दो सौ रुपये जमा, ठीक है?"),
	)
	st = h.turn(f.book.add("Shyam ka bill 10 packet biscuits 30 rupaye packet, 200 rupaye jama"))
	if st.Pending == nil || st.Pending.Kind != "bill.pay.commit" {
		t.Fatalf("composite pending = %+v", st.Pending)
	}
	h.turn(f.book.add("haan"))

	invs = f.invoices(t)
	if len(invs) != 2 {
		t.Fatalf("invoices after composite = %d, want 2", len(invs))
	}
	oldest := f.invoiceByTotal(t, 75000)
	newest := f.invoiceByTotal(t, 30000)
	if oldest.PaidPaise != 20000 {
		t.Fatalf("FIFO payment: oldest paid = %d, want 20000", oldest.PaidPaise)
	}
	if newest.PaidPaise != 0 {
		t.Fatalf("FIFO payment reached the newest bill first: paid = %d", newest.PaidPaise)
	}
	if got := f.balance(t); got != 85000 {
		t.Fatalf("balance after bill+payment = %d, want 85000", got)
	}

	// --- save_memory + cross-session recall --------------------------------
	f.chat.plan(
		tool("c6", "save_memory", `{"fact":"Shyam udhaar mahine ke end me","category":"credit","entity_ref":"Shyam"}`),
		say("याद रख लूँ: Shyam udhaar mahine ke end me?"),
	)
	st = h.turn(f.book.add("yaad rakho Shyam udhaar mahine ke end me"))
	if st.Pending == nil || st.Pending.Kind != "memory.save" {
		t.Fatalf("memory pending = %+v", st.Pending)
	}
	h.turn(f.book.add("haan"))

	saved := count(t, f.db, "memories", bson.M{
		"business_id": f.bizID.Hex(),
		"fact":        "Shyam udhaar mahine ke end me",
	})
	if saved != 1 {
		t.Fatalf("saved memories = %d, want 1", saved)
	}

	// A new socket is a new session. The fact must reach the model's prompt.
	h.close()
	h2 := f.openHarness(t, "ses-recall")
	defer h2.close()

	mark := f.chat.mark()
	f.chat.plan(say("Shyam का udhaar याद है।"))
	h2.turn(f.book.add("Shyam udhaar"))
	recalled := false
	for _, call := range f.chat.since(mark) {
		if strings.Contains(call.System, "mahine ke end me") {
			recalled = true
			break
		}
	}
	if !recalled {
		t.Fatal("cross-session recall: saved fact did not reach the prompt")
	}

	// --- Destructive void with its own confirmation ------------------------
	inv := f.invoiceByTotal(t, 30000)
	if inv.PaidPaise != 0 {
		t.Fatalf("setup: void target already paid: %+v", inv)
	}
	f.chat.plan(
		tool("c7", "void_bill_draft", fmt.Sprintf(`{"customer":"Shyam","number":%q}`, inv.Number)),
		say("बिल void करना है। पक्का?"),
	)
	st = h2.turn(f.book.add("bill " + inv.Number + " void karo"))
	if st.Pending == nil || st.Pending.Kind != "invoice.void" || !st.Pending.Destructive {
		t.Fatalf("void pending = %+v", st.Pending)
	}
	h2.turn(f.book.add("haan"))

	voided, err := f.rp.InvoiceByID(context.Background(), f.bizID, inv.ID)
	if err != nil {
		t.Fatalf("reload voided invoice: %v", err)
	}
	if voided.Status != "void" {
		t.Fatalf("invoice status = %q, want void", voided.Status)
	}

	// --- Barge-in mid-reply, zero stale audio, clean Base rollback ----------
	f.chat.plan(
		tool("c8", "start_bill", `{"customer":"Shyam"}`),
		say("बिल खोल दिया।"),
	)
	h2.turn(f.book.add("Shyam ka bill banao"))

	f.chat.plan(
		tool("c9", "add_bill_item", `{"item":"biscuits","qty":2,"unit":"packet","rate_paise":3000,"mode":"rate"}`),
		say("दो packet जोड़ दिए।"),
	)
	base := h2.turn(f.book.add("2 packet biscuits 30 rupaye packet"))
	baseDraft := base.Draft
	if len(baseDraft.Lines) != 1 {
		t.Fatalf("barge-in base lines = %d, want 1", len(baseDraft.Lines))
	}

	h2.tts.setDelay(400 * time.Millisecond)
	f.chat.plan(
		tool("c10", "add_bill_item", `{"item":"biscuits","qty":3,"unit":"packet","rate_paise":3000,"mode":"rate"}`),
		say("तीन packet और जोड़ रहा हूँ। एक पल रुकिए। हिसाब देख रहा हूँ।"),
	)
	bargeIdx := f.book.add("3 packet aur add karo")
	h2.sendTurn(bargeIdx)
	h2.readUntil("final", 5*time.Second)
	speaking := h2.readUntil("speaking", 5*time.Second)
	seq, _ := speaking["turn_seq"].(float64)

	h2.sendJSON(map[string]any{"type": "barge_in"})
	flush := h2.readUntil("flush_audio", 2*time.Second)
	if got, _ := flush["turn_seq"].(float64); got != seq {
		t.Fatalf("flush turn_seq = %v, want %v", flush["turn_seq"], seq)
	}
	interrupted := h2.readUntil("interrupted", 2*time.Second)
	if got, _ := interrupted["turn_seq"].(float64); got != seq {
		t.Fatalf("interrupted turn_seq = %v, want %v", interrupted["turn_seq"], seq)
	}

	// Nothing from the interrupted turn may still be played after the flush.
	deadline := time.Now().Add(400 * time.Millisecond)
	for time.Now().Before(deadline) {
		msg := h2.read(deadline)
		if msg == nil {
			break
		}
		if msg["type"] == "audio" {
			if got, _ := msg["turn_seq"].(float64); got <= seq {
				t.Fatalf("stale audio after barge-in: turn_seq=%v, interrupted=%v", msg["turn_seq"], seq)
			}
		}
	}

	rolled := h2.settled()
	if !reflect.DeepEqual(baseDraft, rolled.Draft) {
		t.Fatalf("Base rollback failed:\n got: %+v\nwant: %+v", rolled.Draft, baseDraft)
	}
	h2.tts.setDelay(40 * time.Millisecond)
}

func (f *fixture) testReadLatency(t *testing.T) {
	ctx := context.Background()
	turn, st, err := f.mgr.Begin(ctx, "ses-latency")
	if err != nil {
		t.Fatalf("begin latency turn: %v", err)
	}
	turn.SetIdentity(f.bizID.Hex(), f.userID.Hex())

	args := json.RawMessage(`{"item":"biscuits"}`)
	if _, err := f.brain.Registry.Call(ctx, turn, st, "get_item_details", args, "biscuits"); err != nil {
		t.Fatalf("warm-up read: %v", err)
	}

	var worst time.Duration
	for i := 0; i < 3; i++ {
		start := time.Now()
		out, err := f.brain.Registry.Call(ctx, turn, st, "get_item_details", args, "biscuits")
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("read tool: %v", err)
		}
		if !strings.Contains(out, "biscuits") {
			t.Fatalf("read tool output = %s", out)
		}
		if elapsed > worst {
			worst = elapsed
		}
		if elapsed >= 200*time.Millisecond {
			t.Fatalf("read tool took %s, budget is 200ms", elapsed)
		}
	}
	_ = f.mgr.Settle(turn)
	t.Logf("read tool worst case: %s", worst)
}

func count(t *testing.T, db *mongo.Database, coll string, filter bson.M) int64 {
	t.Helper()
	n, err := db.Collection(coll).CountDocuments(context.Background(), filter)
	if err != nil {
		t.Fatalf("count %s: %v", coll, err)
	}
	return n
}
