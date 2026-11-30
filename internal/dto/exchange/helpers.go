package exchange

import (
	"context"
	"net/http"
)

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

// Fanout returns an Observer that passes each exchange to every observer in
// order.
func Fanout(observers ...Observer) Observer {
	return ObserverFunc(func(ctx context.Context, ex Exchange) {
		for _, o := range observers {
			o.Observe(ctx, ex)
		}
	})
}
