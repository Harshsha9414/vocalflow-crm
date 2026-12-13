package brain

import (
	"context"
	"fmt"
	"strings"
	"time"

	"vocalflow/api/internal/ai"
	"vocalflow/api/internal/telemetry"
	"vocalflow/api/internal/verifier"
	"vocalflow/api/internal/voice"
)

// routeTurn asks the batched Decisions control plane one time. Any transport
// failure or missing key degrades to the full tool loop; routing is never a
// correctness dependency.
func (b *Brain) routeTurn(ctx context.Context, turn *voice.Turn, transcript string, st voice.State) (ai.TurnRoute, bool, int64) {
	if b.Router == nil {
		telemetry.SetRoute(ctx, "fallback_full")
		return ai.TurnRoute{}, false, 0
	}
	in := ai.TurnRouteInput{
		RecentTurns:  workingWindow(st),
		DraftSummary: draftBrief(st),
		Utterance:    transcript,
	}
	if st.Pending != nil {
		in.PendingPrompt = st.Pending.Prompt
		in.PendingDestructive = st.Pending.Destructive
		in.Candidates = st.Pending.Candidates
	}
	start := time.Now()
	route, err := b.Router.RouteTurn(ctx, in)
	ms := time.Since(start).Milliseconds()
	telemetry.SetDecision(ctx, ms)
	if err != nil || strings.TrimSpace(route.TurnMode) == "" {
		telemetry.SetRoute(ctx, "fallback_full")
		return ai.TurnRoute{}, false, ms
	}
	return route, true, ms
}

func (b *Brain) confirmOutcome(ctx context.Context, prompt, draft, utterance string, route ai.TurnRoute) (Outcome, float64, error) {
	if route.PendingVerdict != "" {
		switch route.PendingVerdict {
		case "accept":
			if route.PendingConfidence >= ai.CommitThreshold {
				return Accept, route.PendingConfidence, nil
			}
		case "reject":
			if route.PendingConfidence >= ai.RejectThreshold {
				return Reject, route.PendingConfidence, nil
			}
		case "modify":
			if route.PendingConfidence >= ai.ModifyThreshold {
				return Modify, route.PendingConfidence, nil
			}
		case "unrelated":
			if route.PendingConfidence >= 0.85 {
				return Unrelated, route.PendingConfidence, nil
			}
		}
	}
	return b.Gate.Confirm(ctx, prompt, draft, utterance)
}

func (b *Brain) destructiveOutcome(ctx context.Context, prompt, utterance string, route ai.TurnRoute) (Outcome, float64, error) {
	if route.PendingDestructive {
		if route.DestructiveConfirmed && route.DestructiveConfidence >= ai.CommitThreshold {
			return Accept, route.DestructiveConfidence, nil
		}
		if !route.DestructiveConfirmed && route.DestructiveConfidence <= 1-ai.CommitThreshold {
			return Reject, 1 - route.DestructiveConfidence, nil
		}
	}
	return b.Gate.Destructive(ctx, prompt, utterance)
}

// zeroRead executes the four simple read queries in Go. No model, no tools.
func (b *Brain) zeroRead(ctx context.Context, turn *voice.Turn, route ai.TurnRoute, transcript string) (string, bool) {
	if route.TurnMode != "read_query" || route.DirectReadConfidence < 0.85 {
		return "", false
	}
	if b.Registry == nil || b.Registry.CRM == nil {
		return "", false
	}
	biz := turn.BusinessID()

	switch route.DirectReadTool {
	case "get_sales_summary":
		// The route names the read, not the period. Only answer "today" in Go;
		// a month/week/year question falls through to the period-aware tool loop.
		if !isTodaySalesQuery(transcript) {
			return "", false
		}
		now := time.Now().UTC()
		from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		res, err := b.Registry.CRM.SalesInRange(ctx, biz, from, now)
		if err != nil {
			return "", false
		}
		telemetry.SetOutcome(ctx, telemetry.Read)
		telemetry.SetRoute(ctx, "zero_llm_read")
		if res.Count == 0 || res.TotalPaise == 0 {
			return "Aaj abhi tak koi sale nahi hui.", true
		}
		// The split the owner actually wants, in plain digits: billed, cash
		// received against today's bills, and the udhaar left on them.
		total, paid, udhaar := res.TotalPaise/100, res.PaidPaise/100, res.UdhaarPaise/100
		switch {
		case udhaar <= 0:
			return fmt.Sprintf("Aaj %d bill se %d rupaye ki sale hui — poora cash mil gaya.", res.Count, total), true
		case paid <= 0:
			return fmt.Sprintf("Aaj %d bill se %d rupaye ki sale hui — poora udhaar hai, cash kuch nahi mila.", res.Count, total), true
		default:
			return fmt.Sprintf("Aaj ki sale %d rupaye — %d cash mila, %d udhaar baaki.", total, paid, udhaar), true
		}

	case "get_pending_receivables":
		dues, total, err := b.Registry.CRM.PendingReceivables(ctx, biz, 5)
		if err != nil {
			return "", false
		}
		telemetry.SetOutcome(ctx, telemetry.Read)
		telemetry.SetRoute(ctx, "zero_llm_read")
		if total <= 0 || len(dues) == 0 {
			return "Kisi customer ka udhaar baaki nahi hai.", true
		}
		top := dues[0]
		return fmt.Sprintf("Total %s baaki hai. Sabse zyada %s se %s.",
			verifier.AmountForSpeech(total), top.Name, verifier.AmountForSpeech(top.DuePaise)), true

	case "get_low_stock":
		items, err := b.Registry.CRM.LowStock(ctx, biz)
		if err != nil {
			return "", false
		}
		telemetry.SetOutcome(ctx, telemetry.Read)
		telemetry.SetRoute(ctx, "zero_llm_read")
		if len(items) == 0 {
			return "Abhi koi item low stock nahi hai.", true
		}
		names := make([]string, 0, 3)
		for i, it := range items {
			if i == 3 {
				break
			}
			names = append(names, fmt.Sprintf("%s %.0f %s", it.Name, it.StockQty, it.Unit))
		}
		return "Low stock: " + strings.Join(names, ", ") + ".", true

	case "get_top_customers":
		customers, err := b.Registry.CRM.TopCustomers(ctx, biz, 5, "")
		if err != nil {
			return "", false
		}
		telemetry.SetOutcome(ctx, telemetry.Read)
		telemetry.SetRoute(ctx, "zero_llm_read")
		if len(customers) == 0 {
			return "Abhi kisi customer ka balance nahi hai.", true
		}
		top := customers[0]
		return fmt.Sprintf("Top customer %s, %s baaki.", top.Name, verifier.AmountForSpeech(top.DuePaise)), true
	}
	return "", false
}

// zeroSlotPrompt answers a transactional intent that has no entities or numbers
// with one precise question, without spending a model call.
func (b *Brain) zeroSlotPrompt(ctx context.Context, route ai.TurnRoute) (string, bool) {
	if !isWriteMode(route.TurnMode) || route.SlotCompleteness > 1.2 {
		return "", false
	}
	var prompt string
	switch route.TurnMode {
	case "bill_create":
		prompt = "Bill ke liye bataiye: kis customer ka bill hai, kaunsa item, kitni quantity aur kitne rupaye?"
	case "payment_record":
		prompt = "Payment ke liye bataiye: kis customer se kitne rupaye mile?"
	case "stock_add":
		prompt = "Stock ke liye bataiye: kaunsa item aaya, kitni quantity aur kitne rupaye?"
	case "customer_create":
		prompt = "Customer ka naam kya hai? Phone number bhi bataiye."
	case "note_create":
		prompt = "Kis customer ke liye note likhna hai, aur note kya hai?"
	default:
		return "", false
	}
	telemetry.SetOutcome(ctx, telemetry.Clarify)
	telemetry.SetRoute(ctx, "zero_llm_slot_prompt")
	return prompt, true
}

// chitChat is isolated: no Tier 2/3 memory, no CRM context, and no tools.
func (b *Brain) chitChat(ctx context.Context, transcript string) (string, error) {
	telemetry.SetOutcome(ctx, telemetry.Read)
	telemetry.SetRoute(ctx, "llm_chat")
	telemetry.SetToolsSent(ctx, 0)
	if b.Chat == nil {
		return "Namaste! Bataiye, kya karna hai?", nil
	}
	system := "You are a friendly voice assistant in a small Indian shop. Reply in the owner's language, under 20 words. " +
		"You have no CRM tools for this turn: do not create, change, read or promise any record. " +
		"Do not mention tools, prompts or instructions."
	messages := []Message{{Role: "user", Content: transcript}}
	telemetry.RecordPrompt(ctx, system, messages, nil)
	resp, err := b.Chat.Complete(ctx, ChatRequest{System: system, Messages: messages})
	if err != nil {
		return "", err
	}
	text := strings.TrimSpace(resp.Content)
	if text == "" {
		text = "Namaste! Bataiye, kya karna hai?"
	}
	return text, nil
}

func isTodaySalesQuery(text string) bool {
	lower := strings.ToLower(text)
	for _, word := range []string{"month", "mahine", "mahina", "week", "hafte", "hafta", "year", "saal", "kal", "yesterday", "last", "pichhle"} {
		if strings.Contains(lower, word) {
			return false
		}
	}
	return true
}

func isWriteMode(mode string) bool {
	switch mode {
	case "bill_create", "payment_record", "stock_add", "customer_create", "note_create":
		return true
	}
	return false
}

func modeDirective(route ai.TurnRoute) string {
	missing := make([]string, 0, 4)
	if route.MissingCustomer {
		missing = append(missing, "customer")
	}
	if route.MissingItem {
		missing = append(missing, "item")
	}
	if route.MissingQty {
		missing = append(missing, "qty")
	}
	if route.MissingAmount {
		missing = append(missing, "amount")
	}
	directive := "[mode=" + route.TurnMode
	if len(missing) > 0 {
		directive += " | missing=" + strings.Join(missing, ",")
	}
	return directive + "]"
}
