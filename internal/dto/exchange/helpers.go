package exchange

import (
	"context"
	"net/http"
)

const Redacted = "[redacted]"

var _sensitiveHeaders = []string{
	"Authorization",
	"Proxy-Authorization",
	"X-Api-Key",
	"Cookie",
	"Set-Cookie",
}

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

func Fanout(observers ...Observer) Observer {
	return ObserverFunc(func(ctx context.Context, ex Exchange) {
		for _, o := range observers {
			o.Observe(ctx, ex)
		}
	})
}
