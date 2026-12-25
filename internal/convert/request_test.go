package convert

import (
	"encoding/json"
	"strings"
	"testing"

	"gigafree/internal/openai"
)

func mustRequest(t *testing.T, raw string) *openai.ChatRequest {
	t.Helper()
	var req openai.ChatRequest
	if err := json.Unmarshal([]byte(raw), &req); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	return &req
}

func TestTranslateToolsBecomeFunctions(t *testing.T) {
	req := mustRequest(t, `{
		"model": "GigaChat-3.5-432B-A28B",
		"messages": [{"role":"user","content":"weather?"}],
		"tools": [{
			"type":"function",
			"function":{
				"name":"get_weather",
				"description":"Get weather",
				"parameters":{"type":"object","properties":{"city":{"type":"string","format":"city"}},"required":["city"]}
			}
		}]
	}`)

	out, err := Translate(req, Options{DefaultModel: "fallback", NativeTools: true})
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	if out.Payload["tools"] != nil {
		t.Fatalf("OpenAI tools must not be forwarded verbatim")
	}
	fns, ok := out.Payload["functions"].([]map[string]interface{})
	if !ok || len(fns) != 1 {
		t.Fatalf("expected one function, got %#v", out.Payload["functions"])
	}
	if fns[0]["name"] != "get_weather" {
		t.Fatalf("unexpected function name %v", fns[0]["name"])
	}
	params := fns[0]["parameters"].(map[string]interface{})
	props := params["properties"].(map[string]interface{})
	city := props["city"].(map[string]interface{})
	if _, has := city["format"]; has {
		t.Fatalf("unsupported format keyword must be stripped: %#v", city)
	}
	if out.Payload["function_call"] != "auto" {
		t.Fatalf("function_call must default to auto, got %#v", out.Payload["function_call"])
	}
}

func TestTranslateToolChoiceRequiredWithManyToolsUsesShim(t *testing.T) {
	req := mustRequest(t, `{
		"messages":[{"role":"user","content":"x"}],
		"tool_choice":"required",
		"tools":[
			{"type":"function","function":{"name":"a","parameters":{"type":"object"}}},
			{"type":"function","function":{"name":"b","parameters":{"type":"object"}}}
		]
	}`)
	out, err := Translate(req, Options{DefaultModel: "m", NativeTools: true})
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	fc := out.Payload["function_call"].(map[string]interface{})
	if fc["name"] != RequiredCallShim {
		t.Fatalf("expected shim, got %#v", fc)
	}
	fns := out.Payload["functions"].([]map[string]interface{})
	if !hasFunction(fns, RequiredCallShim) {
		t.Fatalf("shim function must be appended to functions")
	}
}

func TestTranslateToolChoiceRequiredWithOneTool(t *testing.T) {
	req := mustRequest(t, `{
		"messages":[{"role":"user","content":"x"}],
		"tool_choice":"required",
		"tools":[{"type":"function","function":{"name":"only","parameters":{"type":"object"}}}]
	}`)
	out, err := Translate(req, Options{DefaultModel: "m", NativeTools: true})
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	fc := out.Payload["function_call"].(map[string]interface{})
	if fc["name"] != "only" {
		t.Fatalf("expected direct tool call, got %#v", fc)
	}
}

func TestTranslateToolHistoryBecomesLegacyTurns(t *testing.T) {
	req := mustRequest(t, `{
		"messages":[
			{"role":"user","content":"weather in Paris?"},
			{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"Paris\"}"}}]},
			{"role":"tool","tool_call_id":"call_1","content":"{\"temp\":21}"}
		]
	}`)
	out, err := Translate(req, Options{DefaultModel: "m", NativeTools: true})
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	msgs := out.Payload["messages"].([]map[string]interface{})
	if len(msgs) != 3 {
		t.Fatalf("expected 3 messages, got %d: %#v", len(msgs), msgs)
	}
	assistant := msgs[1]
	fc, ok := assistant["function_call"].(map[string]interface{})
	if !ok {
		t.Fatalf("assistant turn must carry function_call: %#v", assistant)
	}
	if fc["name"] != "get_weather" {
		t.Fatalf("unexpected name %v", fc["name"])
	}
	args, ok := fc["arguments"].(map[string]interface{})
	if !ok || args["city"] != "Paris" {
		t.Fatalf("arguments must be an object, got %#v", fc["arguments"])
	}
	tool := msgs[2]
	if tool["role"] != "function" || tool["name"] != "get_weather" {
		t.Fatalf("tool message must become function role: %#v", tool)
	}
	if tool["content"] != `{"temp":21}` {
		t.Fatalf("valid JSON tool output must pass through, got %v", tool["content"])
	}
	if _, has := tool["tool_call_id"]; has {
		t.Fatalf("tool_call_id must be removed")
	}
}

func TestTranslateToolResultWrapsPlainText(t *testing.T) {
	req := mustRequest(t, `{
		"messages":[
			{"role":"assistant","tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{}"}}]},
			{"role":"tool","tool_call_id":"c1","content":"sunny, 21C"}
		]
	}`)
	out, err := Translate(req, Options{DefaultModel: "m", NativeTools: true})
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	msgs := out.Payload["messages"].([]map[string]interface{})
	last := msgs[len(msgs)-1]
	var wrapped map[string]string
	if err := json.Unmarshal([]byte(last["content"].(string)), &wrapped); err != nil {
		t.Fatalf("tool content must be a JSON object: %v", err)
	}
	if wrapped["result"] != "sunny, 21C" {
		t.Fatalf("unexpected wrapped result %#v", wrapped)
	}
}

func TestTranslateDataURLImageBecomesAttachment(t *testing.T) {
	req := mustRequest(t, `{
		"messages":[{"role":"user","content":[
			{"type":"text","text":"what is this?"},
			{"type":"image_url","image_url":{"url":"data:image/png;base64,iVBORw0KGgo="}}
		]}]
	}`)
	out, err := Translate(req, Options{DefaultModel: "m", NativeTools: true})
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	if len(out.Attachments) != 1 {
		t.Fatalf("expected one attachment, got %d", len(out.Attachments))
	}
	a := out.Attachments[0]
	if a.MIME != "image/png" || !strings.HasSuffix(a.Filename, ".png") || len(a.Data) == 0 {
		t.Fatalf("unexpected attachment %#v", a)
	}
	msgs := out.Payload["messages"].([]map[string]interface{})
	if msgs[0]["content"] != "what is this?" {
		t.Fatalf("text must be flattened, got %v", msgs[0]["content"])
	}

	if err := Resolve(out, fakeUploader{}); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	ids, ok := msgs[0]["attachments"].([]string)
	if !ok || len(ids) != 1 || ids[0] != "file-1" {
		t.Fatalf("attachment ids not applied: %#v", msgs[0]["attachments"])
	}
	if _, has := msgs[0][attachmentKey]; has {
		t.Fatalf("internal placeholder must be removed")
	}
}

func TestTranslatePDFSetsDocumentMarker(t *testing.T) {
	req := mustRequest(t, `{
		"messages":[{"role":"user","content":[
			{"type":"file","file":{"filename":"doc.pdf","file_data":"data:application/pdf;base64,JVBERi0xLjQK"}}
		]}]
	}`)
	out, err := Translate(req, Options{DefaultModel: "m", NativeTools: true})
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	if out.Payload[DocumentMarker] != true {
		t.Fatalf("document marker missing: %#v", out.Payload[DocumentMarker])
	}
	if len(out.Attachments) != 1 || out.Attachments[0].MIME != "application/pdf" {
		t.Fatalf("unexpected attachments %#v", out.Attachments)
	}
}

func TestTranslateParallelToolCallsKeepAssistantAttachments(t *testing.T) {
	req := mustRequest(t, `{
		"messages":[
			{"role":"user","content":"hi"},
			{"role":"assistant","content":[
				{"type":"text","text":"looking"},
				{"type":"image_url","image_url":{"url":"data:image/png;base64,iVBORw0KGgo="}}
			],"tool_calls":[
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
	if len(out.Attachments) != 1 {
		t.Fatalf("expected one attachment, got %d", len(out.Attachments))
	}
	msgs := out.Payload["messages"].([]map[string]interface{})
	assistant := msgs[1]
	idx, ok := assistant[attachmentKey].([]int)
	if !ok || len(idx) != 1 || idx[0] != 0 {
		t.Fatalf("assistant attachment placeholder missing: %#v", assistant)
	}
	if err := Resolve(out, fakeUploader{}); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	ids, ok := assistant["attachments"].([]string)
	if !ok || len(ids) != 1 || ids[0] != "file-1" {
		t.Fatalf("assistant attachment ids missing: %#v", assistant["attachments"])
	}
}

func TestAttachmentFromURLPreservesPlusInPlainDataURL(t *testing.T) {
	a, ok, err := attachmentFromURL("data:text/plain,hello+world", "note.txt")
	if err != nil || !ok {
		t.Fatalf("attachment = %#v ok=%v err=%v", a, ok, err)
	}
	if string(a.Data) != "hello+world" {
		t.Fatalf("plus must stay literal, got %q", string(a.Data))
	}
}

func TestTranslateDropsToolSurfaceWithoutTools(t *testing.T) {
	req := mustRequest(t, `{
		"messages":[{"role":"user","content":"hi"}],
		"tool_choice":"auto"
	}`)
	out, err := Translate(req, Options{DefaultModel: "m", NativeTools: true})
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	if _, has := out.Payload["functions"]; has {
		t.Fatalf("functions must not be sent without tools")
	}
	if _, has := out.Payload["tool_choice"]; has {
		t.Fatalf("tool_choice must not be forwarded")
	}
}

type fakeUploader struct{ n int }

func (f fakeUploader) Upload(data []byte, filename, mime string) (string, error) {
	f.n++
	return "file-" + string(rune('0'+f.n)), nil
}
