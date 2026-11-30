// Package harness identifies which agent harness sent a request.
package harness

import (
	"net/http"
	"strings"
)

// Known harness names. They become the service.name of exported telemetry.
const (
	ClaudeCode = "claude-code"
	Unknown    = "unknown-agent"
)

// _userAgents maps a User-Agent product token to a harness name.
var _userAgents = map[string]string{
	"claude-cli": ClaudeCode,
}

// ValidName reports whether name is usable as a harness path segment:
// lowercase letters, digits and dashes only.
func ValidName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, r := range name {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

// Detect returns the harness name and version from request headers.
// It returns Unknown and an empty version when nothing matches.
func Detect(h http.Header) (name, version string) {
	product, ver, _ := strings.Cut(firstToken(h.Get("User-Agent")), "/")
	if n, ok := _userAgents[product]; ok {
		return n, ver
	}
	// Weaker signals, used when the User-Agent was rewritten.
	if h.Get("X-Claude-Code-Session-Id") != "" || h.Get("X-App") == "cli" {
		return ClaudeCode, ""
	}
	return Unknown, ""
}

func firstToken(ua string) string {
	tok, _, _ := strings.Cut(strings.TrimSpace(ua), " ")
	return tok
}
