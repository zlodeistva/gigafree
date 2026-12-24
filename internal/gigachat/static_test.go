package gigachat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestStaticTokenSkipsOAuthAndIsSentVerbatim(t *testing.T) {
	var oauthCalls int32
	var gotAuth, gotExtra string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth":
			atomic.AddInt32(&oauthCalls, 1)
			w.WriteHeader(http.StatusInternalServerError)
		case "/chat/completions":
			gotAuth = r.Header.Get("Authorization")
			gotExtra = r.Header.Get("x-gigatool-version")
			_, _ = w.Write([]byte(`{"choices":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c, err := New(Options{
		BaseURL:      srv.URL,
		OAuthURL:     srv.URL + "/oauth",
		StaticToken:  "gw-install-token",
		ExtraHeaders: map[string]string{"x-gigatool-version": "1.2.3"},
		UserAgent:    "test",
	})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if _, err := c.ChatCompletion(context.Background(), []byte(`{"messages":[]}`)); err != nil {
		t.Fatalf("chat: %v", err)
	}
	if got := atomic.LoadInt32(&oauthCalls); got != 0 {
		t.Fatalf("OAuth must not be called in static mode, got %d calls", got)
	}
	if gotAuth != "Bearer gw-install-token" {
		t.Fatalf("authorization = %q", gotAuth)
	}
	if gotExtra != "1.2.3" {
		t.Fatalf("extra header = %q", gotExtra)
	}
}

func TestStaticTokenIsReturnedAsIs(t *testing.T) {
	c, err := New(Options{BaseURL: "http://127.0.0.1:1", StaticToken: "fixed", UserAgent: "t"})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	tok, err := c.Token(context.Background(), false)
	if err != nil {
		t.Fatalf("token: %v", err)
	}
	if tok != "fixed" {
		t.Fatalf("token = %q", tok)
	}
	// A forced refresh must not attempt a network call either.
	if tok, err = c.Token(context.Background(), true); err != nil || tok != "fixed" {
		t.Fatalf("forced token = %q, %v", tok, err)
	}
}

func TestStaticTokenAgainstBrokeredUpstream(t *testing.T) {
	// Mirrors a gateway that exposes GigaChat routes behind its own bearer.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer install-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/gigachat/models" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"data": []interface{}{map[string]interface{}{"id": "GigaChat-3.5-432B-A28B"}},
		})
	}))
	defer srv.Close()

	c, err := New(Options{
		BaseURL:     srv.URL + "/gigachat",
		StaticToken: "install-token",
		UserAgent:   "t",
	})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	body, err := c.Models(context.Background())
	if err != nil {
		t.Fatalf("models: %v", err)
	}
	if len(body) == 0 {
		t.Fatalf("empty body")
	}
}

func TestSetGatewayAlsoRoutesUploads(t *testing.T) {
	c, err := New(Options{BaseURL: "http://127.0.0.1:1", UserAgent: "t"})
	if err != nil {
		t.Fatal(err)
	}
	tr := &http.Transport{}
	c.SetGateway(&http.Client{Transport: tr}, func(context.Context, bool) (string, error) { return "tok", nil })
	if c.upload.Transport != tr {
		t.Fatal("upload client did not inherit the gateway transport")
	}
	if c.http.Transport != tr {
		t.Fatal("http client did not take the gateway transport")
	}
}
