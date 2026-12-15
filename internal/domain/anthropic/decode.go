package anthropic

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
)

const (
	_maxDecoded = 64 << 20
	_decodeStep = 64
)

type decoded struct {
	body  []byte
	marks []mark
}

type mark struct{ dec, wire int }

func (d decoded) wireOffset(dec int) int {
	if d.marks == nil {
		return dec
	}
	i := sort.Search(len(d.marks), func(i int) bool { return d.marks[i].dec > dec })
	if i == len(d.marks) {
		i--
	}
	return max(d.marks[i].wire-1, 0)
}

type decodeResult int

const (
	decodeOK decodeResult = iota
	decodeUnsupported
	decodeCorrupt
)

func decodeBody(body []byte, h http.Header) (decoded, decodeResult) {
	src := &countingReader{r: bytes.NewReader(body)}
	var r io.Reader
	var err error
	switch strings.ToLower(strings.TrimSpace(h.Get("Content-Encoding"))) {
	case "", "identity":
		return decoded{body: body}, decodeOK
	case "gzip", "x-gzip":
		r, err = gzip.NewReader(src)
	case "deflate":
		r, err = zlib.NewReader(src)
	default:
		return decoded{}, decodeUnsupported
	}
	if err != nil {
		return decoded{}, decodeCorrupt
	}
	out, marks := readMarked(io.LimitReader(r, _maxDecoded), src)
	if len(out) == 0 {
		return decoded{}, decodeCorrupt
	}
	return decoded{body: out, marks: marks}, decodeOK
}

func readMarked(r io.Reader, src *countingReader) ([]byte, []mark) {
	var (
		out   []byte
		marks []mark
		buf   [_decodeStep]byte
	)
	for {
		n, err := r.Read(buf[:])
		if n > 0 {
			out = append(out, buf[:n]...)
			marks = append(marks, mark{dec: len(out), wire: src.n})
		}
		if err != nil {
			if !errors.Is(err, io.EOF) && len(out) == 0 {
				return nil, nil
			}
			return out, marks
		}
	}
}

type countingReader struct {
	r *bytes.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

func (c *countingReader) ReadByte() (byte, error) {
	b, err := c.r.ReadByte()
	if err == nil {
		c.n++
	}
	return b, err
}
