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

func TestLivePoolHeaders(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("set LIVE=1")
	}
	cases := []struct{ name, hdr, body string }{
		{"pool-hdr", "x-gigatool-pool", "self"},
		{"pool-hdr-mt", "x-gigatool-pool", "multitool"},
		{"fleet-hdr", "x-gigatool-fleet", "self"},
		{"body-pool", "", ""},
	}
	for _, tc := range cases {
		dir := t.TempDir()
		c := New(Options{StateDir: dir, UserAgent: "opencode/local"})
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		kp, _ := loadOrCreateKeypair(dir + "/install_key.json")
		hash := c.machineHash()
		doc := map[string]string{"deviceId": c.deviceID(), "machineHash": hash, "platform": "linux", "version": DefaultVersion, "product": "multitool"}
		if tc.name == "body-pool" {
			doc["pool"] = "self"
		}
		body, _ := json.Marshal(doc)
		proof, _ := kp.proof(http.MethodPost, DefaultBases[0]+"/register/v2", hash, time.Now())
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, DefaultBases[0]+"/register/v2", bytes.NewReader(body))
		c.setCommonHeaders(req, false)
		req.Header.Set("DPoP", proof)
		if tc.hdr != "" {
			req.Header.Set(tc.hdr, tc.body)
		}
		resp, err := c.reg.Do(req)
		if err != nil {
			t.Logf("%s: %v", tc.name, err)
			cancel()
			continue
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		var out struct {
			Token string `json:"token"`
		}
		json.Unmarshal(raw, &out)
		if out.Token == "" {
			t.Logf("%s register %d %s", tc.name, resp.StatusCode, truncate(string(raw), 80))
			cancel()
			continue
		}
		cl := tokenClaims(out.Token)
		dl := []byte(`{"model":"GigaChat-3.5-Ultra-Reasoning","messages":[{"role":"user","content":"hi"}],"max_tokens":8}`)
		r, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.GigaChatBase()+"/chat/completions", bytes.NewReader(dl))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+out.Token)
		r2, err := c.HTTP().Do(r)
		if err != nil {
			t.Logf("%s req: %v", tc.name, err)
			cancel()
			continue
		}
		b, _ := io.ReadAll(r2.Body)
		r2.Body.Close()
		t.Logf("%s pool=%v status=%d %s", tc.name, cl["gatewayPool"], r2.StatusCode, truncate(string(b), 70))
		cancel()
	}
}
