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
	// _maxDecoded bounds decompressed bodies to defuse compression bombs.
	_maxDecoded = 64 << 20
	// _decodeStep is the decoded-byte granularity of the wire offset map.
	_decodeStep = 64
)

// decoded is a body with its Content-Encoding undone, plus a way to find
// which wire byte produced a given decoded byte, so decoded positions can be
// mapped onto exchange.Chunk arrival times.
type decoded struct {
	body []byte
	// marks[i] says that after consuming marks[i].wire input bytes the
	// decoder had produced marks[i].dec output bytes. Nil means identity.
	marks []mark
}

type mark struct{ dec, wire int }

// wireOffset returns the position of the last wire byte the decoder had
// consumed when it produced decoded byte d.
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

// decodeResult tells a usable body apart from the two ways of not having one.
type decodeResult int

const (
	decodeOK decodeResult = iota
	// decodeUnsupported: an encoding we do not implement (e.g. br). Not a
	// sign that anything went wrong with the exchange.
	decodeUnsupported
	// decodeCorrupt: a supported encoding whose data does not decode, such
	// as a stream cut off inside the gzip header.
	decodeCorrupt
)

// decodeBody undoes Content-Encoding.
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

// readMarked drains r in small steps, recording how much input src had
// consumed after each. A truncated capture fails mid-stream; what decoded so
// far is kept.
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

// countingReader counts consumed input bytes. It implements io.ByteReader
// so flate reads it directly, byte by byte, without a read-ahead buffer
// that would blur the count.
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
