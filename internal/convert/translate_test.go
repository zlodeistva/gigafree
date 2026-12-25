package convert

import (
	"encoding/json"
	"strings"
	"testing"

	"gigafree/internal/openai"
)

func TestResponseFormatJSONObjectAddsSystemHint(t *testing.T) {
	req := mustRequest(t, `{
		"messages":[{"role":"user","content":"give me json"}],
		"response_format":{"type":"json_object"}
	}`)
	out, err := Translate(req, Options{DefaultModel: "m", NativeTools: true})
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	msgs := out.Payload["messages"].([]map[string]interface{})
	if len(msgs) != 2 {
		t.Fatalf("expected a prepended system message, got %d messages: %#v", len(msgs), msgs)
	}
	if msgs[0]["role"] != "system" {
		t.Fatalf("first message must be system, got %#v", msgs[0])
	}
	content, _ := msgs[0]["content"].(string)
	if !strings.Contains(content, "JSON object") {
		t.Fatalf("system hint missing: %q", content)
	}
	// The hint must reach the payload, not just a local slice.
	if out.Payload["messages"].([]map[string]interface{})[0]["role"] != "system" {
		t.Fatalf("payload messages must contain the hint")
	}
}

func TestResponseFormatJSONSchemaIsInlined(t *testing.T) {
	schema := `{"type":"object","properties":{"answer":{"type":"string"}}}`
	req := mustRequest(t, `{
		"messages":[{"role":"system","content":"be terse"},{"role":"user","content":"q"}],
		"response_format":{"type":"json_schema","json_schema":`+schema+`}
	}`)
	out, err := Translate(req, Options{DefaultModel: "m", NativeTools: true})
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	msgs := out.Payload["messages"].([]map[string]interface{})
	if len(msgs) != 2 {
		t.Fatalf("existing system message must be extended, not duplicated: %d", len(msgs))
	}
	content, _ := msgs[0]["content"].(string)
	if !strings.HasPrefix(content, "be terse") {
		t.Fatalf("original system prompt must be preserved: %q", content)
	}
	if !strings.Contains(content, schema) {
		t.Fatalf("schema must be inlined into the system prompt: %q", content)
	}
}

func TestResponseFormatJSONSchemaWrapperIsUnwrapped(t *testing.T) {
	req := mustRequest(t, `{
		"messages":[{"role":"user","content":"q"}],
		"response_format":{"type":"json_schema","json_schema":{
			"name":"answer","strict":true,
			"schema":{"type":"object","properties":{"answer":{"type":"string"}}}
		}}
	}`)
	out, err := Translate(req, Options{DefaultModel: "m", NativeTools: true})
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	msgs := out.Payload["messages"].([]map[string]interface{})
	content := msgs[0]["content"].(string)
	if !strings.Contains(content, `"properties"`) || strings.Contains(content, `"strict"`) {
		t.Fatalf("wrapper must be unwrapped to the schema: %q", content)
	}
}

func TestResponseFormatTextIsIgnored(t *testing.T) {
	req := mustRequest(t, `{
		"messages":[{"role":"user","content":"q"}],
		"response_format":{"type":"text"}
	}`)
	out, err := Translate(req, Options{DefaultModel: "m", NativeTools: true})
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	msgs := out.Payload["messages"].([]map[string]interface{})
	if len(msgs) != 1 || msgs[0]["role"] != "user" {
		t.Fatalf("text response_format must not modify messages: %#v", msgs)
	}
}

func TestSchemaCleanupRemovesUnsupportedRegex(t *testing.T) {
	raw := json.RawMessage(`{
		"type":"object",
		"$schema":"https://json-schema.org/draft/2020-12/schema",
		"properties":{
			"good":{"type":"string","pattern":"^[a-z]+$","format":"date"},
			"lookahead":{"type":"string","pattern":"(?=abc)"},
			"named":{"type":"string","pattern":"\\k<x>"},
			"unsupportedFormat":{"type":"string","format":"email"}
		}
	}`)
	cleaned := cleanSchema(raw).(map[string]interface{})
	if _, has := cleaned["$schema"]; has {
		t.Fatalf("$schema must be stripped")
	}
	props := cleaned["properties"].(map[string]interface{})
	good := props["good"].(map[string]interface{})
	if good["pattern"] != "^[a-z]+$" || good["format"] != "date" {
		t.Fatalf("supported pattern/format must survive: %#v", good)
	}
	for _, name := range []string{"lookahead", "named"} {
		p := props[name].(map[string]interface{})
		if _, has := p["pattern"]; has {
			t.Fatalf("%s: unsupported regex must be stripped: %#v", name, p)
		}
	}
	bad := props["unsupportedFormat"].(map[string]interface{})
	if _, has := bad["format"]; has {
		t.Fatalf("unsupported format must be stripped: %#v", bad)
	}
}

func TestCleanSchemaAlwaysHasObjectShape(t *testing.T) {
	for _, raw := range []json.RawMessage{nil, json.RawMessage(`{}`), json.RawMessage(`"nonsense"`)} {
		got := cleanSchema(raw).(map[string]interface{})
		if got["type"] != "object" {
			t.Fatalf("type must default to object: %#v", got)
		}
		if _, has := got["properties"]; !has {
			t.Fatalf("properties must be present: %#v", got)
		}
	}
}

func TestUnwrapRequiredCall(t *testing.T) {
	name, args, ok := UnwrapRequiredCall(`{"name":"search","arguments":"{\"q\":\"go\"}"}`)
	if !ok || name != "search" || args != `{"q":"go"}` {
		t.Fatalf("unwrap = %q %q %v", name, args, ok)
	}
	if _, _, ok := UnwrapRequiredCall(`{"name":"__required_call"}`); ok {
		t.Fatalf("the shim itself must not unwrap")
	}
	if _, _, ok := UnwrapRequiredCall(`not json`); ok {
		t.Fatalf("invalid JSON must not unwrap")
	}
}

func TestTranslatePreservesReasoningContent(t *testing.T) {
	req := mustRequest(t, `{
		"messages":[
			{"role":"assistant","content":"answer","reasoning_content":"because"},
			{"role":"user","content":"next"}
		]
	}`)
	out, err := Translate(req, Options{DefaultModel: "m", NativeTools: true})
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	msgs := out.Payload["messages"].([]map[string]interface{})
	if msgs[0]["reasoning_content"] != "because" {
		t.Fatalf("reasoning_content must be forwarded: %#v", msgs[0])
	}
}

func TestTranslateDropsReasoningOnlyAssistantTurn(t *testing.T) {
	req := mustRequest(t, `{
		"messages":[
			{"role":"user","content":"q"},
			{"role":"assistant","content":"","reasoning_content":"thinking only"},
			{"role":"user","content":"again"}
		]
	}`)
	out, err := Translate(req, Options{DefaultModel: "m", NativeTools: true})
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	msgs := out.Payload["messages"].([]map[string]interface{})
	if len(msgs) != 2 {
		t.Fatalf("reasoning-only assistant turn must be dropped, got %d: %#v", len(msgs), msgs)
	}
}

func TestTranslateParallelToolCallsAreSplit(t *testing.T) {
	req := mustRequest(t, `{
		"messages":[
			{"role":"user","content":"two things"},
			{"role":"assistant","content":null,"tool_calls":[
				{"id":"c1","type":"function","function":{"name":"a","arguments":"{}"}},
				{"id":"c2","type":"function","function":{"name":"b","arguments":"{}"}}
			]},
			{"role":"tool","tool_call_id":"c1","content":"one"},
			{"role":"tool","tool_call_id":"c2","content":"two"}
		]
	}`)
	out, err := Translate(req, Options{DefaultModel: "m", NativeTools: true})
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	msgs := out.Payload["messages"].([]map[string]interface{})
	// user + one assistant turn per tool + one function result per tool.
	if len(msgs) != 5 {
		t.Fatalf("expected 5 messages, got %d: %#v", len(msgs), msgs)
	}
	names := []string{}
	roles := []string{}
	for _, m := range msgs {
		roles = append(roles, m["role"].(string))
		if fc, ok := m["function_call"].(map[string]interface{}); ok {
			names = append(names, fc["name"].(string))
		}
	}
	if strings.Join(names, ",") != "a,b" {
		t.Fatalf("parallel calls must be replayed as separate turns, got %v", names)
	}
	// Each tool result must be preceded by the assistant turn that requested it.
	want := "user,assistant,function,assistant,function"
	if strings.Join(roles, ",") != want {
		t.Fatalf("roles = %v, want %s", roles, want)
	}
}

func TestMessageContentStringWithInlineDataURLIsStripped(t *testing.T) {
	long := strings.Repeat("A", 300)
	req := mustRequest(t, `{
		"messages":[{"role":"user","content":"see data:image/png;base64,`+long+`"}]
	}`)
	out, err := Translate(req, Options{DefaultModel: "m", NativeTools: true})
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	msgs := out.Payload["messages"].([]map[string]interface{})
	content := msgs[0]["content"].(string)
	if strings.Contains(content, long) {
		t.Fatalf("inline base64 must be stripped from text content")
	}
	if !strings.Contains(content, "omitted") {
		t.Fatalf("stripped media should leave a marker: %q", content)
	}
}

func TestTranslateDefaultsModel(t *testing.T) {
	req := mustRequest(t, `{"messages":[{"role":"user","content":"q"}]}`)
	out, err := Translate(req, Options{DefaultModel: "fallback-model", NativeTools: true})
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	if out.Payload["model"] != "fallback-model" {
		t.Fatalf("model = %v", out.Payload["model"])
	}
}

func TestTranslateMapsParameters(t *testing.T) {
	req := mustRequest(t, `{
		"messages":[{"role":"user","content":"q"}],
		"temperature":0.2,"top_p":0.9,"max_completion_tokens":256,
		"stop":["\n\n"],"seed":42,"user":"u1","presence_penalty":0.1,"frequency_penalty":0.2
	}`)
	out, err := Translate(req, Options{DefaultModel: "m", NativeTools: true})
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	p := out.Payload
	if p["temperature"] != 0.2 || p["top_p"] != 0.9 {
		t.Fatalf("sampling params not forwarded: %#v", p)
	}
	if p["max_tokens"] != 256 {
		t.Fatalf("max_completion_tokens must map to max_tokens, got %#v", p["max_tokens"])
	}
	if p["random_seed"] != 42 {
		t.Fatalf("seed must map to random_seed, got %#v", p["random_seed"])
	}
	if p["user"] != "u1" {
		t.Fatalf("user not forwarded")
	}
	if p["presence_penalty"] != 0.1 || p["frequency_penalty"] != 0.2 {
		t.Fatalf("penalties not forwarded")
	}
	if _, has := p["tools"]; has {
		t.Fatalf("OpenAI tools key must never be forwarded")
	}
}

func TestNativeToolsDisabledRemovesFunctionSurface(t *testing.T) {
	req := mustRequest(t, `{
		"messages":[{"role":"user","content":"q"}],
		"tools":[{"type":"function","function":{"name":"x","parameters":{"type":"object"}}}]
	}`)
	out, err := Translate(req, Options{DefaultModel: "m", NativeTools: false})
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	if _, has := out.Payload["functions"]; has {
		t.Fatalf("functions must be omitted when native tools are disabled")
	}
}

var _ = openai.Tool{}
