package httpapi

import (
	"net/http"
	"strings"
)

// Prefixed sends requests whose path starts with prefix+"/" to h, with the
// prefix stripped, and everything else to next.
//
// It deliberately bypasses http.ServeMux for proxied paths: ServeMux cleans
// paths and answers non-canonical ones (e.g. "/anthropic//v1/messages", which
// a base URL with a trailing slash produces) with a redirect, and a redirected
// POST breaks the agent. Proxied paths must reach upstream untouched.
func Prefixed(prefix string, h, next http.Handler) http.Handler {
	strip := http.StripPrefix(prefix, h)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, prefix+"/") {
			strip.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}
