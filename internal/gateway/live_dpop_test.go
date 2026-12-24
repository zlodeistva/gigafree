package gateway

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"testing"
	"time"
)

func TestLiveGigaChatDPoP(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("set LIVE=1")
	}
	dir := os.Getenv("LIVE_STATE")
	kp, err := loadOrCreateKeypair(dir + "/install_key.json")
	if err != nil {
		t.Fatal(err)
	}
	tok, _ := os.ReadFile(dir + "/install_token")
	url := "https://gw.gigatool.app/gigachat/chat/completions"
	proof, err := kp.proof(http.MethodPost, url, string(bytes.TrimSpace(tok)), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"model":"GigaChat-3.5-Ultra-Reasoning","messages":[{"role":"user","content":"hi"}],"max_tokens":10}`)
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, url, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+string(bytes.TrimSpace(tok)))
	req.Header.Set("DPoP", proof)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "opencode/local ai-sdk/openai-compatible/1.0.0")
	req.Header.Set("x-gigatool-version", "1.0.20261126")
	req.Header.Set("x-multitool-referrals", "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	t.Log("status", resp.StatusCode)
	buf := new(bytes.Buffer)
	buf.ReadFrom(resp.Body)
	t.Log(buf.String())
}
