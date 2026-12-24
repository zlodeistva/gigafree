package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"testing"
	"time"
)

func TestLiveBindAndGigaChat(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("set LIVE=1")
	}
	dir := os.Getenv("LIVE_STATE")
	c := New(Options{StateDir: dir, UserAgent: "opencode/local"})
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	base, err := c.Token(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	kp, _ := loadOrCreateKeypair(dir + "/install_key.json")
	hash := c.readState("machine_hash")
	sub := tokenSubject(base)
	proof, _ := kp.proof(http.MethodPost, DefaultBases[0]+"/register/v2", hash, time.Now())
	body, _ := json.Marshal(map[string]string{"deviceId": sub, "machineHash": hash, "platform": "linux", "version": DefaultVersion, "product": "multitool"})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, DefaultBases[0]+"/register/v2", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("DPoP", proof)
	req.Header.Set("Authorization", "Bearer "+base)
	req.Header.Set("x-gigatool-version", DefaultVersion)
	req.Header.Set("User-Agent", "opencode/local")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	t.Logf("bind status=%d body=%s", resp.StatusCode, truncate(string(raw), 200))
	var out struct {
		Token string `json:"token"`
	}
	json.Unmarshal(raw, &out)
	if out.Token == "" {
		return
	}
	dl := []byte(`{"model":"GigaChat-3.5-Ultra-Reasoning","messages":[{"role":"user","content":"hi"}],"max_tokens":10}`)
	r2, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.GigaChatBase()+"/chat/completions", bytes.NewReader(dl))
	r2.Header.Set("Content-Type", "application/json")
	r2.Header.Set("Authorization", "Bearer "+out.Token)
	r3, err := c.HTTP().Do(r2)
	if err != nil {
		t.Fatal(err)
	}
	defer r3.Body.Close()
	b, _ := io.ReadAll(r3.Body)
	t.Logf("gigachat status=%d body=%s", r3.StatusCode, truncate(string(b), 200))
}

func tokenSubject(tok string) string {
	parts := splitToken(tok)
	if len(parts) != 3 {
		return ""
	}
	payload, _ := unb64(parts[1])
	var c struct {
		Sub string `json:"sub"`
	}
	json.Unmarshal(payload, &c)
	return c.Sub
}
