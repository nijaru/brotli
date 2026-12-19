package brotli

import (
	"errors"
	"io"
	"iter"
)

// Chunks yields up to size decoded bytes at a time, followed by any read
// error. It reuses one buffer: copy a chunk to keep it past the current
// iteration. A nonpositive size yields an error.
func (r *Reader) Chunks(size int) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		if size <= 0 {
			yield(nil, errors.New("brotli: chunk size must be positive"))
			return
		}
		buf := make([]byte, size)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				if !yield(buf[:n], nil) {
					return
				}
			}
			if err != nil {
				if err == io.EOF {
					return
				}
				yield(nil, err)
				return
			}
		}
	}
}
