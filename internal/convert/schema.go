package convert

import (
	"encoding/json"
	"regexp"
	"strings"
)

// GigaChat's function schema support is narrower than OpenAI's. MultiTool
// strips metadata keywords, drops unsupported `format` values, and refuses
// regular expressions it knows GigaChat cannot compile (see OBJECT_KEYWORDS,
// STRING_KEYWORDS, NUMBER_KEYWORDS, META_KEYS, ALLOWED_FORMATS,
// UNSUPPORTED_REGEX in node-BYLY-YBw.js). The same filters are applied here so
// a schema that works with MultiTool works with GigaProxy.

var (
	metaKeys = map[string]bool{
		"$schema": true, "$id": true, "$comment": true,
		"$defs": true, "definitions": true,
	}

	allowedFormats = map[string]bool{
		"date": true, "date-time": true, "time": true,
	}

	// These mirror /\(\?(?!:)|\\[0-9]|\\k<|\\G|[*+?}]\+/ from
	// node-BYLY-YBw.js. Go's regexp engine has no lookahead, so the `(?`
	// branch is finished by hand in hasUnsupportedRegex.
	lookaheadStart  = regexp.MustCompile(`\(\?`)
	backrefDigit    = regexp.MustCompile(`\\[0-9]`)
	namedBackref    = regexp.MustCompile(`\\k<`)
	unsupportedG    = regexp.MustCompile(`\\G`)
	possessiveQuant = regexp.MustCompile(`[*+?}][+]`)
)

// hasUnsupportedRegex reports whether pattern uses syntax GigaChat cannot
// compile.
func hasUnsupportedRegex(pattern string) bool {
	for _, loc := range lookaheadStart.FindAllStringIndex(pattern, -1) {
		next := loc[1]
		if next >= len(pattern) || pattern[next] != ':' {
			return true
		}
	}
	return backrefDigit.MatchString(pattern) ||
		namedBackref.MatchString(pattern) ||
		unsupportedG.MatchString(pattern) ||
		possessiveQuant.MatchString(pattern)
}

// cleanSchema normalises a JSON Schema for GigaChat's function parameters.
func cleanSchema(raw json.RawMessage) interface{} {
	if len(raw) == 0 {
		return map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
	}
	var v interface{}
	if err := json.Unmarshal(raw, &v); err != nil {
		return map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
	}
	cleaned := cleanValue(v)
	if m, ok := cleaned.(map[string]interface{}); ok {
		if _, has := m["type"]; !has {
			m["type"] = "object"
		}
		if m["type"] == "object" {
			if _, has := m["properties"]; !has {
				m["properties"] = map[string]interface{}{}
			}
		}
		return m
	}
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
}

func cleanValue(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(t))
		for k, val := range t {
			if metaKeys[k] {
				continue
			}
			if k == "format" {
				if s, ok := val.(string); ok && !allowedFormats[s] {
					continue
				}
			}
			if k == "pattern" {
				if s, ok := val.(string); ok && hasUnsupportedRegex(s) {
					continue
				}
			}
			out[k] = cleanValue(val)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(t))
		for i, val := range t {
			out[i] = cleanValue(val)
		}
		return out
	default:
		return v
	}
}

// stripInlineDataURLs removes inline base64 blobs that are not routed as
// attachments, matching MultiTool's stripInlineImagePayloads.
func stripInlineDataURLs(s string) string {
	if !strings.Contains(s, "data:") {
		return s
	}
	return bareDataURL.ReplaceAllString(s, "[inline media omitted]")
}

var bareDataURL = regexp.MustCompile(`data:[a-zA-Z0-9.+-]+/[a-zA-Z0-9.+-]+;base64,[A-Za-z0-9+/=]{200,}`)
