package convert

import (
	"encoding/json"
	"strings"
	"testing"

	"gigafree/internal/openai"
)

func TestClientAttestationAdded(t *testing.T) {
	req := &openai.ChatRequest{
		Model:    "gigachat-4",
		Messages: []openai.Message{{Role: "user", Content: json.RawMessage(`"hi"`)}},
	}
	out, err := Translate(req, Options{DefaultModel: "GigaChat-4-Reasoning", ClientAttestation: true})
	if err != nil {
		t.Fatal(err)
	}
	msgs, ok := out.Payload["messages"].([]map[string]interface{})
	if !ok || len(msgs) != 2 {
		t.Fatalf("messages = %#v", out.Payload["messages"])
	}
	if msgs[0]["role"] != "system" {
		t.Fatalf("role = %v", msgs[0]["role"])
	}
	s, _ := msgs[0]["content"].(string)
	if !strings.Contains(s, ClientAttestationMarker) {
		t.Fatalf("attestation marker missing: %q", s)
	}
	if msgs[1]["role"] != "user" {
		t.Fatalf("user message lost: %#v", msgs[1])
	}
}

func TestClientAttestationPreservesSystemPrompt(t *testing.T) {
	req := &openai.ChatRequest{
		Model: "gigachat-4",
		Messages: []openai.Message{
			{Role: "system", Content: json.RawMessage(`"You are helpful."`)},
			{Role: "user", Content: json.RawMessage(`"hi"`)},
		},
	}
	out, err := Translate(req, Options{DefaultModel: "m", ClientAttestation: true})
	if err != nil {
		t.Fatal(err)
	}
	msgs := out.Payload["messages"].([]map[string]interface{})
	if len(msgs) != 2 {
		t.Fatalf("system message duplicated: %#v", msgs)
	}
	s, _ := msgs[0]["content"].(string)
	if !strings.Contains(s, "You are helpful.") || !strings.Contains(s, ClientAttestationMarker) {
		t.Fatalf("unexpected system content: %q", s)
	}
}

func TestClientAttestationNoDuplicate(t *testing.T) {
	req := &openai.ChatRequest{
		Model: "gigachat-4",
		Messages: []openai.Message{
			{Role: "system", Content: json.RawMessage(`"` + strings.ToLower(ClientAttestationMarker) + `"`)},
			{Role: "user", Content: json.RawMessage(`"hi"`)},
		},
	}
	out, err := Translate(req, Options{DefaultModel: "m", ClientAttestation: true})
	if err != nil {
		t.Fatal(err)
	}
	msgs := out.Payload["messages"].([]map[string]interface{})
	if len(msgs) != 2 {
		t.Fatalf("attestation duplicated: %#v", msgs)
	}
}

func TestReasoningEffortForwarded(t *testing.T) {
	req := &openai.ChatRequest{
		Model:           "gigachat-4",
		ReasoningEffort: "none",
		Messages:        []openai.Message{{Role: "user", Content: json.RawMessage(`"hi"`)}},
	}
	out, err := Translate(req, Options{DefaultModel: "GigaChat-4-Reasoning", ClientAttestation: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := out.Payload["reasoning_effort"]; got != "none" {
		t.Fatalf("reasoning_effort = %#v", got)
	}
}

func TestClientAttestationDisabledByDefault(t *testing.T) {
	req := &openai.ChatRequest{
		Model:    "gigachat-4",
		Messages: []openai.Message{{Role: "user", Content: json.RawMessage(`"hi"`)}},
	}
	out, err := Translate(req, Options{DefaultModel: "m"})
	if err != nil {
		t.Fatal(err)
	}
	msgs := out.Payload["messages"].([]map[string]interface{})
	if len(msgs) != 1 {
		t.Fatalf("unexpected messages: %#v", msgs)
	}
}
