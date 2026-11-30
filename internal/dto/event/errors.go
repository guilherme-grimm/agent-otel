package event

import "errors"

// Contract errors.
var (
	ErrUnknownKind    = errors.New("event: unknown kind")
	ErrMissingSession = errors.New("event: missing session id")
	ErrMissingToolUse = errors.New("event: missing tool use id")
	ErrMissingAgent   = errors.New("event: missing agent id")
	// ErrIgnored marks a valid payload for an event we do not track.
	ErrIgnored = errors.New("event: ignored")
	// ErrMalformed marks a payload that is not a valid hook event.
	ErrMalformed = errors.New("event: malformed payload")
)
