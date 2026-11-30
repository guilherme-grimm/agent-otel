package event

import "errors"

// Contract errors.
var (
	ErrUnknownKind    = errors.New("event: unknown kind")
	ErrMissingSession = errors.New("event: missing session id")
	ErrSinkClosed     = errors.New("event: sink closed")
	ErrMissingToolUse = errors.New("event: missing tool use id")
)
