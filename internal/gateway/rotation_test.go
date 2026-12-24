package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestIsLimitReached(t *testing.T) {
	cases := []struct {
		status int
		body   string
		want   bool
	}{
		{http.StatusTooManyRequests, "", true},
		{http.StatusPaymentRequired, "", true},
		{http.StatusOK, `{"error": "budget exhausted"}`, true},
		{http.StatusBadRequest, `{"code": "too_many_requests"}`, true},
		{http.StatusForbidden, `request budget exhausted`, true},
		{http.StatusForbidden, `quota exceeded for device`, true},
		{http.StatusBadRequest, `daily_limit reached`, true},
		{http.StatusOK, `{"choices": []}`, false},
		{http.StatusNotFound, `model not found`, false},
	}
	for _, tc := range cases {
		got := IsLimitReached(tc.status, tc.body)
		if got != tc.want {
			t.Errorf("IsLimitReached(%d, %q) = %v, want %v", tc.status, tc.body, got, tc.want)
		}
	}
}

func TestCheckAndIncrementRequestsTriggersRotation(t *testing.T) {
	var regCount int32
	gwSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/register/v2", "/register":
			count := atomic.AddInt32(&regCount, 1)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"token":    "tok-" + string(rune('0'+count)),
				"deviceId": "dev-" + string(rune('0'+count)),
			})
		case "/install/attest":
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer gwSrv.Close()

	dir := t.TempDir()
	c := New(Options{
		Bases:        []string{gwSrv.URL},
		StateDir:     dir,
		RequestLimit: 3,
	})

	ctx := context.Background()

	// Initial token
	tok1, err := c.Token(ctx, false)
	if err != nil {
		t.Fatalf("token: %v", err)
	}
	machine1 := c.fakeMachineID()

	// Call 1
	rot, err := c.CheckAndIncrementRequests(ctx)
	if err != nil || rot {
		t.Fatalf("call 1: rot=%v, err=%v", rot, err)
	}
	if c.RequestCount() != 1 {
		t.Fatalf("expected count 1, got %d", c.RequestCount())
	}

	// Call 2
	rot, err = c.CheckAndIncrementRequests(ctx)
	if err != nil || rot {
		t.Fatalf("call 2: rot=%v, err=%v", rot, err)
	}
	if c.RequestCount() != 2 {
		t.Fatalf("expected count 2, got %d", c.RequestCount())
	}

	// Call 3 -> should trigger rotation!
	rot, err = c.CheckAndIncrementRequests(ctx)
	if err != nil {
		t.Fatalf("call 3 err: %v", err)
	}
	if !rot {
		t.Fatalf("call 3 must trigger rotation")
	}
	if c.RequestCount() != 0 {
		t.Fatalf("expected count reset to 0, got %d", c.RequestCount())
	}

	machine2 := c.fakeMachineID()
	if machine1 == machine2 {
		t.Fatalf("machine ID must have changed after rotation: %q == %q", machine1, machine2)
	}

	tok2, _ := c.Token(ctx, false)
	if tok1 == tok2 {
		t.Fatalf("token must have changed after rotation: %q == %q", tok1, tok2)
	}
}

func TestTransportAutoRotatesOn429(t *testing.T) {
	var mu sync.Mutex
	var regCount int
	var seenTokens []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/register/v2", "/register":
			mu.Lock()
			regCount++
			tok := "token-gen-" + string(rune('0'+regCount))
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]string{"token": tok, "deviceId": "dev-" + tok})
		case "/install/attest":
			w.WriteHeader(http.StatusOK)
		case "/gigachat/chat/completions":
			auth := r.Header.Get("Authorization")
			mu.Lock()
			seenTokens = append(seenTokens, auth)
			isFirst := regCount == 1
			mu.Unlock()

			if isFirst {
				// Old token has exhausted quota
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error": {"message": "request budget exhausted", "code": "rate_limit"}}`))
				return
			}
			// Rotated token succeeds!
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"choices": [{"message": {"content": "hello from new token"}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := New(Options{
		Bases:    []string{srv.URL},
		StateDir: t.TempDir(),
	})

	initialMachineID := c.fakeMachineID()

	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, srv.URL+"/gigachat/chat/completions", strings.NewReader(`{"model":"m"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")

	// Send request through gateway http client
	resp, err := c.HTTP().Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected status 200 after auto-rotation, got %d: %s", resp.StatusCode, string(body))
	}

	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "hello from new token") {
		t.Fatalf("unexpected body: %s", string(body))
	}

	mu.Lock()
	defer mu.Unlock()
	if regCount < 2 {
		t.Fatalf("expected at least 2 registrations, got %d", regCount)
	}
	if len(seenTokens) != 2 {
		t.Fatalf("expected 2 calls to chat completions (first 429, then retry), got %d", len(seenTokens))
	}
	if seenTokens[0] == seenTokens[1] {
		t.Fatalf("retry request must use new token: %v", seenTokens)
	}

	newMachineID := c.fakeMachineID()
	if initialMachineID == newMachineID {
		t.Fatalf("machine ID must have rotated: %q == %q", initialMachineID, newMachineID)
	}
}
