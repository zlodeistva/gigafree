package main

import (
	"bytes"
	"log"
	"strings"
	"testing"

	"gigafree/internal/config"
)

func bannerFor(t *testing.T, cfg *config.Config) string {
	t.Helper()
	var buf bytes.Buffer
	logger := log.New(&buf, "", 0)
	printAccessBanner(logger, cfg)
	return buf.String()
}

func TestBannerPrintsGeneratedToken(t *testing.T) {
	cfg := &config.Config{
		Addr:         ":8080",
		APIKeys:      []string{"gpx-generated-token"},
		GeneratedKey: "gpx-generated-token",
	}
	out := bannerFor(t, cfg)

	for _, want := range []string{
		"GigaFree is ready",
		"http://127.0.0.1:8080/v1",
		"gpx-generated-token",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("banner missing %q:\n%s", want, out)
		}
	}
	for _, unwanted := range []string{"export ", "Saved to"} {
		if strings.Contains(out, unwanted) {
			t.Fatalf("banner must not contain %q:\n%s", unwanted, out)
		}
	}
}

func TestBannerUsesNonLoopbackAddressAsIs(t *testing.T) {
	cfg := &config.Config{
		Addr:         "0.0.0.0:9000",
		APIKeys:      []string{"gpx-ephemeral"},
		GeneratedKey: "gpx-ephemeral",
	}
	out := bannerFor(t, cfg)

	if !strings.Contains(out, "http://0.0.0.0:9000/v1") {
		t.Fatalf("non-loopback address must be used as-is:\n%s", out)
	}
}

func TestBannerShowsConfiguredKey(t *testing.T) {
	cfg := &config.Config{
		Addr:    ":8080",
		APIKeys: []string{"configured-key", "second-key"},
	}
	out := bannerFor(t, cfg)

	if !strings.Contains(out, "configured-key") {
		t.Fatalf("banner must show the configured key:\n%s", out)
	}
	if strings.Contains(out, "export ") {
		t.Fatalf("banner must not print export commands:\n%s", out)
	}
}
