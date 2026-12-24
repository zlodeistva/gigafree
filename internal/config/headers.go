package config

import "strings"

// parseHeaders parses "Name: value" pairs separated by newlines or semicolons.
// It is used for GIGACHAT_EXTRA_HEADERS, which lets a brokered deployment add
// the headers its gateway expects (for example a routing or version header).
func parseHeaders(raw string) map[string]string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	sep := "\n"
	if !strings.Contains(raw, "\n") {
		sep = ";"
	}
	out := map[string]string{}
	for _, line := range strings.Split(raw, sep) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		name := strings.TrimSpace(line[:colon])
		value := strings.TrimSpace(line[colon+1:])
		if name == "" {
			continue
		}
		out[name] = value
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
