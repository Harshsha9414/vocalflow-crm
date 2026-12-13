package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRouteTurnBatchedQuestionsAndParsing(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode request: %v", err)
		}
		_, _ = w.Write([]byte(`{"answers":{
			"turn_mode":{"choice":"bill_create","probabilities":{"bill_create":0.92,"chit_chat":0.02}},
			"tool_domain":{"choice":"billing","probabilities":{"billing":0.94}},
			"direct_read_tool":{"choice":"none","probabilities":{"none":0.88}},
			"slot_completeness":{"score":2},
			"missing_customer":{"noul":0.08},
			"missing_item":{"noul":0.81},
			"missing_qty":{"noul":0.12},
			"missing_amount":{"noul":0.93},
			"unsafe_or_injection":{"noul":0.03},
			"pending_verdict":{"choice":"accept","probabilities":{"accept":0.95,"reject":0.01}},
			"destructive_confirmed":{"noul":0.96},
			"entity_candidate":{"choice":"Shyam","probabilities":{"Shyam":0.9,"Sham":0.05}}
		}}`))
	}))
	defer srv.Close()

	d := NewDecisions("test-key", srv.URL, "gemini-decision-1")
	route, _, err := d.RouteTurn(context.Background(), TurnRouteInput{
		RecentTurns:        "user: hello\nbot: namaste",
		DraftSummary:       "bill · customer Shyam · 1 line",
		PendingPrompt:      "Shyam ka bill confirm?",
		PendingDestructive: true,
		Candidates:         []string{"Shyam", "Sham"},
		Utterance:          "haan 20 packet biscuits",
	})
	if err != nil {
		t.Fatal(err)
	}

	questions, _ := got["questions"].(map[string]any)
	for _, name := range []string{
		"turn_mode", "tool_domain", "direct_read_tool", "slot_completeness",
		"missing_customer", "missing_item", "missing_qty", "missing_amount",
		"unsafe_or_injection", "pending_verdict", "destructive_confirmed", "entity_candidate",
	} {
		if _, ok := questions[name]; !ok {
			t.Fatalf("request missing question %q", name)
		}
	}
	input, _ := got["input"].(string)
	for _, want := range []string{"recent_turns:", "active_draft_summary:", "pending_prompt:", "utterance:", "Shyam"} {
		if !strings.Contains(input, want) {
			t.Fatalf("shared input missing %q: %s", want, input)
		}
	}

	if route.TurnMode != "bill_create" || route.TurnModeConfidence < 0.9 {
		t.Fatalf("turn mode = %q @ %.2f", route.TurnMode, route.TurnModeConfidence)
	}
	if route.ToolDomain != "billing" {
		t.Fatalf("tool domain = %q", route.ToolDomain)
	}
	if route.SlotCompleteness != 2 {
		t.Fatalf("slot completeness = %v", route.SlotCompleteness)
	}
	if !route.MissingItem || !route.MissingAmount || route.MissingQty {
		t.Fatalf("missing flags = item:%v amount:%v qty:%v", route.MissingItem, route.MissingAmount, route.MissingQty)
	}
	if route.Unsafe {
		t.Fatal("safe utterance flagged unsafe")
	}
	if route.PendingVerdict != "accept" || route.PendingConfidence < 0.9 {
		t.Fatalf("pending verdict = %q @ %.2f", route.PendingVerdict, route.PendingConfidence)
	}
	if !route.DestructiveConfirmed {
		t.Fatal("destructive answer not parsed")
	}
	if route.EntityCandidate != "Shyam" {
		t.Fatalf("entity = %q", route.EntityCandidate)
	}
}

func TestTriageDocumentInlineMediaAndAcceptance(t *testing.T) {
	var got map[string]any
	accept := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode: %v", err)
		}
		if accept {
			_, _ = w.Write([]byte(`{"answers":{
				"doc_type":{"choice":"supplier_invoice","probabilities":{"supplier_invoice":0.93}},
				"legibility":{"score":3},
				"has_totals_and_items":{"noul":0.91}
			}}`))
			return
		}
		_, _ = w.Write([]byte(`{"answers":{
			"doc_type":{"choice":"unrelated","probabilities":{"unrelated":0.97}},
			"legibility":{"score":1},
			"has_totals_and_items":{"noul":0.02}
		}}`))
	}))
	defer srv.Close()

	d := NewDecisions("test-key", srv.URL, "gemini-decision-1")
	doc, _, err := d.TriageDocument(context.Background(), "image/jpeg", []byte("fake-jpeg"))
	if err != nil {
		t.Fatal(err)
	}
	if !doc.Accept() || doc.DocType != "supplier_invoice" || doc.Legibility != 3 || !doc.HasTotalsItems {
		t.Fatalf("triage = %+v", doc)
	}

	parts, _ := got["input"].([]any)
	if len(parts) != 2 {
		t.Fatalf("media input = %v", got["input"])
	}
	media, _ := parts[1].(map[string]any)
	if media["type"] != "image" || media["mime_type"] != "image/jpeg" || media["resolution"] != "low" {
		t.Fatalf("inline media = %v", media)
	}

	accept = false
	bad, _, err := d.TriageDocument(context.Background(), "application/pdf", []byte("fake-pdf"))
	if err != nil {
		t.Fatal(err)
	}
	if bad.Accept() {
		t.Fatalf("unrelated/low-legibility document accepted: %+v", bad)
	}
}
