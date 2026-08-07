// Package xmlstream provides a streaming, allocation-conscious cursor over
// encoding/xml tokens. It exists so adapters can hand-write fast field
// decoders (a switch over child element names) instead of paying for
// reflection-based Decoder.DecodeElement on hot paths — catalog feeds reach
// millions of records.
//
// The cursor reads via Decoder.RawToken: no namespace translation, no
// well-formedness bookkeeping, significantly fewer allocations per element.
// Element names are therefore matched by their local part only ("g:title"
// matches "title"), which is what feed adapters want anyway. Do not mix the
// cursor with reflection decoding on the same underlying decoder.
//
// Typical adapter loop:
//
//	cur := xmlstream.New(r)
//	for cur.Seek("SHOPITEM") {
//	    item := decodeItem(cur) // uses cur.EachChild + cur.Text
//	    ...
//	}
//	if err := cur.Err(); err != nil { ... }
package xmlstream

import (
	"encoding/xml"
	"io"
	"strings"
)

// Cursor walks an XML token stream. It is single-use and not safe for
// concurrent use. All methods keep the internal error sticky: after a
// failure every call is a no-op and Err returns the cause.
type Cursor struct {
	dec *xml.Decoder
	err error
	buf []byte // reused by Text between calls
}

// New creates a cursor over r.
func New(r io.Reader) *Cursor {
	return &Cursor{dec: xml.NewDecoder(r), buf: make([]byte, 0, 256)}
}

// Decoder exposes the underlying decoder for configuration — typically
// setting CharsetReader for non-UTF-8 sources (windows-1250) before the
// first read. Do not pull tokens from it directly.
func (c *Cursor) Decoder() *xml.Decoder { return c.dec }

// Err returns the first error other than io.EOF encountered by the cursor.
func (c *Cursor) Err() error {
	if c.err == io.EOF {
		return nil
	}
	return c.err
}

// InputOffset returns the current byte offset, for error locators.
func (c *Cursor) InputOffset() int64 { return c.dec.InputOffset() }

// Seek advances to the next start element with the given local name at any
// depth and returns true. It returns false at end of input or on error.
func (c *Cursor) Seek(name string) bool {
	if c.err != nil {
		return false
	}
	for {
		tok, err := c.dec.RawToken()
		if err != nil {
			c.err = err
			return false
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == name {
			return true
		}
	}
}

// SeekAny advances to the next start element whose local name is one of
// names and returns it. ok is false at end of input or on error.
func (c *Cursor) SeekAny(names ...string) (se xml.StartElement, ok bool) {
	if c.err != nil {
		return xml.StartElement{}, false
	}
	for {
		tok, err := c.dec.RawToken()
		if err != nil {
			c.err = err
			return xml.StartElement{}, false
		}
		if s, isStart := tok.(xml.StartElement); isStart {
			for _, n := range names {
				if s.Name.Local == n {
					return s, true
				}
			}
		}
	}
}

// EachChild iterates the direct child elements of the element the cursor is
// currently inside (i.e. whose start tag was just consumed by Seek or a
// previous EachChild callback). fn must fully consume each child — by
// calling Text, Skip or EachChild — before returning. EachChild returns
// when the parent's end tag is reached.
func (c *Cursor) EachChild(fn func(name string, start xml.StartElement) error) error {
	if c.err != nil {
		return c.Err()
	}
	for {
		tok, err := c.dec.RawToken()
		if err != nil {
			c.err = err
			return c.Err()
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if err := fn(t.Name.Local, t); err != nil {
				c.err = err
				return err
			}
		case xml.EndElement:
			return nil
		}
	}
}

// Text consumes the current element to its end tag and returns the
// concatenated, whitespace-trimmed character data. Nested elements are
// skipped (their text is ignored); CDATA is included. The returned string
// is freshly allocated and safe to retain.
func (c *Cursor) Text() (string, error) {
	if c.err != nil {
		return "", c.Err()
	}
	c.buf = c.buf[:0]
	depth := 0
	for {
		tok, err := c.dec.RawToken()
		if err != nil {
			c.err = err
			return "", c.Err()
		}
		switch t := tok.(type) {
		case xml.CharData:
			if depth == 0 {
				c.buf = append(c.buf, t...)
			}
		case xml.StartElement:
			depth++
		case xml.EndElement:
			if depth == 0 {
				return strings.TrimSpace(string(c.buf)), nil
			}
			depth--
		}
	}
}

// Skip consumes the current element including all children.
func (c *Cursor) Skip() error {
	if c.err != nil {
		return c.Err()
	}
	depth := 0
	for {
		tok, err := c.dec.RawToken()
		if err != nil {
			c.err = err
			return c.Err()
		}
		switch tok.(type) {
		case xml.StartElement:
			depth++
		case xml.EndElement:
			if depth == 0 {
				return nil
			}
			depth--
		}
	}
}
