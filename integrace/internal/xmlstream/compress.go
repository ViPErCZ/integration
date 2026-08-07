package xmlstream

import (
	"bufio"
	"compress/gzip"
	"io"
)

// MaybeDecompress sniffs the stream and transparently unwraps gzip (large
// feeds are commonly served compressed). Other content passes through with
// only the buffering wrapper added.
func MaybeDecompress(r io.Reader) (io.Reader, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	magic, err := br.Peek(2)
	if err != nil {
		// Too short to be gzip; let the XML decoder report the real problem.
		return br, nil
	}
	if magic[0] == 0x1f && magic[1] == 0x8b {
		zr, err := gzip.NewReader(br)
		if err != nil {
			return nil, err
		}
		return zr, nil
	}
	return br, nil
}
