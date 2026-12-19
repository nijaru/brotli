package brotli

import (
	"errors"
	"io"

	"github.com/nijaru/brotli/internal/decoder"
)

const (
	minWindowBits = 10
	maxWindowBits = 30
)

var (
	// ErrOutputLimitExceeded is returned when decoded output would exceed the
	// limit configured with NewReaderLimit, NewReaderWithLimits, DecodeLimit,
	// or DecodeWithLimits.
	ErrOutputLimitExceeded = decoder.ErrOutputLimitExceeded
	// ErrInvalidOutputLimit is returned when an output limit is negative.
	ErrInvalidOutputLimit = errors.New("brotli: output limit must be non-negative")
	// ErrWindowBitsLimitExceeded is returned when a stream requests a window
	// larger than the limit configured with NewReaderWithLimits or
	// DecodeWithLimits.
	ErrWindowBitsLimitExceeded = decoder.ErrWindowBitsLimitExceeded
	// ErrInvalidWindowBitsLimit is returned when a maximum window size is
	// outside the supported range of 10 to 30 bits.
	ErrInvalidWindowBitsLimit = errors.New("brotli: max window bits must be between 10 and 30")
)

func validateMaxWindowBits(max int) error {
	if max < minWindowBits || max > maxWindowBits {
		return ErrInvalidWindowBitsLimit
	}
	return nil
}

// Reader decompresses consecutive Brotli members from a stream.
type Reader struct {
	dec      decoder.Reader
	limit    int64
	limited  bool
	exceeded bool
	read     int64
}

// Read implements io.Reader to read uncompressed bytes from the wrapped decompressor.
// If the Reader has an output limit, Read returns ErrOutputLimitExceeded when
// the stream contains more decoded bytes than the limit allows. Subsequent
// reads return the same error until Reset or ResetBytes.
func (r *Reader) Read(p []byte) (int, error) {
	if r.limited {
		return r.readLimited(p)
	}
	return r.dec.Read(p)
}

func (r *Reader) readLimited(p []byte) (int, error) {
	if r.exceeded {
		return 0, ErrOutputLimitExceeded
	}
	remaining := r.limit - r.read
	if remaining <= 0 {
		var probe [1]byte
		n, err := r.dec.Read(probe[:])
		if n > 0 {
			r.exceeded = true
			return 0, ErrOutputLimitExceeded
		}
		return 0, err
	}
	if len(p) == 0 {
		return r.dec.Read(p)
	}
	if int64(len(p)) > remaining {
		p = p[:int(remaining)]
	}

	n, err := r.dec.Read(p)
	r.read += int64(n)
	return n, err
}

// WriteTo copies decoded bytes to w until EOF or the first error.
func (r *Reader) WriteTo(w io.Writer) (n int64, err error) {
	buf := copyBufPool.Get().(*[32768]byte)
	defer copyBufPool.Put(buf)
	b := buf[:]

	for {
		nr, rErr := r.Read(b)
		if nr > 0 {
			nw, wErr := w.Write(b[:nr])
			if nw > 0 {
				n += int64(nw)
			}
			if wErr != nil {
				return n, wErr
			}
			if nw != nr {
				return n, io.ErrShortWrite
			}
		}
		if rErr != nil {
			if rErr == io.EOF {
				return n, nil
			}
			return n, rErr
		}
	}
}

// Reset starts reading from src, preserving the configured output and
// window limits. The output count starts over.
func (r *Reader) Reset(src io.Reader) error {
	r.read, r.exceeded = 0, false
	return r.dec.Reset(src)
}

// ResetBytes is like Reset but borrows src without copying it. Do not
// modify src until reading finishes or the reader is reset.
func (r *Reader) ResetBytes(src []byte) {
	r.read, r.exceeded = 0, false
	r.dec.ResetBytes(src)
}

// NewReader creates a new Reader reading the given reader.
func NewReader(src io.Reader) *Reader {
	r := &Reader{}
	r.Reset(src)
	return r
}

// NewReaderLimit creates a Reader that returns ErrOutputLimitExceeded if the
// decoded stream contains more than limit bytes. A non-negative limit is
// required; ErrInvalidOutputLimit is returned otherwise.
func NewReaderLimit(src io.Reader, limit int) (*Reader, error) {
	if limit < 0 {
		return nil, ErrInvalidOutputLimit
	}

	r := NewReader(src)
	r.limited = true
	r.limit = int64(limit)
	return r, nil
}

// NewReaderWithLimits creates a Reader bounded by both an output limit and a
// maximum window size. maxWindowBits must be between 10 and 30; 30 allows the
// standard and RFC 9841 large windows. A stream requesting a larger window
// fails with ErrWindowBitsLimitExceeded before the decoder allocates its ring
// buffer. A non-negative outputLimit is required; ErrInvalidOutputLimit is
// returned otherwise.
func NewReaderWithLimits(src io.Reader, outputLimit, maxWindowBits int) (*Reader, error) {
	if err := validateMaxWindowBits(maxWindowBits); err != nil {
		return nil, err
	}

	r, err := NewReaderLimit(src, outputLimit)
	if err != nil {
		return nil, err
	}
	r.dec.SetMaxWindowBits(maxWindowBits)
	return r, nil
}
