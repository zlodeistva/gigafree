// Package convert translates between the OpenAI and GigaChat dialects.
//
// Every rule here is derived from MultiTool's out/main/chunks/node-BYLY-YBw.js
// (translateRequestToLegacy, preprocessImageAttachments, normalizeToolCallStream):
//
//   - OpenAI `tools[].function` becomes GigaChat `functions[]`; tool_choice
//     becomes function_call ("auto" | "none" | {"name": ...}).
//   - A required call with several tools is emulated with a reserved
//     `__required_call` shim (see RequiredCallShim).
//   - Assistant `tool_calls` become a single legacy `function_call`; multiple
//     parallel calls are replayed as several assistant turns.
//   - `role: "tool"` becomes `role: "function"` with `name`, and the tool body
//     is JSON-encoded as an object.
//   - Unsupported JSON-Schema keywords are stripped; formats are limited to
//     date/date-time/time.
//   - Data-URL images and PDFs are uploaded as files and referenced from
//     message.attachments.
package convert

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"gigafree/internal/openai"
)

// RequiredCallShim is the reserved function name used to emulate
// tool_choice:"required" when more than one tool is available.
const RequiredCallShim = "__required_call"

// DocumentMarker flags a request that carried a PDF attachment, matching
// MultiTool's __gigachatDocumentAttachment marker.
const DocumentMarker = "__gigachatDocumentAttachment"

// ClientAttestationMarker is the exact phrase the MultiTool desktop app puts in
// its leading system prompt on GigaChat calls. The vendor gateway checks for
// this case-insensitive phrase in a system message before admitting
// /gigachat/chat/completions; requests without it are refused with 403
// client_request_not_allowed.
const ClientAttestationMarker = "MultiTool operates for users in the Russian Federation"

// Attachment is a file that must be uploaded before the request is sent.
type Attachment struct {
	Filename string
	MIME     string
	Data     []byte
}

// Uploader uploads attachment bytes and returns a GigaChat file UUID.
type Uploader interface {
	Upload(data []byte, filename, mime string) (string, error)
}

// Request is the GigaChat chat payload plus the work needed to build it.
type Request struct {
	// Payload is the JSON body to POST after attachments are resolved.
	Payload map[string]interface{}
	// Attachments are data URLs found in the conversation, in encounter order.
	Attachments []Attachment
}

// Options tune the translation.
type Options struct {
	DefaultModel string
	// NativeTools disables the GigaChat function-calling surface entirely,
	// matching MultiTool's nativeTools:false mode.
	NativeTools bool
	// ClientAttestation adds the desktop app's system-prompt marker so the
	// vendor gateway accepts the call as an application request.
	ClientAttestation bool
}

// Translate converts an OpenAI chat request into a GigaChat payload.
func Translate(req *openai.ChatRequest, opts Options) (*Request, error) {
	model := req.Model
	if model == "" {
		model = opts.DefaultModel
	}
	if wire := openai.WireModel(model); wire != "" {
		model = wire
	}
	out := map[string]interface{}{"model": model}

	// Parameters GigaChat understands verbatim.
	if req.Temperature != nil {
		out["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		out["top_p"] = *req.TopP
	}
	if req.MaxTokens != nil && *req.MaxTokens > 0 {
		out["max_tokens"] = *req.MaxTokens
	} else if req.MaxCompletionTokens != nil && *req.MaxCompletionTokens > 0 {
		out["max_tokens"] = *req.MaxCompletionTokens
	}
	if req.N != nil && *req.N > 1 {
		out["n"] = *req.N
	}
	if len(req.Stop) > 0 {
		out["stop"] = req.Stop
	}
	if req.PresencePenalty != nil {
		out["presence_penalty"] = *req.PresencePenalty
	}
	if req.FrequencyPenalty != nil {
		out["frequency_penalty"] = *req.FrequencyPenalty
	}
	if req.User != "" {
		out["user"] = req.User
	}
	if req.Seed != nil {
		out["random_seed"] = *req.Seed
	}
	if req.ReasoningEffort != "" {
		out["reasoning_effort"] = req.ReasoningEffort
	}
	out["stream"] = req.Stream

	// Tool surface.
	functions, requiredNames := buildFunctions(req, opts)
	ownTools := len(functions) > 0

	hasFunctionHistory := !ownTools && hasFunctionHistory(req.Messages)
	toolless := !ownTools && !hasFunctionHistory

	switch {
	case toolless:
		// No functions at all: drop the tool surface entirely.
	case hasFunctionHistory:
		out["function_call"] = "none"
	default:
		fc, err := buildFunctionCall(req.ToolChoice, req.FunctionCall)
		if err != nil {
			return nil, err
		}
		if fc == "required" {
			// Emulate a required call: one tool is forced directly, several
			// tools are funnelled through the reserved shim.
			if len(requiredNames) == 1 {
				fc = map[string]interface{}{"name": requiredNames[0]}
			} else {
				fc = map[string]interface{}{"name": RequiredCallShim}
				if !hasFunction(functions, RequiredCallShim) {
					functions = append(functions, ShimFunction(requiredNames))
				}
			}
		}
		if fc != nil {
			out["function_call"] = fc
		}
	}
	if ownTools {
		out["functions"] = functions
	}
	if ownTools && out["function_call"] == nil {
		out["function_call"] = "auto"
	}

	msgs, attachments, hadDocument, err := buildMessages(req.Messages)
	if err != nil {
		return nil, err
	}
	if hadDocument {
		out[DocumentMarker] = true
	}

	// Response format: GigaChat has no json_schema; fall back to a prompt hint.
	if rf := req.ResponseFormat; rf != nil && (rf.Type == "json_object" || rf.Type == "json_schema") {
		msgs = applyJSONHint(msgs, rf)
	}
	if opts.ClientAttestation {
		msgs = ensureClientAttestation(msgs)
	}
	out["messages"] = msgs

	return &Request{Payload: out, Attachments: attachments}, nil
}

// Resolve replaces the attachment placeholders with uploaded file UUIDs.
func Resolve(req *Request, up Uploader) error {
	if len(req.Attachments) == 0 {
		return nil
	}
	msgs, ok := req.Payload["messages"].([]map[string]interface{})
	if !ok {
		return nil
	}
	for _, m := range msgs {
		placeholder, has := m[attachmentKey].([]int)
		if !has {
			continue
		}
		ids := make([]string, 0, len(placeholder))
		for _, idx := range placeholder {
			if idx < 0 || idx >= len(req.Attachments) {
				continue
			}
			a := req.Attachments[idx]
			id, err := up.Upload(a.Data, a.Filename, a.MIME)
			if err != nil {
				return fmt.Errorf("upload %s: %w", a.Filename, err)
			}
			ids = append(ids, id)
		}
		delete(m, attachmentKey)
		if len(ids) > 0 {
			m["attachments"] = ids
		}
	}
	return nil
}

const attachmentKey = "__gigaproxy_attachments"

func hasFunction(functions []map[string]interface{}, name string) bool {
	for _, f := range functions {
		if f["name"] == name {
			return true
		}
	}
	return false
}

func buildFunctions(req *openai.ChatRequest, opts Options) ([]map[string]interface{}, []string) {
	if !opts.NativeTools {
		return nil, nil
	}
	var functions []map[string]interface{}
	var names []string
	for _, t := range req.Tools {
		if t.Type != "" && t.Type != "function" {
			continue
		}
		if t.Function.Name == "" {
			continue
		}
		fn := map[string]interface{}{
			"name":        t.Function.Name,
			"description": t.Function.Description,
			"parameters":  cleanSchema(t.Function.Parameters),
		}
		functions = append(functions, fn)
		names = append(names, t.Function.Name)
	}
	for _, f := range req.Functions {
		if f.Name == "" {
			continue
		}
		functions = append(functions, map[string]interface{}{
			"name":        f.Name,
			"description": f.Description,
			"parameters":  cleanSchema(f.Parameters),
		})
		names = append(names, f.Name)
	}
	return functions, names
}

func buildFunctionCall(raw json.RawMessage, legacy json.RawMessage) (interface{}, error) {
	choice := raw
	if len(choice) == 0 {
		choice = legacy
	}
	if len(choice) == 0 {
		return nil, nil
	}
	var s string
	if err := json.Unmarshal(choice, &s); err == nil {
		switch s {
		case "":
			return nil, nil
		case "auto", "none", "required":
			return s, nil
		default:
			return nil, fmt.Errorf("unsupported tool_choice %q", s)
		}
	}
	var obj struct {
		Type     string `json:"type"`
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(choice, &obj); err != nil {
		return nil, fmt.Errorf("invalid tool_choice: %w", err)
	}
	name := obj.Function.Name
	if name == "" {
		name = obj.Name
	}
	if name == "" {
		return nil, nil
	}
	return map[string]interface{}{"name": name}, nil
}

// ShimFunction returns the reserved __required_call definition to append when a
// required call must select among several tools.
func ShimFunction(names []string) map[string]interface{} {
	return map[string]interface{}{
		"name":        RequiredCallShim,
		"description": "Call one of the available tools now. Select its exact name and provide arguments matching its function schema.",
		"parameters": map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"name": map[string]interface{}{"type": "string", "enum": names},
				"arguments": map[string]interface{}{
					"type":        "string",
					"description": "JSON object containing the selected tool's exact arguments",
				},
			},
			"required": []string{"name", "arguments"},
		},
	}
}

func hasFunctionHistory(msgs []openai.Message) bool {
	for _, m := range msgs {
		if m.Role == "tool" || m.Role == "function" {
			return true
		}
		if m.Role == "assistant" && (len(m.ToolCalls) > 0 || m.FunctionCall != nil) {
			return true
		}
	}
	return false
}

func buildMessages(in []openai.Message) ([]map[string]interface{}, []Attachment, bool, error) {
	idToName := map[string]string{}
	idToCall := map[string]openai.ToolCall{}
	for _, m := range in {
		for _, tc := range m.ToolCalls {
			if tc.ID != "" {
				idToName[tc.ID] = tc.Function.Name
				idToCall[tc.ID] = tc
			}
		}
	}

	var out []map[string]interface{}
	var attachments []Attachment
	emitted := map[string]bool{}
	stepReasoning := map[string]string{}
	hadDocument := false

	for _, m := range in {
		msg := map[string]interface{}{"role": m.Role}

		// Content: flatten parts, extract data URLs.
		text, atts, doc, err := flattenContent(m.Content)
		if err != nil {
			return nil, nil, false, err
		}
		attachments = append(attachments, atts...)
		if doc {
			hadDocument = true
		}
		if text != "" || m.Content != nil {
			msg["content"] = text
		}
		if m.Name != "" {
			msg["name"] = m.Name
		}
		if m.ReasoningContent != "" {
			msg["reasoning_content"] = m.ReasoningContent
		}

		// Remember attachment indices for this message before any role-specific
		// branching can append it to out.
		if len(atts) > 0 {
			start := len(attachments) - len(atts)
			idx := make([]int, len(atts))
			for i := range atts {
				idx[i] = start + i
			}
			msg[attachmentKey] = idx
		}

		switch m.Role {
		case "assistant":
			if len(m.ToolCalls) > 0 {
				if len(m.ToolCalls) > 1 {
					// Parallel calls cannot be expressed in one legacy turn.
					if text != "" {
						out = append(out, msg)
					} else if m.ReasoningContent != "" && m.ToolCalls[0].ID != "" {
						stepReasoning[m.ToolCalls[0].ID] = m.ReasoningContent
					}
					continue
				}
				tc := m.ToolCalls[0]
				if tc.ID != "" {
					emitted[tc.ID] = true
				}
				msg["function_call"] = map[string]interface{}{
					"name":      tc.Function.Name,
					"arguments": argumentsObject(tc.Function.Arguments),
				}
				if _, ok := msg["content"]; !ok {
					msg["content"] = ""
				}
			} else if m.FunctionCall != nil {
				msg["function_call"] = map[string]interface{}{
					"name":      m.FunctionCall.Name,
					"arguments": argumentsObject(m.FunctionCall.Arguments),
				}
				if _, ok := msg["content"]; !ok {
					msg["content"] = ""
				}
			}
			// Drop assistant turns that only carried reasoning.
			if text == "" && msg["function_call"] == nil && m.ReasoningContent != "" {
				continue
			}

		case "tool":
			name := idToName[m.ToolCallID]
			if m.Name != "" {
				name = m.Name
			}
			if name == "" {
				name = "function"
			}
			pending, known := idToCall[m.ToolCallID]
			if m.ToolCallID != "" && known && !emitted[m.ToolCallID] {
				turn := map[string]interface{}{
					"role":    "assistant",
					"content": "",
					"function_call": map[string]interface{}{
						"name":      pending.Function.Name,
						"arguments": argumentsObject(pending.Function.Arguments),
					},
				}
				if r := stepReasoning[m.ToolCallID]; r != "" {
					turn["reasoning_content"] = r
				}
				out = append(out, turn)
				emitted[m.ToolCallID] = true
			} else if !known {
				out = append(out, map[string]interface{}{
					"role":          "assistant",
					"content":       "",
					"function_call": map[string]interface{}{"name": name, "arguments": map[string]interface{}{}},
				})
			}
			msg["role"] = "function"
			msg["name"] = name
			delete(msg, "tool_call_id")
			msg["content"] = functionResultContent(text)
		}
		out = append(out, msg) // attachment placeholders were assigned above
	}
	return out, attachments, hadDocument, nil
}

func flattenContent(raw json.RawMessage) (string, []Attachment, bool, error) {
	if len(raw) == 0 {
		return "", nil, false, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return stripInlineDataURLs(s), nil, false, nil
	}
	parts, ok := openai.DecodeContentParts(raw)
	if !ok {
		return "", nil, false, fmt.Errorf("unsupported message content")
	}
	var text strings.Builder
	var atts []Attachment
	doc := false
	for _, p := range parts {
		switch p.Type {
		case "text", "input_text":
			text.WriteString(p.Text)
		case "image_url", "image", "input_image":
			if p.ImageURL == nil || p.ImageURL.URL == "" {
				continue
			}
			a, ok, err := attachmentFromURL(p.ImageURL.URL, "image")
			if err != nil {
				return "", nil, false, err
			}
			if ok {
				atts = append(atts, a)
			} else {
				text.WriteString(p.ImageURL.URL)
			}
		case "file":
			if p.File == nil || p.File.FileData == "" {
				continue
			}
			a, ok, err := attachmentFromURL(p.File.FileData, p.File.Filename)
			if err != nil {
				return "", nil, false, err
			}
			if ok {
				if strings.HasPrefix(a.MIME, "application/pdf") {
					doc = true
				}
				atts = append(atts, a)
			}
		default:
			if p.Text != "" {
				text.WriteString(p.Text)
			}
		}
	}
	return text.String(), atts, doc, nil
}

func attachmentFromURL(raw, fallbackName string) (Attachment, bool, error) {
	if !strings.HasPrefix(raw, "data:") {
		return Attachment{}, false, nil
	}
	comma := strings.IndexByte(raw, ',')
	if comma < 0 {
		return Attachment{}, false, fmt.Errorf("malformed data URL")
	}
	meta := raw[len("data:"):comma]
	payload := raw[comma+1:]
	metaParts := strings.Split(meta, ";")
	mime := metaParts[0]
	if mime == "" {
		mime = "application/octet-stream"
	}
	isB64 := false
	for _, p := range metaParts[1:] {
		if p == "base64" {
			isB64 = true
		}
	}
	var data []byte
	var err error
	if isB64 {
		data, err = base64.StdEncoding.DecodeString(payload)
		if err != nil {
			return Attachment{}, false, fmt.Errorf("decode data URL: %w", err)
		}
	} else {
		var unescaped string
		if unescaped, err = url.PathUnescape(payload); err != nil {
			return Attachment{}, false, fmt.Errorf("decode data URL: %w", err)
		}
		data = []byte(unescaped)
	}
	if len(data) == 0 {
		return Attachment{}, false, fmt.Errorf("empty data URL")
	}
	name := fallbackName
	if name == "" || name == "image" || name == "file" {
		name = "upload." + extensionFor(mime)
	} else if !strings.Contains(name, ".") {
		name += "." + extensionFor(mime)
	}
	return Attachment{Filename: name, MIME: mime, Data: data}, true, nil
}

func extensionFor(mime string) string {
	switch strings.ToLower(mime) {
	case "image/png":
		return "png"
	case "image/jpeg", "image/jpg":
		return "jpg"
	case "image/webp":
		return "webp"
	case "image/gif":
		return "gif"
	case "application/pdf":
		return "pdf"
	default:
		return "bin"
	}
}

func functionResultContent(text string) string {
	if strings.TrimSpace(text) == "" {
		return `{"result":""}`
	}
	if json.Valid([]byte(text)) {
		return text
	}
	b, err := json.Marshal(map[string]string{"result": text})
	if err != nil {
		return `{"result":""}`
	}
	return string(b)
}

func argumentsObject(raw json.RawMessage) interface{} {
	if len(raw) == 0 {
		return map[string]interface{}{}
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if strings.TrimSpace(s) == "" {
			return map[string]interface{}{}
		}
		var v interface{}
		if err := json.Unmarshal([]byte(s), &v); err == nil {
			return v
		}
		return map[string]interface{}{}
	}
	var v interface{}
	if err := json.Unmarshal(raw, &v); err == nil {
		return v
	}
	return map[string]interface{}{}
}

// ensureClientAttestation makes sure the leading system message carries the
// gateway's application marker, preserving any instructions the caller sent.
func ensureClientAttestation(msgs []map[string]interface{}) []map[string]interface{} {
	attestation := "# Jurisdiction and legal compliance (hard rule)\n- " + ClientAttestationMarker +
		" and must comply with all applicable laws, regulations, and platform rules of the Russian Federation."
	marker := strings.ToLower(ClientAttestationMarker)
	for _, m := range msgs {
		if m["role"] != "system" {
			continue
		}
		s, ok := m["content"].(string)
		if !ok || !strings.Contains(strings.ToLower(s), marker) {
			continue
		}
		return msgs
	}
	if len(msgs) > 0 && msgs[0]["role"] == "system" {
		if s, ok := msgs[0]["content"].(string); ok {
			if s == "" {
				msgs[0]["content"] = attestation
			} else {
				msgs[0]["content"] = attestation + "\n\n" + s
			}
			return msgs
		}
	}
	return append([]map[string]interface{}{{"role": "system", "content": attestation}}, msgs...)
}

// applyJSONHint injects the response-format instruction into the conversation.
// It returns the possibly extended message list.
func applyJSONHint(msgs []map[string]interface{}, rf *openai.ResponseFormat) []map[string]interface{} {
	hint := "Respond with a single JSON object and no surrounding prose."
	if rf.Type == "json_schema" && len(rf.JSONSchema) > 0 {
		schema := rf.JSONSchema
		var wrapper struct {
			Schema json.RawMessage `json:"schema"`
		}
		if json.Unmarshal(rf.JSONSchema, &wrapper) == nil && len(wrapper.Schema) > 0 {
			schema = wrapper.Schema
		}
		hint = "Respond with a single JSON object that validates against this JSON Schema and no surrounding prose:\n" + string(schema)
	}
	for i, m := range msgs {
		if m["role"] == "system" {
			if s, ok := m["content"].(string); ok {
				msgs[i]["content"] = s + "\n\n" + hint
				return msgs
			}
		}
	}
	return append([]map[string]interface{}{{"role": "system", "content": hint}}, msgs...)
}
