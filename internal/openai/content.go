package openai

import (
	"encoding/json"
)

// TextContent decodes a message content value that may be a plain string, an
// array of content parts, or null, and flattens it to plain text.
func TextContent(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s, true
	}
	var parts []ContentPart
	if err := json.Unmarshal(raw, &parts); err == nil {
		out := ""
		for _, p := range parts {
			switch {
			case p.Text != "":
				out += p.Text
			case p.Type == "text" && p.Text == "":
				// keep empty text part as-is
			default:
				// Non-text parts are handled by the attachment pass.
			}
		}
		return out, true
	}
	return "", false
}

// DecodeContentParts decodes content as an array of parts when possible.
func DecodeContentParts(raw json.RawMessage) ([]ContentPart, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	var parts []ContentPart
	if err := json.Unmarshal(raw, &parts); err != nil {
		return nil, false
	}
	return parts, true
}

// EncodeString marshals s as a JSON string.
func EncodeString(s string) json.RawMessage {
	b, err := json.Marshal(s)
	if err != nil {
		return json.RawMessage(`""`)
	}
	return b
}

// NewError builds an OpenAI-shaped error body.
func NewError(message, typ, code string) ErrorResponse {
	return ErrorResponse{Error: ErrorBody{Message: message, Type: typ, Code: code}}
}
