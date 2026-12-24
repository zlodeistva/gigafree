package convert

import (
	"encoding/json"
	"strings"
)

// UnwrapRequiredCall turns the arguments of the reserved __required_call shim
// into the real tool name and its JSON-encoded arguments.
func UnwrapRequiredCall(raw string) (string, string, bool) {
	var v struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return "", "", false
	}
	if v.Name == "" || v.Name == RequiredCallShim {
		return "", "", false
	}
	args := "{}"
	if len(v.Arguments) > 0 {
		var s string
		if err := json.Unmarshal(v.Arguments, &s); err == nil {
			if strings.TrimSpace(s) != "" && json.Valid([]byte(s)) {
				args = s
			}
		} else if json.Valid(v.Arguments) {
			args = string(v.Arguments)
		}
	}
	return v.Name, args, true
}
