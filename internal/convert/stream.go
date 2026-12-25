package convert

import (
	"encoding/json"
	"sort"
	"time"

	"gigafree/internal/openai"
)

// streamEvent is one GigaChat SSE payload.
type streamEvent struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Created int64  `json:"created"`
	Choices []struct {
		Index int `json:"index"`
		Delta struct {
			Role             string          `json:"role"`
			Content          *string         `json:"content"`
			ReasoningContent string          `json:"reasoning_content"`
			FunctionCall     *LegacyCall     `json:"function_call"`
			ToolCalls        []LegacyToolRef `json:"tool_calls"`
		} `json:"delta"`
		Message      *ResponseMessage `json:"message"`
		FinishReason string           `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

// LegacyToolRef is a streamed tool call fragment.
type LegacyToolRef struct {
	Index    *int       `json:"index"`
	ID       string     `json:"id"`
	Type     string     `json:"type"`
	Function LegacyCall `json:"function"`
}

type toolAcc struct {
	id   string
	name string
	args string
}

// StreamConverter turns a GigaChat SSE stream into OpenAI chat.completion.chunk
// events. Tool calls are buffered and emitted as one complete delta at finish,
// which is what MultiTool's normalizeToolCallStream does for GigaChat upstreams.
type StreamConverter struct {
	Model        string
	IncludeUsage bool

	id      string
	created int64
	model   string

	roleSent bool
	tools    map[int]*toolAcc
	usage    *openai.Usage
}

// NewStreamConverter builds a converter for one request.
func NewStreamConverter(model string, includeUsage bool) *StreamConverter {
	return &StreamConverter{
		Model:        model,
		IncludeUsage: includeUsage,
		id:           "chatcmpl-" + randomID(),
		created:      time.Now().Unix(),
		tools:        map[int]*toolAcc{},
	}
}

// HandleEvent converts one upstream event. It returns the OpenAI chunks to
// send, and done=true once the stream is logically finished (a [DONE] marker is
// still written by the caller).
func (s *StreamConverter) HandleEvent(payload []byte) ([]openai.Chunk, bool) {
	var ev streamEvent
	if err := json.Unmarshal(payload, &ev); err != nil {
		return nil, false
	}
	if ev.ID != "" {
		s.id = ev.ID
	}
	if ev.Created != 0 {
		s.created = ev.Created
	}
	if ev.Model != "" {
		s.model = ev.Model
	}
	if ev.Usage != nil {
		total := ev.Usage.TotalTokens
		if total == 0 {
			total = ev.Usage.PromptTokens + ev.Usage.CompletionTokens
		}
		s.usage = &openai.Usage{
			PromptTokens:     ev.Usage.PromptTokens,
			CompletionTokens: ev.Usage.CompletionTokens,
			TotalTokens:      total,
		}
	}

	var out []openai.Chunk
	for _, ch := range ev.Choices {
		d := ch.Delta

		// Some deployments answer with a non-streamed message even in stream
		// mode; normalise it into a delta.
		if ch.Message != nil && d.Role == "" && d.Content == nil && d.FunctionCall == nil && len(d.ToolCalls) == 0 {
			d.Role = ch.Message.Role
			if ch.Message.Content != nil {
				text, _ := openai.TextContent(ch.Message.Content)
				d.Content = &text
			}
			d.ReasoningContent = ch.Message.ReasoningContent
			d.FunctionCall = ch.Message.FunctionCall
			for i, tc := range ch.Message.ToolCalls {
				idx := i
				d.ToolCalls = append(d.ToolCalls, LegacyToolRef{Index: &idx, Type: "function", Function: tc})
			}
		}

		delta := openai.ChunkDelta{}
		empty := true

		if !s.roleSent {
			delta.Role = "assistant"
			s.roleSent = true
			empty = false
		}
		if d.Content != nil && *d.Content != "" {
			delta.Content = d.Content
			empty = false
		}
		if d.ReasoningContent != "" {
			delta.ReasoningContent = d.ReasoningContent
			empty = false
		}

		// Accumulate tool/function calls; emit them at finish.
		if d.FunctionCall != nil {
			s.accumulate(0, "", d.FunctionCall.Name, argumentFragment(d.FunctionCall.Arguments))
		}
		for _, tc := range d.ToolCalls {
			idx := 0
			if tc.Index != nil {
				idx = *tc.Index
			}
			s.accumulate(idx, tc.ID, tc.Function.Name, argumentFragment(tc.Function.Arguments))
		}

		if ch.FinishReason != "" {
			calls := s.takeCalls()
			if len(calls) > 0 {
				delta.ToolCalls = calls
				empty = false
			}
			finish := mapFinish(ch.FinishReason, len(calls) > 0)
			out = append(out, s.chunk(ch.Index, delta, &finish))
			continue
		}
		if empty {
			continue
		}
		out = append(out, s.chunk(ch.Index, delta, nil))
	}
	return out, false
}

func (s *StreamConverter) accumulate(idx int, id, name, args string) {
	acc, ok := s.tools[idx]
	if !ok {
		acc = &toolAcc{id: id, name: name}
		s.tools[idx] = acc
	}
	if id != "" && acc.id == "" {
		acc.id = id
	}
	if name != "" && acc.name == "" {
		acc.name = name
	}
	if args != "" {
		acc.args += args
	}
}

// takeCalls returns the buffered tool calls and clears them so a repeated
// finish event cannot emit the same calls twice.
func (s *StreamConverter) takeCalls() []openai.ToolCall {
	if len(s.tools) == 0 {
		return nil
	}
	keys := make([]int, 0, len(s.tools))
	for k := range s.tools {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	out := make([]openai.ToolCall, 0, len(keys))
	for i, k := range keys {
		acc := s.tools[k]
		if acc.name == "" {
			continue
		}
		name := acc.name
		args := acc.args
		if args == "" {
			args = "{}"
		}
		// Unwrap the emulated required call back into the real tool.
		if name == RequiredCallShim {
			if realName, realArgs, ok := UnwrapRequiredCall(args); ok {
				name, args = realName, realArgs
			}
		}
		id := acc.id
		if id == "" {
			id = "call_" + randomID()
		}
		idx := i
		out = append(out, openai.ToolCall{
			ID:    id,
			Type:  "function",
			Index: &idx,
			Function: openai.FunctionCall{
				Name:      name,
				Arguments: json.RawMessage(quoteString(args)),
			},
		})
	}
	s.tools = map[int]*toolAcc{}
	return out
}

// argumentFragment returns the decoded text of a streamed tool argument. The
// upstream sends fragments as JSON strings, while full calls use an object.
func argumentFragment(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return string(raw)
}

func quoteString(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		return `"{}"`
	}
	return string(b)
}

func (s *StreamConverter) chunk(index int, delta openai.ChunkDelta, finish *string) openai.Chunk {
	model := s.Model
	if model == "" {
		model = s.model
	}
	return openai.Chunk{
		ID:      s.id,
		Object:  "chat.completion.chunk",
		Created: s.created,
		Model:   model,
		Choices: []openai.ChunkChoice{{
			Index:        index,
			Delta:        delta,
			FinishReason: finish,
		}},
	}
}

// FlushPending emits any tool calls that were buffered but never closed by an
// upstream finish_reason (some GigaChat deployments end the stream at [DONE]).
func (s *StreamConverter) FlushPending() []openai.Chunk {
	calls := s.takeCalls()
	if len(calls) == 0 {
		return nil
	}
	finish := "tool_calls"
	return []openai.Chunk{s.chunk(0, openai.ChunkDelta{ToolCalls: calls}, &finish)}
}

// Finalize returns the trailing chunks: an optional usage-only chunk (when the
// client asked for it) and nothing else. It is safe to call more than once.
func (s *StreamConverter) Finalize() []openai.Chunk {
	if !s.IncludeUsage || s.usage == nil {
		return nil
	}
	model := s.model
	if model == "" {
		model = s.Model
	}
	return []openai.Chunk{{
		ID:      s.id,
		Object:  "chat.completion.chunk",
		Created: s.created,
		Model:   model,
		Choices: []openai.ChunkChoice{},
		Usage:   s.usage,
	}}
}
