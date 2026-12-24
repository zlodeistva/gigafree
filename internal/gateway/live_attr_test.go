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

func TestLiveAttrRegistration(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("set LIVE=1")
	}
	for _, attr := range []string{"test", ""} {
		dir := t.TempDir()
		c := New(Options{StateDir: dir, Platform: "win32", UserAgent: "opencode/local"})
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		kp, _ := loadOrCreateKeypair(dir + "/install_key.json")
		hash := c.machineHash()
		doc := map[string]string{"deviceId": c.deviceID(), "machineHash": hash, "platform": "win32", "version": DefaultVersion, "product": "multitool"}
		if attr != "" {
			doc["attr"] = attr
		}
		body, _ := json.Marshal(doc)
		resp, payload, err := c.sendRegister(ctx, "/register/v2", body, kp)
		if err != nil || resp == nil || resp.StatusCode != 200 {
			status := 0
			if resp != nil {
				status = resp.StatusCode
			}
			t.Logf("attr=%q register: %v %d %s", attr, err, status, truncate(string(payload), 80))
			cancel()
			continue
		}
		var out struct {
			Token string `json:"token"`
		}
		json.Unmarshal(payload, &out)
		dl := []byte(`{"model":"GigaChat-3.5-Ultra-Reasoning","messages":[{"role":"user","content":"hi"}],"max_tokens":10}`)
		r, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.GigaChatBase()+"/chat/completions", bytes.NewReader(dl))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+out.Token)
		r2, err := c.HTTP().Do(r)
		if err != nil {
			t.Logf("attr=%q req: %v", attr, err)
			cancel()
			continue
		}
		b, _ := io.ReadAll(r2.Body)
		r2.Body.Close()
		t.Logf("attr=%q status=%d %s", attr, r2.StatusCode, truncate(string(b), 90))
		cancel()
	}
}
