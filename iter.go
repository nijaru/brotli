package brotli

import (
	"bufio"
	"errors"
	"io"
	"iter"
)

// Lines returns an iterator that yields decompressed text line-by-line from the Reader.
// It returns a sequence of (line, error), ensuring that any decompression or scanning
// errors (such as lines exceeding scanner buffer limit) are propagated to the caller.
func (r *Reader) Lines() iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		scanner := bufio.NewScanner(r)
		for scanner.Scan() {
			if !yield(scanner.Text(), nil) {
				return
			}
		}
		if err := scanner.Err(); err != nil {
			yield("", err)
		}
	}
}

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
