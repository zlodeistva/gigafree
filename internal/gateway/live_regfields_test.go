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

func TestLiveRegistrationFields(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("set LIVE=1")
	}
	variants := map[string]map[string]interface{}{
		"caps":     {"caps": []string{"directory", "gigachat"}},
		"capsStr":  {"caps": "directory,gigachat"},
		"client":   {"client": "opencode"},
		"harness":  {"harness": "gigatool-lite"},
		"features": {"features": []string{"gigachat"}},
	}
	for name, extra := range variants {
		dir := t.TempDir()
		c := New(Options{StateDir: dir, UserAgent: "opencode/local"})
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		kp, _ := loadOrCreateKeypair(dir + "/install_key.json")
		hash := c.machineHash()
		doc := map[string]interface{}{"deviceId": c.deviceID(), "machineHash": hash, "platform": "linux", "version": "1.0.20261126", "product": "multitool"}
		for k, v := range extra {
			doc[k] = v
		}
		body, _ := json.Marshal(doc)
		resp, payload, err := c.sendRegister(ctx, "/register/v2", body, kp)
		if err != nil || resp.StatusCode != 200 {
			t.Logf("%s register: %v %d %s", name, err, resp.StatusCode, truncate(string(payload), 100))
			cancel()
			continue
		}
		var out struct {
			Token string `json:"token"`
		}
		json.Unmarshal(payload, &out)
		dl := []byte(`{"model":"GigaChat-3.5-Ultra-Reasoning","messages":[{"role":"user","content":"hi"}],"max_tokens":10}`)
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.GigaChatBase()+"/chat/completions", bytes.NewReader(dl))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+out.Token)
		r, err := c.HTTP().Do(req)
		if err != nil {
			t.Logf("%s request: %v", name, err)
			cancel()
			continue
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		t.Logf("%s status=%d body=%s", name, r.StatusCode, truncate(string(b), 90))
		cancel()
	}
}
