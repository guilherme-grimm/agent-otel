package exchange

import (
	"net/http"
	"time"
)

type Chunk struct {
	Offset int
	At     time.Time
}

type Exchange struct {
	Method string
	Path   string

	RequestHeader    http.Header
	RequestBody      []byte
	RequestTruncated bool

	Status            int
	ResponseHeader    http.Header
	ResponseBody      []byte
	ResponseTruncated bool
	Chunks            []Chunk

	Start   time.Time
	Headers time.Time
	End     time.Time

	Err error
}
