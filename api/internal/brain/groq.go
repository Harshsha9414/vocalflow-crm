package brain

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"vocalflow/api/internal/tools"
)

// GroqChat is the OpenAI-compatible tool-calling client. One request per ReAct
// step; the brain owns the loop.
type GroqChat struct {
	APIKey  string
	BaseURL string
	Model   string
	Client  *http.Client
}

const (
	DefaultGroqBase  = "https://api.groq.com/openai/v1"
	DefaultGroqModel = "openai/gpt-oss-120b"
)

func NewGroqChat(apiKey, baseURL, model string) *GroqChat {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultGroqBase
	}
	if strings.TrimSpace(model) == "" {
		model = DefaultGroqModel
	}
	return &GroqChat{
		APIKey:  apiKey,
		BaseURL: strings.TrimRight(baseURL, "/"),
		Model:   model,
		Client:  &http.Client{Timeout: 20 * time.Second},
	}
}

func NewGroqChatFromEnv() *GroqChat {
	key := os.Getenv("GROQ_API_KEY")
	if strings.TrimSpace(key) == "" {
		key = os.Getenv("LLM_API_KEY")
	}
	return NewGroqChat(key, os.Getenv("LLM_BASE_URL"), os.Getenv("LLM_MODEL"))
}

func (g *GroqChat) Available() bool {
	return g != nil && strings.TrimSpace(g.APIKey) != ""
}

type groqTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"`
	} `json:"function"`
}

type groqRequest struct {
	Model       string        `json:"model"`
	Messages    []groqMessage `json:"messages"`
	Tools       []groqTool    `json:"tools,omitempty"`
	Temperature float64       `json:"temperature"`
	MaxTokens   int           `json:"max_tokens"`
}

type groqMessage struct {
	Role       string         `json:"role"`
	Content    string         `json:"content,omitempty"`
	ToolCalls  []groqToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
	Name       string         `json:"name,omitempty"`
}

type groqToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type groqResponse struct {
	Choices []struct {
		Message struct {
			Content   string         `json:"content"`
			ToolCalls []groqToolCall `json:"tool_calls"`
		} `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (g *GroqChat) Complete(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	if !g.Available() {
		return ChatResponse{}, fmt.Errorf("brain: GROQ_API_KEY is not set")
	}

	msgs := make([]groqMessage, 0, len(req.Messages)+1)
	msgs = append(msgs, groqMessage{Role: "system", Content: req.System})
	for _, m := range req.Messages {
		gm := groqMessage{Role: m.Role, Content: m.Content, ToolCallID: m.ToolCallID, Name: m.Name}
		for _, tc := range m.ToolCalls {
			gm.ToolCalls = append(gm.ToolCalls, groqToolCall{
				ID: tc.ID, Type: "function",
				Function: struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				}{Name: tc.Name, Arguments: tc.Arguments},
			})
		}
		msgs = append(msgs, gm)
	}

	body := groqRequest{
		Model:       g.Model,
		Messages:    msgs,
		Tools:       toGroqTools(req.Tools),
		Temperature: 0,
		MaxTokens:   400,
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return ChatResponse{}, err
	}

	// Free tiers meter tokens per minute, and a shop turn costs several model
	// calls. A 429 is a "wait", not a failure: retry twice before giving up.
	var raw []byte
	for attempt := 0; attempt < 3; attempt++ {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, g.BaseURL+"/chat/completions", bytes.NewReader(payload))
		if err != nil {
			return ChatResponse{}, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("Authorization", "Bearer "+g.APIKey)

		res, err := g.Client.Do(httpReq)
		if err != nil {
			return ChatResponse{}, fmt.Errorf("brain: groq request: %w", err)
		}
		raw, _ = io.ReadAll(io.LimitReader(res.Body, 1<<20))
		res.Body.Close()

		if res.StatusCode == http.StatusTooManyRequests && attempt < 2 {
			wait := retryAfter(string(raw))
			select {
			case <-time.After(wait):
				continue
			case <-ctx.Done():
				return ChatResponse{}, ctx.Err()
			}
		}
		if res.StatusCode < 200 || res.StatusCode >= 300 {
			return ChatResponse{}, fmt.Errorf("brain: groq status %d: %s", res.StatusCode, truncate(string(raw), 300))
		}
		break
	}

	var out groqResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return ChatResponse{}, fmt.Errorf("brain: groq decode: %w", err)
	}
	if out.Error != nil {
		return ChatResponse{}, fmt.Errorf("brain: groq: %s", out.Error.Message)
	}
	if len(out.Choices) == 0 {
		return ChatResponse{}, fmt.Errorf("brain: groq returned no choices")
	}

	msg := out.Choices[0].Message
	resp := ChatResponse{Content: strings.TrimSpace(msg.Content)}
	for _, tc := range msg.ToolCalls {
		resp.ToolCalls = append(resp.ToolCalls, ToolCall{
			ID: tc.ID, Name: tc.Function.Name, Arguments: tc.Function.Arguments,
		})
	}
	return resp, nil
}

func toGroqTools(specs []tools.Spec) []groqTool {
	out := make([]groqTool, 0, len(specs))
	for _, s := range specs {
		var t groqTool
		t.Type = "function"
		t.Function.Name = s.Name
		t.Function.Description = s.Description
		t.Function.Parameters = s.Parameters
		out = append(out, t)
	}
	return out
}

// retryAfter reads Groq's "try again in 4.62s" hint, clamped to something sane.
func retryAfter(body string) time.Duration {
	const prefix = "try again in "
	if i := strings.Index(body, prefix); i >= 0 {
		rest := body[i+len(prefix):]
		if j := strings.IndexAny(rest, "sm"); j > 0 {
			if v, err := strconv.ParseFloat(strings.TrimSpace(rest[:j]), 64); err == nil {
				d := time.Duration(v * float64(time.Second))
				if d > 0 && d < 15*time.Second {
					return d + 250*time.Millisecond
				}
			}
		}
	}
	return 3 * time.Second
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
