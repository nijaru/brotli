package brotli

import (
	"errors"
	"io"
	"unsafe"

	"github.com/nijaru/brotli/internal/encoder"
)

const (
	BestSpeed          = 0
	BestCompression    = 11
	DefaultCompression = 6
)

// Operations that can be performed by streaming encoder.
const (
	operationProcess = 0
	operationFlush   = 1
	operationFinish  = 2
)

// WriterOptions configures Writer. Its fields match upstream
// github.com/andybalholm/brotli.
type WriterOptions struct {
	// Quality controls the compression-speed vs compression-density trade-offs.
	// The higher the quality, the slower the compression. Range is 0 to 11.
	Quality int
	// LGWin is the base 2 logarithm of the sliding window size.
	// Range is 10 to 24. 0 selects the default (22).
	LGWin int
}

// WriterConfig configures Writer with optional large-window encoding.
type WriterConfig struct {
	// Quality controls the compression-speed vs compression-density trade-offs.
	// The higher the quality, the slower the compression. Range is 0 to 11.
	Quality int
	// LGWin is the base 2 logarithm of the sliding window size.
	// Range is 10 to 24, or 10 to 30 with LargeWindow. 0 selects 22.
	LGWin int
	// LargeWindow enables the extended window format at qualities 3–11.
	// It requires a compatible decoder. Qualities 0–2 use standard windows.
	LargeWindow bool
}

var (
	errEncode       = errors.New("brotli: encode error")
	errWriterClosed = errors.New("brotli: Writer is closed")
)

type Writer struct {
	dst  io.Writer
	err  error
	plan encoder.Plan

	q0State      *encoder.Encoder
	genericState encoder.State
}

// Writes to the returned writer are compressed and written to dst.
// It is the caller's responsibility to call Close on the Writer when done.
// Writes may be buffered and not flushed until Close.
func NewWriter(dst io.Writer) *Writer {
	return NewWriterLevel(dst, DefaultCompression)
}

// NewWriterLevel is like NewWriter but specifies the compression level instead
// of assuming DefaultCompression.
// The compression level can be DefaultCompression or any integer value between
// BestSpeed and BestCompression inclusive.
func NewWriterLevel(dst io.Writer, level int) *Writer {
	return NewWriterOptions(dst, WriterOptions{
		Quality: level,
	})
}

// NewWriterOptions is like NewWriter but specifies WriterOptions.
func NewWriterOptions(dst io.Writer, options WriterOptions) *Writer {
	return NewWriterConfig(dst, WriterConfig{
		Quality: options.Quality,
		LGWin:   options.LGWin,
	})
}

// NewWriterConfig creates a writer with optional large-window encoding.
func NewWriterConfig(dst io.Writer, config WriterConfig) *Writer {
	w := &Writer{plan: writerPlan(config)}
	w.Reset(dst)
	return w
}

func writerPlan(config WriterConfig) encoder.Plan {
	lgwin := config.LGWin
	if lgwin <= 0 {
		lgwin = 22
	}
	return encoder.NewPlan(config.Quality, lgwin, config.LargeWindow)
}

// Close and pool return both end ownership, including after an output error.
func (w *Writer) release() {
	w.dst, w.err = nil, nil
	w.genericState.ReleaseWorkspace()
	if w.q0State != nil {
		w.q0State.Release()
		w.q0State = nil
	}
}

// Reset discards buffered data and starts a new stream with the same configuration.
func (w *Writer) Reset(dst io.Writer) {
	w.dst, w.err = dst, nil

	if w.plan.Lgwin == 0 {
		w.plan = writerPlan(WriterConfig{})
	}
	lgwin := uint(w.plan.Lgwin)

	if w.plan.Tier == encoder.TierQ0 {
		if w.q0State == nil {
			w.q0State = encoder.AcquireQ0()
		}
		w.q0State.Reset(lgwin)
	} else {
		w.genericState.AttachWorkspace(w.plan)
		encoder.InitState(&w.genericState, w.plan)
		w.genericState.Dst = dst
	}
}

func (w *Writer) writeChunk(p []byte, op int) (n int, err error) {
	if w.dst == nil {
		return 0, errWriterClosed
	}
	if w.err != nil {
		return 0, w.err
	}

	if w.plan.Tier == encoder.TierQ0 {
		var isLast bool
		if op == operationFinish {
			isLast = true
		}

		if op == operationFlush {
			data := w.q0State.Flush()
			if len(data) > 0 {
				w.err = encoder.WriteOutput(w.dst, data)
			}
			return 0, w.err
		}

		data := w.q0State.Encode(nil, p, isLast)
		if len(data) > 0 {
			w.err = encoder.WriteOutput(w.dst, data)
		}
		return len(p), w.err
	}

	for {
		availableIn := uint(len(p))
		nextIn := p
		success := encoder.CompressStream(&w.genericState, op, &availableIn, &nextIn)
		bytesConsumed := len(p) - int(availableIn)
		p = p[bytesConsumed:]
		n += bytesConsumed
		if !success {
			return n, errEncode
		}

		if len(p) == 0 || w.genericState.Err != nil {
			w.err = w.genericState.Err
			return n, w.err
		}
	}
}

// Flush outputs encoded data for all input provided to Write. The resulting
// output can be decoded to match all input before Flush, but the stream is
// not yet complete until after Close.
// Flush has a negative impact on compression.
func (w *Writer) Flush() error {
	_, err := w.writeChunk(nil, operationFlush)
	return err
}

// Close finishes the compressed stream without closing the underlying writer.
func (w *Writer) Close() error {
	// If stream is already closed, it is reported by `writeChunk`.
	_, err := w.writeChunk(nil, operationFinish)
	w.release()
	return err
}

// Write implements io.Writer. Flush or Close must be called to ensure that the
// encoded bytes are actually flushed to the underlying Writer.
func (w *Writer) Write(p []byte) (n int, err error) {
	return w.writeChunk(p, operationProcess)
}

// WriteString implements io.StringWriter to write a string directly.
func (w *Writer) WriteString(s string) (n int, err error) {
	if len(s) == 0 {
		return 0, nil
	}
	return w.Write(unsafe.Slice(unsafe.StringData(s), len(s)))
}

// WriteByte implements io.ByteWriter to write a single byte.
func (w *Writer) WriteByte(c byte) error {
	var buf [1]byte
	buf[0] = c
	_, err := w.Write(buf[:])
	return err
}

// ReadFrom compresses bytes from r until EOF or the first error. Call Close to finish the stream.
// This allows io.Copy(w, r) to achieve zero heap allocations in steady state.
func (w *Writer) ReadFrom(r io.Reader) (n int64, err error) {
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

type nopCloser struct {
	io.Writer
}

func (nopCloser) Close() error { return nil }
