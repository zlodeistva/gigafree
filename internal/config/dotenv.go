package config

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// loadDotEnv loads KEY=VALUE pairs from a .env file into the process
// environment without overriding variables that are already set. The file is
// taken from GIGAFREE_ENV_FILE/GIGAPROXY_ENV_FILE when set, otherwise from
// .env in the working directory, otherwise from .env in the executable's
// directory or one of its parents. A missing implicit file is not an error.
func loadDotEnv() error {
	path := ""
	for _, name := range []string{"GIGAFREE_ENV_FILE", "GIGAPROXY_ENV_FILE"} {
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			path = v
			break
		}
	}
	if path != "" {
		return loadEnvFile(path)
	}
	if _, err := os.Stat(".env"); err == nil {
		return loadEnvFile(".env")
	}
	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		if found := findEnvUpward(filepath.Dir(exe)); found != "" {
			return loadEnvFile(found)
		}
	}
	return nil
}

// findEnvUpward returns the nearest .env file in dir or its parents, or "".
func findEnvUpward(dir string) string {
	for {
		candidate := filepath.Join(dir, ".env")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// loadEnvFile parses path and sets unset environment variables from it.
func loadEnvFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("config: read %s: %w", path, err)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	first := true
	for scanner.Scan() {
		line := scanner.Text()
		if first {
			line = strings.TrimPrefix(line, "\ufeff")
			first = false
		}
		key, value, ok := parseEnvLine(line)
		if !ok {
			continue
		}
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		if err := os.Setenv(key, value); err != nil {
			return fmt.Errorf("config: set %s: %w", key, err)
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("config: read %s: %w", path, err)
	}
	return nil
}

// parseEnvLine parses one .env line: comments, blank lines, an optional
// "export" prefix, single/double quoted values and trailing unquoted comments.
func parseEnvLine(line string) (key, value string, ok bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", "", false
	}
	if strings.HasPrefix(line, "export") && len(line) > len("export") && isSpace(line[len("export")]) {
		line = strings.TrimSpace(line[len("export"):])
	}
	eq := strings.IndexByte(line, '=')
	if eq <= 0 {
		return "", "", false
	}
	key = strings.TrimSpace(line[:eq])
	if key == "" || strings.ContainsAny(key, " \t") {
		return "", "", false
	}
	raw := strings.TrimSpace(line[eq+1:])
	switch {
	case strings.HasPrefix(raw, "\""):
		if end := closingQuote(raw, '"'); end > 0 {
			return key, unescapeDouble(raw[1:end]), true
		}
		return key, raw[1:], true
	case strings.HasPrefix(raw, "'"):
		if end := strings.IndexByte(raw[1:], '\''); end >= 0 {
			return key, raw[1 : 1+end], true
		}
		return key, raw[1:], true
	default:
		if i := strings.Index(raw, " #"); i >= 0 {
			raw = raw[:i]
		}
		if i := strings.Index(raw, "\t#"); i >= 0 {
			raw = raw[:i]
		}
		return key, strings.TrimSpace(raw), true
	}
}

// closingQuote finds the last matching quote in raw (which starts with quote).
func closingQuote(raw string, quote byte) int {
	for i := len(raw) - 1; i > 0; i-- {
		if raw[i] == quote && raw[i-1] != '\\' {
			return i
		}
	}
	return -1
}

func unescapeDouble(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case '\\', '"', '\'':
				b.WriteByte(s[i])
			default:
				b.WriteByte('\\')
				b.WriteByte(s[i])
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isSpace(b byte) bool {
	return b == ' ' || b == '\t'
}
