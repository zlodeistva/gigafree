package convert

import (
	"encoding/json"
	"testing"

	"gigafree/internal/openai"
)

func TestToOpenAIConvertsLegacyFunctionCall(t *testing.T) {
	body := []byte(`{
		"id":"abc",
		"model":"GigaChat-3.5-432B-A28B",
		"created":1700000000,
		"choices":[{
			"index":0,
			"message":{
				"role":"assistant",
				"content":"",
				"function_call":{"name":"get_weather","arguments":{"city":"Paris"}}
			},
			"finish_reason":"function_call"
		}],
		"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}
	}`)
	resp, err := ToOpenAI(body, "ignored")
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if resp.Object != "chat.completion" {
		t.Fatalf("unexpected object %q", resp.Object)
	}
	if resp.Model != "GigaChat-3.5-432B-A28B" {
		t.Fatalf("model must come from upstream, got %q", resp.Model)
	}
	if len(resp.Choices) != 1 {
		t.Fatalf("expected one choice")
	}
	ch := resp.Choices[0]
	if ch.FinishReason == nil || *ch.FinishReason != "tool_calls" {
		t.Fatalf("function_call must map to tool_calls, got %v", ch.FinishReason)
	}
	if len(ch.Message.ToolCalls) != 1 {
		t.Fatalf("expected one tool call, got %d", len(ch.Message.ToolCalls))
	}
	tc := ch.Message.ToolCalls[0]
	if tc.Type != "function" || tc.Function.Name != "get_weather" {
		t.Fatalf("unexpected tool call %#v", tc)
	}
	var args string
	if err := json.Unmarshal(tc.Function.Arguments, &args); err != nil {
		t.Fatalf("arguments must be a JSON string, got %s", tc.Function.Arguments)
	}
	if args != `{"city":"Paris"}` {
		t.Fatalf("unexpected arguments string %q", args)
	}
	if resp.Usage == nil || resp.Usage.TotalTokens != 15 {
		t.Fatalf("usage not mapped: %#v", resp.Usage)
	}
}

func TestToOpenAIUnwrapsRequiredShim(t *testing.T) {
	body := []byte(`{
		"choices":[{
			"index":0,
			"message":{"role":"assistant","content":"","function_call":{
				"name":"__required_call",
				"arguments":{"name":"search","arguments":"{\"q\":\"go\"}"}
			}},
			"finish_reason":"function_call"
		}]
	}`)
	resp, err := ToOpenAI(body, "m")
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	tc := resp.Choices[0].Message.ToolCalls[0]
	if tc.Function.Name != "search" {
		t.Fatalf("shim must be unwrapped, got %q", tc.Function.Name)
	}
	var args string
	_ = json.Unmarshal(tc.Function.Arguments, &args)
	if args != `{"q":"go"}` {
		t.Fatalf("unexpected unwrapped arguments %q", args)
	}
}

func TestToOpenAIMapsLength(t *testing.T) {
	body := []byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"partial"},"finish_reason":"length"}]}`)
	resp, err := ToOpenAI(body, "m")
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if got := *resp.Choices[0].FinishReason; got != "length" {
		t.Fatalf("finish_reason must stay length, got %q", got)
	}
}

func TestToOpenAIFallsBackWhenNoChoices(t *testing.T) {
	resp, err := ToOpenAI([]byte(`{"choices":[]}`), "m")
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if len(resp.Choices) != 1 || *resp.Choices[0].FinishReason != "stop" {
		t.Fatalf("expected a synthetic stop choice, got %#v", resp.Choices)
	}
	if resp.ID == "" || resp.Created == 0 {
		t.Fatalf("id/created must be filled in")
	}
}

func TestStreamConverterEmitsRoleThenContent(t *testing.T) {
	conv := NewStreamConverter("m", false)
	first, _ := conv.HandleEvent([]byte(`{"choices":[{"index":0,"delta":{"role":"assistant","content":"Hel"}}]}`))
	if len(first) != 1 {
		t.Fatalf("expected one chunk, got %d", len(first))
	}
	if first[0].Choices[0].Delta.Role != "assistant" {
		t.Fatalf("first chunk must carry the role")
	}
	if *first[0].Choices[0].Delta.Content != "Hel" {
		t.Fatalf("unexpected content")
	}

	second, _ := conv.HandleEvent([]byte(`{"choices":[{"index":0,"delta":{"content":"lo"}}]}`))
	if second[0].Choices[0].Delta.Role != "" {
		t.Fatalf("role must be sent only once")
	}

	final, _ := conv.HandleEvent([]byte(`{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`))
	if len(final) != 1 || *final[0].Choices[0].FinishReason != "stop" {
		t.Fatalf("expected finish chunk, got %#v", final)
	}
	if final[0].Choices[0].Delta.ToolCalls != nil {
		t.Fatalf("no tool calls expected")
	}
}

func TestStreamConverterBuffersToolCalls(t *testing.T) {
	conv := NewStreamConverter("m", false)
	first, _ := conv.HandleEvent([]byte(`{"choices":[{"index":0,"delta":{"role":"assistant","function_call":{"name":"get_weather","arguments":{"city":"Paris"}}}}]}`))
	if len(first) != 1 {
		t.Fatalf("role chunk expected, got %d", len(first))
	}
	if len(first[0].Choices[0].Delta.ToolCalls) != 0 {
		t.Fatalf("tool call must be buffered until finish")
	}
	final, _ := conv.HandleEvent([]byte(`{"choices":[{"index":0,"delta":{},"finish_reason":"function_call"}]}`))
	if len(final) != 1 {
		t.Fatalf("expected one finish chunk, got %d", len(final))
	}
	choice := final[0].Choices[0]
	if choice.FinishReason == nil || *choice.FinishReason != "tool_calls" {
		t.Fatalf("unexpected finish reason %v", choice.FinishReason)
	}
	if len(choice.Delta.ToolCalls) != 1 {
		t.Fatalf("expected buffered tool call, got %d", len(choice.Delta.ToolCalls))
	}
	tc := choice.Delta.ToolCalls[0]
	if tc.Function.Name != "get_weather" {
		t.Fatalf("unexpected name %q", tc.Function.Name)
	}
	var args string
	if err := json.Unmarshal(tc.Function.Arguments, &args); err != nil {
		t.Fatalf("arguments must be a JSON string")
	}
	if args != `{"city":"Paris"}` {
		t.Fatalf("unexpected accumulated arguments %q", args)
	}
}

func TestStreamConverterAccumulatesChunkedArguments(t *testing.T) {
	conv := NewStreamConverter("m", false)
	events := []string{
		`{"choices":[{"index":0,"delta":{"function_call":{"name":"shell","arguments":""}}}]}`,
		`{"choices":[{"index":0,"delta":{"function_call":{"arguments":"{\"command\":"}}}]}`,
		`{"choices":[{"index":0,"delta":{"function_call":{"arguments":"\"ls\"}"}}}]}`,
		`{"choices":[{"index":0,"delta":{},"finish_reason":"function_call"}]}`,
	}
	var out []openai.Chunk
	for _, ev := range events {
		chunks, _ := conv.HandleEvent([]byte(ev))
		out = append(out, chunks...)
	}
	if len(out) == 0 {
		t.Fatal("expected finish chunk")
	}
	choice := out[len(out)-1].Choices[0]
	if len(choice.Delta.ToolCalls) != 1 {
		t.Fatalf("expected one tool call, got %d", len(choice.Delta.ToolCalls))
	}
	tc := choice.Delta.ToolCalls[0]
	if tc.Function.Name != "shell" {
		t.Fatalf("unexpected name %q", tc.Function.Name)
	}
	var args string
	if err := json.Unmarshal(tc.Function.Arguments, &args); err != nil {
		t.Fatalf("arguments must be a JSON string, got %s", tc.Function.Arguments)
	}
	if args != `{"command":"ls"}` {
		t.Fatalf("unexpected arguments %q", args)
	}
}

func TestStreamConverterKeepsEmptyObjectArgumentFragment(t *testing.T) {
	conv := NewStreamConverter("m", false)
	events := []string{
		`{"choices":[{"index":0,"delta":{"function_call":{"name":"shell","arguments":"{\"a\":"}}}]}`,
		`{"choices":[{"index":0,"delta":{"function_call":{"arguments":"{}"}}}]}`,
		`{"choices":[{"index":0,"delta":{"function_call":{"arguments":"}"}}}]}`,
		`{"choices":[{"index":0,"delta":{},"finish_reason":"function_call"}]}`,
	}
	var out []openai.Chunk
	for _, ev := range events {
		chunks, _ := conv.HandleEvent([]byte(ev))
		out = append(out, chunks...)
	}
	if len(out) == 0 {
		t.Fatal("expected finish chunk")
	}
	var args string
	if err := json.Unmarshal(out[len(out)-1].Choices[0].Delta.ToolCalls[0].Function.Arguments, &args); err != nil {
		t.Fatal(err)
	}
	if args != `{"a":{}}` {
		t.Fatalf("unexpected arguments %q", args)
	}
}

func TestStreamConverterFinalizeUsage(t *testing.T) {
	conv := NewStreamConverter("m", true)
	conv.HandleEvent([]byte(`{"choices":[{"index":0,"delta":{"content":"x"}}],"usage":{"prompt_tokens":3,"completion_tokens":2}}`))
	conv.HandleEvent([]byte(`{"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`))
	out := conv.Finalize()
	if len(out) != 1 || out[0].Usage == nil {
		t.Fatalf("expected a usage chunk, got %#v", out)
	}
	if out[0].Usage.TotalTokens != 5 {
		t.Fatalf("total must be derived, got %d", out[0].Usage.TotalTokens)
	}
	if len(out[0].Choices) != 0 {
		t.Fatalf("usage chunk must have no choices")
	}
}

func TestStreamConverterHandlesNonStreamedMessage(t *testing.T) {
	conv := NewStreamConverter("m", false)
	out, _ := conv.HandleEvent([]byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"whole answer"},"finish_reason":"stop"}]}`))
	if len(out) != 1 {
		t.Fatalf("expected one chunk, got %d", len(out))
	}
	d := out[0].Choices[0].Delta
	if d.Content == nil || *d.Content != "whole answer" {
		t.Fatalf("message must be normalised into a delta: %#v", d)
	}
}

func TestStreamConverterHandlesNonStreamedMessageToolCalls(t *testing.T) {
	conv := NewStreamConverter("m", false)
	out, _ := conv.HandleEvent([]byte(`{"choices":[{"index":0,"message":{"role":"assistant","content":"","tool_calls":[{"name":"shell","arguments":{"command":"ls"}}]},"finish_reason":"tool_calls"}]}`))
	if len(out) != 1 {
		t.Fatalf("expected one chunk, got %d", len(out))
	}
	calls := out[0].Choices[0].Delta.ToolCalls
	if len(calls) != 1 || calls[0].Function.Name != "shell" {
		t.Fatalf("tool call must be preserved: %#v", calls)
	}
	var args string
	if err := json.Unmarshal(calls[0].Function.Arguments, &args); err != nil || args != `{"command":"ls"}` {
		t.Fatalf("unexpected arguments %s (err %v)", calls[0].Function.Arguments, err)
	}
}
