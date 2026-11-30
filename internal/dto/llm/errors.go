package llm

import "errors"

// ErrNotACall reports an exchange that is not a model invocation, such as a
// health check or a model listing. It is expected, not a failure.
var ErrNotACall = errors.New("llm: not a model call")
