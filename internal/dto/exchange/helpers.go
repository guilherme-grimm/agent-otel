package exchange

import "net/http"

// Redacted replaces the value of every sensitive header.
const Redacted = "[redacted]"

var _sensitiveHeaders = []string{
	"Authorization",
	"Proxy-Authorization",
	"X-Api-Key",
	"Cookie",
	"Set-Cookie",
}

// RedactHeader returns a deep copy of h with credential-bearing headers
// replaced by Redacted. The original is never modified.
func RedactHeader(h http.Header) http.Header {
	out := h.Clone()
	if out == nil {
		return http.Header{}
	}
	for _, k := range _sensitiveHeaders {
		if _, ok := out[k]; ok {
			out[k] = []string{Redacted}
		}
	}
	return out
}
