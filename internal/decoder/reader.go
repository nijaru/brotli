package decoder

import (
	"errors"
	"io"
	"sync"

	"github.com/nijaru/brotli/internal/common"
)

type decodeError int

func (err decodeError) Error() string {
	return "brotli: " + decoderErrorString(int(err))
}

var errInvalidState = errors.New("brotli: invalid state")

// ErrWindowBitsLimitExceeded is returned when a stream requests a window
// larger than the configured maximum.
var ErrWindowBitsLimitExceeded = errors.New("brotli: window bits limit exceeded")

var ErrOutputLimitExceeded = errors.New("brotli: output limit exceeded")

const readBufSize = 32 * 1024

const maxPooledRingBuffer = (2 << 20) + int(kRingBufferWriteAheadSlack)

func poolableRingBuffer(size int) bool {
	return size > 0 && size <= maxPooledRingBuffer
}

// Streaming decoders release their history at stream completion; reusing
// the allocation avoids a fresh multi-megabyte heap cycle per stream.
// Decoding only reads history bytes already written in the current stream,
// so recycled buffers do not need to be cleared. Large windows stay
// unpooled to avoid retaining excessive memory.
type pooledRingBuffer struct {
	buf []byte
}

var ringBufferPool sync.Pool

func releaseStreamRing(s *Reader) {
	rb := s.ringbuffer
	if rb == nil {
		return
	}
	pooled := s.ringBufferPooled
	s.ringbuffer = nil
	s.ringbufferEnd = nil
	s.ringBufferPooled = nil
	s.ringbufferSize = 0
	s.ringbufferMask = 0
	s.new_ringbufferSize = 0
	s.pos = 0
	s.rbRoundtrips = 0
	s.partialPosOut = 0
	if pooled != nil && poolableRingBuffer(cap(rb)) {
		pooled.buf = rb[:cap(rb)]
		ringBufferPool.Put(pooled)
	}
}

// NewReader creates a new Reader reading the given reader.
func NewReader(src io.Reader) *Reader {
	r := &Reader{}
	r.Reset(src)
	return r
}

// Reset discards the current stream but retains the decoder workspace.
func (r *Reader) Reset(src io.Reader) error {
	r.reset(src, nil)
	if r.buf == nil && src != nil {
		r.buf = make([]byte, readBufSize)
	}
	return nil
}

func (r *Reader) ResetBytes(src []byte) {
	r.reset(nil, src)
}

// Keep only reusable storage, the window policy and the new input. Member
// boundaries and pool reuse must reset the same state machine fields.
func (r *Reader) reset(src io.Reader, in []byte) {
	r.src, r.in = src, in
	r.memberState = memberState{}
	decoderStateInit(r)
}

// SetMaxWindowBits caps the window size that a stream may request. Values at
// or below zero restore the default maximum of 30 bits. The decoder applies
// the cap before allocating its ring buffer. If the decoder retains a larger
// ring buffer from an earlier stream, setting a smaller cap releases it.
//
// Call SetMaxWindowBits before decoding starts.
func (r *Reader) SetMaxWindowBits(max int) {
	if max <= 0 {
		r.maxWindowBits = common.LargeMaxWbits
		return
	}
	r.maxWindowBits = uint32(max)

	limit := (1 << uint(max)) + int(kRingBufferWriteAheadSlack)
	if r.ringbuffer != nil && cap(r.ringbuffer) > limit {
		r.ringbuffer = nil
		r.ringbufferEnd = nil
		r.ringbufferSize = 0
		r.ringbufferMask = 0
		r.new_ringbufferSize = 0
		r.pos = 0
	}
}

func (r *Reader) decodeError() error {
	if r.errorCode == decoderErrorWindowBitsLimit {
		return ErrWindowBitsLimitExceeded
	}
	return decodeError(r.errorCode)
}

// DecodeBlock consumes the entire input supplied by ResetBytes. Unlike Read,
// it can grow the destination and knows that no more input will arrive.
func (r *Reader) DecodeBlock(dst []byte, limit int) ([]byte, error) {
	out := output{dst: dst[:0], limit: limit, block: true}
	for {
		workspace := r.ringbuffer
		result := r.decodeMember(&out)
		if out.direct {
			// Detach the result before reuse, including on malformed input.
			r.ringbuffer = workspace
			r.ringbufferSize = 0
			r.pos = 0
			out.direct = false
		}
		switch result {
		case decoderResultSuccess:
			if len(r.in) == 0 {
				return out.dst, nil
			}
			r.reset(nil, r.in)
		case decoderResultError:
			return nil, r.decodeError()
		case decoderResultNeedsMoreOutput:
			return nil, ErrOutputLimitExceeded
		case decoderResultNeedsMoreInput:
			return nil, io.ErrUnexpectedEOF
		default:
			return nil, errInvalidState
		}
	}
}

func (r *Reader) Read(p []byte) (n int, err error) {
	for {
		if !decoderHasMoreOutput(r) && len(r.in) == 0 {
			if r.src == nil {
				if r.state != stateDone {
					return 0, io.ErrUnexpectedEOF
				}
				return 0, io.EOF
			}
			m, readErr := r.src.Read(r.buf)
			if m == 0 {
				if readErr == io.EOF && r.state != stateDone {
					readErr = io.ErrUnexpectedEOF
				}
				// If readErr is `nil`, we just proxy underlying stream behavior.
				return 0, readErr
			}
			r.in = r.buf[:m]
		}

		if r.state == stateDone && !decoderHasMoreOutput(r) {
			r.reset(r.src, r.in)
		}

		if len(p) == 0 {
			return 0, nil
		}

		out := output{dst: p[:0], limit: len(p)}
		result := r.decodeMember(&out)
		n = len(out.dst)

		switch result {
		case decoderResultSuccess:
			// Discovering another member may block on an open source.
			// Return completed output before asking for more input.
			if n > 0 {
				return n, nil
			}
			continue
		case decoderResultError:
			return n, r.decodeError()
		case decoderResultNeedsMoreOutput:
			if n == 0 {
				return 0, io.ErrShortBuffer
			}
			return n, nil
		case decoderResultNeedsMoreInput:
		}

		if len(r.in) != 0 {
			return 0, errInvalidState
		}

		// Calling r.src.Read may block. Don't block if we have data to return.
		if n > 0 {
			return n, nil
		}

		if r.src == nil {
			return 0, io.ErrUnexpectedEOF
		}

		// Top off the buffer.
		encN, err := r.src.Read(r.buf)
		if encN == 0 {
			// Not enough data to complete decoding.
			if err == io.EOF {
				return 0, io.ErrUnexpectedEOF
			}
			return 0, err
		}
		r.in = r.buf[:encN]
	}
}
