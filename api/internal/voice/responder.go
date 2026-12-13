package voice

import (
	"context"
	"fmt"
)

// TemplateResponder is the Phase 1 stand-in for the conversational brain. It
// proves the audio loop end to end; Phase 2 replaces it with Groq tool calling
// and does not touch the gateway.
//
// It never invents a number and never writes to the ledger, which keeps the
// Phase 1 channel honest while the real brain is absent.
type TemplateResponder struct{}

func (TemplateResponder) Reply(_ context.Context, _ *Turn, transcript string, st State) (string, error) {
	draft := st.Draft.Summary()
	if draft == "" || draft == "no draft" {
		return fmt.Sprintf("आपने कहा: %s", transcript), nil
	}
	return fmt.Sprintf("आपने कहा: %s। ड्राफ़्ट: %s", transcript, draft), nil
}
