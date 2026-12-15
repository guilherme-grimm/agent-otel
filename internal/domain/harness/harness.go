package harness

import (
	"net/http"
	"strings"
)

const (
	ClaudeCode = "claude-code"
	Unknown    = "unknown-agent"
)

var _userAgents = map[string]string{
	"claude-cli": ClaudeCode,
}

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

func Detect(h http.Header) (name, version string) {
	product, ver, _ := strings.Cut(firstToken(h.Get("User-Agent")), "/")
	if n, ok := _userAgents[product]; ok {
		return n, ver
	}
	if h.Get("X-Claude-Code-Session-Id") != "" || h.Get("X-App") == "cli" {
		return ClaudeCode, ""
	}
	return Unknown, ""
}

func firstToken(ua string) string {
	tok, _, _ := strings.Cut(strings.TrimSpace(ua), " ")
	return tok
}
