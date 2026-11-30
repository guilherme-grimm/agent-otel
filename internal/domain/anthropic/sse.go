package anthropic

import (
	"bytes"
)

// sseEvent is one server-sent event with the byte offset where it starts.
type sseEvent struct {
	offset int
	name   string
	data   []byte
}

// splitSSE splits a (possibly truncated) event stream into events. A final
// event without its terminating blank line is dropped as incomplete.
func splitSSE(body []byte) []sseEvent {
	var (
		events []sseEvent
		cur    sseEvent
		data   [][]byte
		inEv   bool
	)
	for pos := 0; pos < len(body); {
		end := bytes.IndexByte(body[pos:], '\n')
		if end < 0 {
			break // incomplete trailing line
		}
		line := bytes.TrimSuffix(body[pos:pos+end], []byte("\r"))
		lineStart := pos
		pos += end + 1

		if len(line) == 0 {
			if inEv {
				cur.data = bytes.Join(data, []byte("\n"))
				events = append(events, cur)
			}
			cur, data, inEv = sseEvent{}, nil, false
			continue
		}
		if !inEv {
			cur.offset, inEv = lineStart, true
		}
		field, value, _ := bytes.Cut(line, []byte(":"))
		value = bytes.TrimPrefix(value, []byte(" "))
		switch string(field) {
		case "event":
			cur.name = string(value)
		case "data":
			data = append(data, value)
		}
	}
	return events
}
