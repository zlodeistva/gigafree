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

func TestLiveHostPools(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("set LIVE=1")
	}
	for _, base := range []string{"https://gw2.gigatool.app", "https://gw3.multitool.works", "https://gw4.multitool.works"} {
		dir := t.TempDir()
		c := New(Options{Bases: []string{base}, StateDir: dir, UserAgent: "opencode/local", Logger: nil})
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		tok, err := c.Token(ctx, false)
		if err != nil {
			t.Logf("%s register: %v", base, err)
			cancel()
			continue
		}
		claims := tokenClaims(tok)
		dl := []byte(`{"model":"GigaChat-3.5-Ultra-Reasoning","messages":[{"role":"user","content":"hi"}],"max_tokens":10}`)
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, base+"/gigachat/chat/completions", bytes.NewReader(dl))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := c.HTTP().Do(req)
		if err != nil {
			t.Logf("%s request: %v", base, err)
			cancel()
			continue
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		t.Logf("%s pool=%v status=%d body=%s", base, claims["gatewayPool"], resp.StatusCode, truncate(string(b), 120))
		cancel()
	}
}

func tokenClaims(tok string) map[string]interface{} {
	parts := splitToken(tok)
	if len(parts) != 3 {
		return nil
	}
	payload, _ := unb64(parts[1])
	var m map[string]interface{}
	json.Unmarshal(payload, &m)
	return m
}
