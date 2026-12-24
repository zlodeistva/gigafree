package main

import (
	"fmt"
	"log"
	"strings"

	"gigafree/internal/config"
)

// printAccessBanner prints the bearer token clients must use. The token is
// either the ephemeral one GigaFree generated for this run or the first
// configured key, so an operator can copy it straight out of the console.
func printAccessBanner(logger *log.Logger, cfg *config.Config) {
	token := cfg.GeneratedKey
	if token == "" && len(cfg.APIKeys) > 0 {
		token = cfg.APIKeys[0]
	}

	base := cfg.Addr
	if strings.HasPrefix(base, ":") {
		base = "127.0.0.1" + base
	}
	baseURL := "http://" + base + "/v1"

	var b strings.Builder
	b.WriteString("\n")
	b.WriteString("  GigaFree is ready\n")
	b.WriteString("  ------------------------------------------------------------\n")
	fmt.Fprintf(&b, "  Base URL : %s\n", baseURL)
	fmt.Fprintf(&b, "  API key  : %s\n", token)
	b.WriteString("  ------------------------------------------------------------\n")
	b.WriteString("\n")

	// Write straight to stdout so the banner is visible even when the logger
	// has a different prefix/format.
	logger.Print(b.String())
}
