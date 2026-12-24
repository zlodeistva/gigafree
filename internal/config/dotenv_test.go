package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseEnvLine(t *testing.T) {
	cases := []struct {
		line  string
		key   string
		value string
		ok    bool
	}{
		{"FOO=bar", "FOO", "bar", true},
		{"  FOO = bar baz  ", "FOO", "bar baz", true},
		{"export FOO=bar", "FOO", "bar", true},
		{"FOO=\"bar baz\"", "FOO", "bar baz", true},
		{"FOO='bar # baz'", "FOO", "bar # baz", true},
		{"FOO=bar # comment", "FOO", "bar", true},
		{"FOO=", "FOO", "", true},
		{"# comment", "", "", false},
		{"", "", "", false},
		{"NOEQUALS", "", "", false},
		{"=value", "", "", false},
	}
	for _, tc := range cases {
		key, value, ok := parseEnvLine(tc.line)
		if key != tc.key || value != tc.value || ok != tc.ok {
			t.Errorf("parseEnvLine(%q) = %q, %q, %v; want %q, %q, %v", tc.line, key, value, ok, tc.key, tc.value, tc.ok)
		}
	}
}

func TestLoadEnvFileDoesNotOverrideExisting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	content := "GIGAFREE_TEST_A=fromfile\nGIGAFREE_TEST_B=fromfile\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIGAFREE_TEST_B", "fromenv")
	t.Cleanup(func() { os.Unsetenv("GIGAFREE_TEST_A") })
	if err := loadEnvFile(path); err != nil {
		t.Fatalf("loadEnvFile: %v", err)
	}
	if got := os.Getenv("GIGAFREE_TEST_A"); got != "fromfile" {
		t.Fatalf("A = %q", got)
	}
	if got := os.Getenv("GIGAFREE_TEST_B"); got != "fromenv" {
		t.Fatalf("B = %q, existing environment must win", got)
	}
}
