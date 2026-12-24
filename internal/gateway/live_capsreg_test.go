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

func TestLiveRegisterCapsHeaders(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("set LIVE=1")
	}
	variants := map[string]map[string]string{
		"capsDeepseek": {"x-gigatool-caps": "gigachat"},
		"capsBoth":     {"x-gigatool-caps": "directory,gigachat"},
		"capsAll":      {"x-gigatool-caps": "directory,gigachat,responses,files"},
		"client":       {"x-gigatool-client": "opencode"},
		"harness":      {"x-gigatool-harness": "gigatool-lite"},
	}
	for name, extra := range variants {
		dir := t.TempDir()
		c := New(Options{StateDir: dir, UserAgent: "opencode/local"})
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		kp, _ := loadOrCreateKeypair(dir + "/install_key.json")
		hash := c.machineHash()
		body, _ := json.Marshal(map[string]string{"deviceId": c.deviceID(), "machineHash": hash, "platform": "linux", "version": DefaultVersion, "product": "multitool"})
		proof, _ := kp.proof(http.MethodPost, DefaultBases[0]+"/register/v2", hash, time.Now())
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, DefaultBases[0]+"/register/v2", bytes.NewReader(body))
		c.setCommonHeaders(req, false)
		for k, v := range extra {
			req.Header.Set(k, v)
		}
		req.Header.Set("DPoP", proof)
		resp, err := c.reg.Do(req)
		if err != nil {
			t.Logf("%s: %v", name, err)
			cancel()
			continue
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Logf("%s register=%d %s", name, resp.StatusCode, truncate(string(raw), 80))
			cancel()
			continue
		}
		var out struct {
			Token string `json:"token"`
		}
		json.Unmarshal(raw, &out)
		dl := []byte(`{"model":"GigaChat-3.5-Ultra-Reasoning","messages":[{"role":"user","content":"hi"}],"max_tokens":10}`)
		r2, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.GigaChatBase()+"/chat/completions", bytes.NewReader(dl))
		r2.Header.Set("Content-Type", "application/json")
		r2.Header.Set("Authorization", "Bearer "+out.Token)
		r3, err := c.HTTP().Do(r2)
		if err != nil {
			t.Logf("%s: %v", name, err)
			cancel()
			continue
		}
		b, _ := io.ReadAll(r3.Body)
		r3.Body.Close()
		t.Logf("%s status=%d %s", name, r3.StatusCode, truncate(string(b), 80))
		cancel()
	}
}
