package openai

import "testing"

func TestCatalogModels(t *testing.T) {
	tests := []struct {
		input    string
		def      string
		expected string
		wire     string
	}{
		{"gigachat-3.5-ultra", "", ModelGigaChat35Ultra, WireGigaChat35UltraModel},
		{"gigachat-ultra", "", ModelGigaChat35Ultra, WireGigaChat35UltraModel},
		{"gigachat3.5-ultra", "", ModelGigaChat35Ultra, WireGigaChat35UltraModel},
		{"gigachat-4", "", ModelGigaChat4, WireGigaChat4Model},
		{"GigaChat-4", "", ModelGigaChat4, WireGigaChat4Model},
		{"gigachat4", "", ModelGigaChat4, WireGigaChat4Model},
		{"gigachat-4-moa", "", ModelGigaChat4, WireGigaChat4Model},
		{"", "gigachat-4", ModelGigaChat4, WireGigaChat4Model},
		{"", "gigachat-3.5-ultra", ModelGigaChat35Ultra, WireGigaChat35UltraModel},
		{"deepseek-v4.1-flash", "", ModelDeepSeekV41Flash, WireDeepSeekV41FlashModel},
		{"DeepSeek-V4.1-Flash", "", ModelDeepSeekV41Flash, WireDeepSeekV41FlashModel},
		{"deepseek/deepseek-v4.1-flash", "", ModelDeepSeekV41Flash, WireDeepSeekV41FlashModel},
		{"deepseek", "", "", ""},
		{"gpt-4", "", "", ""},
		{"gigachat-3.5", "", "", ""},
		{"GigaChat-Pro", "", "", ""},
	}

	for _, tc := range tests {
		canon := CanonicalModel(tc.input, tc.def)
		if canon != tc.expected {
			t.Errorf("CanonicalModel(%q, %q) = %q, want %q", tc.input, tc.def, canon, tc.expected)
		}
		if tc.expected != "" {
			wire := WireModel(canon)
			if wire != tc.wire {
				t.Errorf("WireModel(%q) = %q, want %q", canon, wire, tc.wire)
			}
		}
	}
}

func TestSupportedModelsList(t *testing.T) {
	models := SupportedModels(1234567890)
	if len(models) != 3 {
		t.Fatalf("expected 3 models, got %d", len(models))
	}
	if models[0].ID != ModelGigaChat35Ultra || models[1].ID != ModelGigaChat4 || models[2].ID != ModelDeepSeekV41Flash {
		t.Fatalf("unexpected models: %#v", models)
	}
}
