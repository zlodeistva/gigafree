package openai

import "strings"

// Supported public model identifiers.
const (
	ModelGigaChat35Ultra  = "gigachat-3.5-ultra"
	ModelGigaChat4        = "gigachat-4"
	ModelDeepSeekV41Flash = "deepseek-v4.1-flash"

	// WireGigaChat4Model is the upstream model the 2026-12-22 desktop app sends
	// when the user selects "GigaChat 4" (displayed as "GigaChat 4" in its
	// catalog, release_date 2026-11-26, efforts high/low).
	WireGigaChat4Model = "GigaChat-4-Reasoning"
	// WireGigaChat35UltraModel is the "GigaChat 3.5 Ultra" reasoning model.
	WireGigaChat35UltraModel = "GigaChat-3.5-Ultra-Reasoning"
	// WireGigaChatModel is kept for compatibility with older callers.
	WireGigaChatModel         = WireGigaChat35UltraModel
	WireDeepSeekV41FlashModel = ModelDeepSeekV41Flash
)

// SupportedModels returns the models exposed by GigaFree.
func SupportedModels(created int64) []Model {
	if created <= 0 {
		created = 1700000000
	}
	return []Model{
		{ID: ModelGigaChat35Ultra, Object: "model", Created: created, OwnedBy: "gigafree"},
		{ID: ModelGigaChat4, Object: "model", Created: created, OwnedBy: "gigafree"},
		{ID: ModelDeepSeekV41Flash, Object: "model", Created: created, OwnedBy: "gigafree"},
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

	"deepseek-v4.1-flash":          ModelDeepSeekV41Flash,
	"deepseek/deepseek-v4.1-flash": ModelDeepSeekV41Flash,
}

// CanonicalModel normalizes a requested model name into a supported
// public model ID. If empty, defaultModel is used. If the model is not
// supported, it returns an empty string.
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

// WireModel returns the upstream model ID for the given canonical name.
// gigachat-4 routes to GigaChat-4-Reasoning (the app's "GigaChat 4"), while
// gigachat-3.5-ultra routes to GigaChat-3.5-Ultra-Reasoning (the app's
// "GigaChat 3.5 Ultra"). Aliases inherit the model of their canonical name.
func WireModel(canonical string) string {
	switch CanonicalModel(canonical, "") {
	case ModelGigaChat4:
		return WireGigaChat4Model
	case ModelGigaChat35Ultra:
		return WireGigaChat35UltraModel
	case ModelDeepSeekV41Flash:
		return WireDeepSeekV41FlashModel
	}
	return ""
}

// IsSupportedModel reports whether name is one of the supported models.
func IsSupportedModel(name, defaultModel string) bool {
	return CanonicalModel(name, defaultModel) != ""
}
