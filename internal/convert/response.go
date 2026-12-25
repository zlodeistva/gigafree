package convert

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"gigafree/internal/openai"
)

// Response mirrors the GigaChat chat completion body.
type Response struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	Model   string `json:"model"`
	Choices []struct {
		Index        int             `json:"index"`
		Message      ResponseMessage `json:"message"`
		FinishReason string          `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
		PrecachedTokens  int `json:"precached_prompt_tokens"`
	} `json:"usage"`
}

// ResponseMessage is a GigaChat assistant message.
type ResponseMessage struct {
	Role             string          `json:"role"`
	Content          json.RawMessage `json:"content"`
	FunctionCall     *LegacyCall     `json:"function_call"`
	ToolCalls        []LegacyCall    `json:"tool_calls"`
	ReasoningContent string          `json:"reasoning_content"`
}

// LegacyCall is GigaChat's function_call shape: arguments is an object, not a
// JSON-encoded string.
type LegacyCall struct {
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
	Function  *LegacyCall     `json:"function,omitempty"`
}

// ToOpenAI converts a GigaChat completion into an OpenAI completion.
func ToOpenAI(body []byte, model string) (*openai.ChatResponse, error) {
	var gc Response
	if err := json.Unmarshal(body, &gc); err != nil {
		return nil, fmt.Errorf("decode upstream response: %w", err)
	}
	out := &openai.ChatResponse{
		ID:      gc.ID,
		Object:  "chat.completion",
		Created: gc.Created,
		Model:   model,
	}
	if out.ID == "" {
		out.ID = "chatcmpl-" + randomID()
	}
	if out.Created == 0 {
		out.Created = time.Now().Unix()
	}
	if gc.Model != "" {
		out.Model = gc.Model
	}
	if gc.Usage != nil {
		out.Usage = &openai.Usage{
			PromptTokens:     gc.Usage.PromptTokens,
			CompletionTokens: gc.Usage.CompletionTokens,
			TotalTokens:      gc.Usage.TotalTokens,
		}
		if out.Usage.TotalTokens == 0 {
			out.Usage.TotalTokens = out.Usage.PromptTokens + out.Usage.CompletionTokens
		}
	}
	for _, ch := range gc.Choices {
		msg := openai.Message{Role: "assistant"}
		text, _ := openai.TextContent(ch.Message.Content)
		msg.Content = openai.EncodeString(text)
		msg.ReasoningContent = ch.Message.ReasoningContent

		calls := ch.Message.ToolCalls
		if len(calls) == 0 && ch.Message.FunctionCall != nil && ch.Message.FunctionCall.Name != "" {
			calls = []LegacyCall{*ch.Message.FunctionCall}
		}
		for _, c := range calls {
			name := c.Name
			rawArgs := c.Arguments
			if c.Function != nil {
				if name == "" {
					name = c.Function.Name
				}
				if len(rawArgs) == 0 {
					rawArgs = c.Function.Arguments
				}
			}
			if name == "" {
				continue
			}
			args := quoteArguments(rawArgs)
			if name == RequiredCallShim {
				if realName, realArgs, ok := UnwrapRequiredCall(args); ok {
					name, args = realName, realArgs
				}
			}
			id := c.ID
			if id == "" {
				id = "call_" + randomID()
			}
			msg.ToolCalls = append(msg.ToolCalls, openai.ToolCall{
				ID:   id,
				Type: "function",
				Function: openai.FunctionCall{
					Name:      name,
					Arguments: json.RawMessage(quoteString(args)),
				},
			})
		}

		finish := mapFinish(ch.FinishReason, len(msg.ToolCalls) > 0)
		out.Choices = append(out.Choices, openai.Choice{
			Index:        ch.Index,
			Message:      msg,
			FinishReason: &finish,
		})
	}
	if len(out.Choices) == 0 {
		finish := "stop"
		out.Choices = []openai.Choice{{
			Index:        0,
			Message:      openai.Message{Role: "assistant", Content: openai.EncodeString("")},
			FinishReason: &finish,
		}}
	}
	return out, nil
}

func mapFinish(reason string, hasTools bool) string {
	switch reason {
	case "length":
		return "length"
	case "content_filter":
		return "content_filter"
	case "function_call", "tool_calls":
		return "tool_calls"
	case "stop", "":
		if hasTools {
			return "tool_calls"
		}
		return "stop"
	default:
		if hasTools {
			return "tool_calls"
		}
		return "stop"
	}
}

// quoteArguments renders GigaChat's object-shaped arguments as the JSON string
// OpenAI expects.
func quoteArguments(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "{}"
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if s == "" {
			return "{}"
		}
		return s
	}
	var v interface{}
	if err := json.Unmarshal(raw, &v); err != nil {
		return "{}"
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func randomID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}
