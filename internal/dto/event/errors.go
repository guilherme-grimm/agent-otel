package event

import "errors"

var (
	ErrUnknownKind    = errors.New("event: unknown kind")
	ErrMissingSession = errors.New("event: missing session id")
	ErrMissingToolUse = errors.New("event: missing tool use id")
	ErrMissingAgent   = errors.New("event: missing agent id")
	ErrIgnored        = errors.New("event: ignored")
	ErrMalformed      = errors.New("event: malformed payload")
)
