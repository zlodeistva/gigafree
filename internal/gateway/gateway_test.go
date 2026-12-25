package gateway

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// verifyProof checks the DPoP JWT the client produced: ES256 signature by the
// embedded JWK, htu/htm, and ath == sha256(binding).
func verifyProof(t *testing.T, proof, wantURL, binding string) {
	t.Helper()
	parts := strings.Split(proof, ".")
	if len(parts) != 3 {
		t.Fatalf("proof is not a JWT: %q", proof)
	}
	rawHeader, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		t.Fatal(err)
	}
	var header struct {
		Typ string `json:"typ"`
		Alg string `json:"alg"`
		JWK jwk    `json:"jwk"`
	}
	if err := json.Unmarshal(rawHeader, &header); err != nil {
		t.Fatal(err)
	}
	if header.Typ != "dpop+jwt" || header.Alg != "ES256" || header.JWK.Kty != "EC" || header.JWK.D != "" {
		t.Fatalf("bad header %+v", header)
	}
	x, _ := unb64(header.JWK.X)
	y, _ := unb64(header.JWK.Y)
	pub := &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}

	rawClaims, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var claims struct {
		Htm string `json:"htm"`
		Htu string `json:"htu"`
		Ath string `json:"ath"`
		Jti string `json:"jti"`
	}
	if err := json.Unmarshal(rawClaims, &claims); err != nil {
		t.Fatal(err)
	}
	if claims.Htm != "POST" || claims.Htu != wantURL {
		t.Fatalf("wrong claims %+v", claims)
	}
	sum := sha256.Sum256([]byte(binding))
	if claims.Ath != base64.RawURLEncoding.EncodeToString(sum[:]) {
		t.Fatalf("ath does not match the binding")
	}
	if claims.Jti == "" {
		t.Fatal("jti missing")
	}

	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	if len(sig) != 64 {
		t.Fatalf("signature is %d bytes, want raw r||s 64", len(sig))
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(pub, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("signature does not verify")
	}
}

func TestRegistrationV2SendsSignedProofAndPersists(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if r.URL.Path != "/register/v2" {
			t.Errorf("path = %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		if r.Header.Get("x-gigatool-version") == "" || r.Header.Get("x-gigatool-channel") != Channel ||
			r.Header.Get("x-multitool-referrals") != "1" ||
			r.Header.Get("x-multitool-gera-capability") != "desktop-v1" || r.Header.Get("x-gigatool-caps") != "directory" {
			t.Errorf("gateway headers missing: %v", r.Header)
		}
		var body struct {
			DeviceID    string `json:"deviceId"`
			MachineHash string `json:"machineHash"`
			Platform    string `json:"platform"`
			Version     string `json:"version"`
			Product     string `json:"product"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("body: %v", err)
			w.WriteHeader(400)
			return
		}
		if body.Product != "multitool" || body.Platform == "" || body.Version != DefaultVersion || len(body.MachineHash) != 64 || body.DeviceID == "" {
			t.Errorf("unexpected registration body %+v", body)
		}
		verifyProof(t, r.Header.Get("DPoP"), "http://"+r.Host+"/register/v2", body.MachineHash)
		_ = json.NewEncoder(w).Encode(map[string]string{"token": "tok-1", "deviceId": body.DeviceID})
	}))
	defer srv.Close()

	c := New(Options{Bases: []string{srv.URL}, StateDir: t.TempDir(), UserAgent: "test"})
	tok, err := c.Token(context.Background(), false)
	if err != nil {
		t.Fatalf("token: %v", err)
	}
	if tok != "tok-1" {
		t.Fatalf("token = %q", tok)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("registration calls = %d", got)
	}

	// A cached token must not re-register.
	if _, err := c.Token(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("second call re-registered: %d", got)
	}

	// A fresh client over the same state reads the persisted token.
	c2 := New(Options{Bases: []string{srv.URL}, StateDir: c.stateDir, UserAgent: "test"})
	if tok, err := c2.Token(context.Background(), false); err != nil || tok != "tok-1" {
		t.Fatalf("persisted token = %q, %v", tok, err)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("persisted token caused registration: %d", got)
	}
}

func TestRegistrationFallsBackToV1(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/register/v2":
			w.WriteHeader(404)
		case "/register":
			var body map[string]string
			json.NewDecoder(r.Body).Decode(&body)
			if body["fallbackReason"] != "gateway_error" && body["fallbackReason"] != "transport" {
				t.Errorf("fallbackReason = %q", body["fallbackReason"])
			}
			json.NewEncoder(w).Encode(map[string]string{"token": "v1-token"})
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	c := New(Options{Bases: []string{srv.URL}, StateDir: t.TempDir()})
	tok, err := c.Token(context.Background(), false)
	if err != nil {
		t.Fatalf("token: %v", err)
	}
	if tok != "v1-token" {
		t.Fatalf("token = %q", tok)
	}
}

func TestTransportAddsAuthAndReRegistersOn401(t *testing.T) {
	var registrations, hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/register/v2":
			n := atomic.AddInt32(&registrations, 1)
			json.NewEncoder(w).Encode(map[string]string{"token": "tok-" + string(rune('0'+n))})
		case "/chat":
			hits++
			if r.Header.Get("Authorization") == "Bearer tok-1" {
				w.WriteHeader(401)
				return
			}
			io.WriteString(w, "ok:"+r.Header.Get("Authorization"))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	c := New(Options{Bases: []string{srv.URL}, StateDir: t.TempDir()})
	resp, err := c.HTTP().Get(srv.URL + "/chat")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, body %s", resp.StatusCode, body)
	}
	if string(body) != "ok:Bearer tok-2" {
		t.Fatalf("unexpected body %q", body)
	}
	if registrations != 2 || hits != 2 {
		t.Fatalf("registrations=%d hits=%d", registrations, hits)
	}
}

func TestTransportFailsOverOn5xx(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/register/v2" {
			json.NewEncoder(w).Encode(map[string]string{"token": "t"})
			return
		}
		w.WriteHeader(503)
	}))
	defer bad.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/register/v2" {
			w.WriteHeader(503)
			return
		}
		io.WriteString(w, "from-good")
	}))
	defer good.Close()

	c := New(Options{Bases: []string{bad.URL, good.URL}, StateDir: t.TempDir()})
	// Seed a token so the transport can reach the second host.
	c.writeState("install_token", "t")
	resp, err := c.HTTP().Get(good.URL + "/chat")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "from-good" {
		t.Fatalf("body = %q", body)
	}
}

func TestModelsParsesCatalog(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer t" {
			w.WriteHeader(401)
			return
		}
		io.WriteString(w, `{"models":{"catalog":{"version":1,"providers":{"gigachat":{"models":{"GigaChat-3.5-Ultra-Reasoning":{"name":"GigaChat 4 MoA"}}}}}}}`)
	}))
	defer srv.Close()

	c := New(Options{Bases: []string{srv.URL}, StateDir: t.TempDir()})
	c.writeState("install_token", "t")
	models, err := c.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, m := range models {
		seen[m.ID] = m.Provider
	}
	if seen["GigaChat-3.5-Ultra-Reasoning"] != "gigachat" {
		t.Fatalf("catalog = %#v", models)
	}
}

func TestAttestSendsBoundProofOnce(t *testing.T) {
	var attestations int32
	var bound string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/register/v2":
			bound = fingerprintFromProof(t, r.Header.Get("DPoP"))
			tok := "e30." + base64.RawURLEncoding.EncodeToString([]byte(`{"cnf":{"jkt":"`+bound+`"}}`)) + ".sig"
			json.NewEncoder(w).Encode(map[string]string{"token": tok})
		case "/install/attest":
			atomic.AddInt32(&attestations, 1)
			want := "Bearer e30." + base64.RawURLEncoding.EncodeToString([]byte(`{"cnf":{"jkt":"`+bound+`"}}`)) + ".sig"
			if r.Header.Get("Authorization") != want {
				t.Errorf("authorization = %q, want %q", r.Header.Get("Authorization"), want)
			}
			verifyProof(t, r.Header.Get("DPoP"), "http://"+r.Host+"/install/attest", strings.TrimPrefix(want, "Bearer "))
			io.WriteString(w, `{"ok":true}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	c := New(Options{Bases: []string{srv.URL}, StateDir: t.TempDir()})
	ctx := context.Background()
	if _, err := c.Token(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := c.Attest(ctx); err != nil {
		t.Fatalf("attest: %v", err)
	}
	// Not due again for six hours.
	if err := c.Attest(ctx); err != nil {
		t.Fatal(err)
	}
	if got := atomic.LoadInt32(&attestations); got != 1 {
		t.Fatalf("attestations = %d", got)
	}
}

func TestMachineHashIsStableAndSalted(t *testing.T) {
	if got := hashMachineID("ABC-123"); got == hashMachineID("ABC-124") {
		t.Fatal("different ids must hash differently")
	}
	if hashMachineID("ABC-123") != hashMachineID("abc-123 ") {
		t.Fatal("hash must normalise case and whitespace")
	}
	c := New(Options{StateDir: t.TempDir()})
	first := c.machineHash()
	second := c.machineHash()
	if first == "" || first != second {
		t.Fatalf("machine hash not stable: %q %q", first, second)
	}
}

func TestExpiredProofLearnsServerClock(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 {
			w.WriteHeader(401)
			io.WriteString(w, `{"reason":"expired","serverTime":`+itoa(time.Now().Add(time.Hour).Unix())+`}`)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"token": "after-clock"})
	}))
	defer srv.Close()

	c := New(Options{Bases: []string{srv.URL}, StateDir: t.TempDir()})
	tok, err := c.Token(context.Background(), false)
	if err != nil {
		t.Fatalf("token: %v", err)
	}
	if tok != "after-clock" || atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("tok=%q calls=%d", tok, calls)
	}
	if c.offset < 3000 {
		t.Fatalf("clock offset not learned: %d", c.offset)
	}
}

func itoa(v int64) string { return strconv.FormatInt(v, 10) }

// fingerprintFromProof rebuilds sha256(0x04||x||y) from the JWK in a DPoP
// header, so the test can mint a token that claims that key.
func fingerprintFromProof(t *testing.T, proof string) string {
	t.Helper()
	parts := strings.Split(proof, ".")
	if len(parts) != 3 {
		t.Fatalf("bad proof")
	}
	raw, _ := base64.RawURLEncoding.DecodeString(parts[0])
	var h struct {
		JWK jwk `json:"jwk"`
	}
	if err := json.Unmarshal(raw, &h); err != nil {
		t.Fatal(err)
	}
	x, _ := unb64(h.JWK.X)
	y, _ := unb64(h.JWK.Y)
	raw2 := append([]byte{4}, x...)
	raw2 = append(raw2, y...)
	sum := sha256.Sum256(raw2)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
