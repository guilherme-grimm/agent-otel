// Package exchange defines the contract between the LLM API proxy and
// whatever observes its traffic (parsers, telemetry).
package exchange

import (
	"net/http"
	"time"
)

// Chunk marks when a slice of the response body arrived from upstream.
// Offset is the byte position of the slice's first byte in the full body.
type Chunk struct {
	Offset int
	At     time.Time
}

// Exchange is one proxied HTTP request/response pair as observed by the
// proxy, delivered after the response body finished (or failed).
//
// Headers are redacted copies (see RedactHeader). Bodies are the raw bytes as
// sent on the wire, so they may still be Content-Encoded, and are capped:
// the *Truncated flags report whether capture is incomplete (capped, or the
// body was never fully read). Truncation never affects what the client
// receives.
//
// Bodies are unfiltered and may carry identifiers that must never be
// exported, such as Anthropic's request metadata.user_id (account and device
// IDs). Observers must extract what they need and drop the rest.
type Exchange struct {
	Method string
	// Path is the upstream request path, after any mount prefix was stripped.
	Path string

	RequestHeader    http.Header
	RequestBody      []byte
	RequestTruncated bool

	// Status is zero when no response was received from upstream.
	Status            int
	ResponseHeader    http.Header
	ResponseBody      []byte
	ResponseTruncated bool
	// Chunks records arrival times of response body reads, capped.
	Chunks []Chunk

	// Start is when the proxy received the request.
	Start time.Time
	// Headers is when upstream response headers arrived; zero on failure.
	Headers time.Time
	// End is when the response body completed or the exchange failed.
	End time.Time

	// Err is set when upstream failed or the stream ended abnormally,
	// including client cancellation.
	Err error
}
