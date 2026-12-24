package openai

import "strings"

// Supported public model identifiers.
const (
	ModelGigaChat35Ultra = "gigachat-3.5-ultra"
	ModelGigaChat4       = "gigachat-4"

	// WireGigaChatModel is the upstream GigaChat model serving reasoning turns.
	WireGigaChatModel = "GigaChat-3.5-Ultra-Reasoning"
)

// SupportedModels returns the models exposed by GigaFree.
func SupportedModels(created int64) []Model {
	if created <= 0 {
		created = 1700000000
	}
	return []Model{
		{ID: ModelGigaChat35Ultra, Object: "model", Created: created, OwnedBy: "gigafree"},
		{ID: ModelGigaChat4, Object: "model", Created: created, OwnedBy: "gigafree"},
	}
}

// aliases maps variations to canonical public names.
var aliases = map[string]string{
	"gigachat-3.5-ultra":           ModelGigaChat35Ultra,
	"gigachat3.5-ultra":            ModelGigaChat35Ultra,
	"gigachat-ultra":               ModelGigaChat35Ultra,
	"gigachat-3.5-ultra-reasoning": ModelGigaChat35Ultra,
	"gigachat-3.5-reasoning":       ModelGigaChat35Ultra,

	"gigachat-4":           ModelGigaChat4,
	"gigachat4":            ModelGigaChat4,
	"gigachat-4-moa":       ModelGigaChat4,
	"gigachat-moa":         ModelGigaChat4,
	"gigachat-4-reasoning": ModelGigaChat4,
}

// CanonicalModel normalizes a requested model name into either
// "gigachat-3.5-ultra" or "gigachat-4". If empty, defaultModel is used.
// If the model is not supported, it returns an empty string.
func CanonicalModel(name, defaultModel string) string {
	clean := strings.ToLower(strings.TrimSpace(name))
	if clean == "" {
		clean = strings.ToLower(strings.TrimSpace(defaultModel))
	}
	if canon, ok := aliases[clean]; ok {
		return canon
	}
	return ""
}

// WireModel returns the upstream GigaChat model ID for the given canonical name.
// Both models route to GigaChat-3.5-Ultra-Reasoning on the gateway.
func WireModel(canonical string) string {
	clean := strings.ToLower(strings.TrimSpace(canonical))
	switch clean {
	case ModelGigaChat35Ultra, ModelGigaChat4:
		return WireGigaChatModel
	}
	if _, ok := aliases[clean]; ok {
		return WireGigaChatModel
	}
	return ""
}

// IsSupportedModel reports whether name is one of the supported models.
func IsSupportedModel(name, defaultModel string) bool {
	return CanonicalModel(name, defaultModel) != ""
}
