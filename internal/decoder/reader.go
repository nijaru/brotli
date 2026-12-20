package decoder

import (
	"errors"
	"io"
	"sync"
	"unsafe"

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

type fastDistBuf struct {
	entries []fastDistEntry
}

type readBufBox struct {
	b []byte
}

// Scratch buffers can outlive their decoder through these pools. Bound
// retention similarly to the ring buffer pool so a single large stream does
// not pin arbitrarily large trees.
const maxPooledScratchBytes = 1 << 20

func poolableFastDist(entries []fastDistEntry) bool {
	return cap(entries)*int(unsafe.Sizeof(fastDistEntry{})) <= maxPooledScratchBytes
}

func poolableHuffmanCodes(codes []common.HuffmanCode) bool {
	return cap(codes)*int(unsafe.Sizeof(common.HuffmanCode{})) <= maxPooledScratchBytes
}

var ringBufferPool sync.Pool
var fastDistPool sync.Pool
var readBufPool = sync.Pool{New: func() any { return &readBufBox{b: make([]byte, readBufSize)} }}
var blockTypeTreesPool sync.Pool
var literalCodesPool sync.Pool
var commandCodesPool sync.Pool
var distanceCodesPool sync.Pool
var headerScratchPool sync.Pool

func acquireHeaderScratch() *headerScratch {
	if v := headerScratchPool.Get(); v != nil {
		return v.(*headerScratch)
	}
	return &headerScratch{}
}

func releaseHeaderScratch(s *Reader) {
	if s.headerScratch != nil {
		s.symbolLists = common.SymbolList{}
		*s.headerScratch = headerScratch{}
		headerScratchPool.Put(s.headerScratch)
		s.headerScratch = nil
	}
}

func acquireFastDist(needed int) *fastDistBuf {
	if v := fastDistPool.Get(); v != nil {
		if buf := v.(*fastDistBuf); cap(buf.entries) >= needed {
			return buf
		}
	}
	return &fastDistBuf{entries: make([]fastDistEntry, needed)}
}

func acquireHuffmanCodes(pool *sync.Pool, needed int) *huffmanCodeBuf {
	if v := pool.Get(); v != nil {
		if buf := v.(*huffmanCodeBuf); cap(buf.codes) >= needed {
			buf.codes = buf.codes[:needed]
			return buf
		}
	}
	return &huffmanCodeBuf{codes: make([]common.HuffmanCode, needed)}
}

func releaseStreamWorkspace(s *Reader) {
	if rb := s.ringbuffer; rb != nil {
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
	if s.fastDistBuf != nil {
		s.fastDistBuf.entries = s.fastDist[:0]
		if poolableFastDist(s.fastDistBuf.entries) {
			fastDistPool.Put(s.fastDistBuf)
		}
		s.fastDistBuf = nil
		s.fastDist = nil
		s.fastDistByContext = [4]*fastDistEntryTable{}
	}
	if s.blockTypeTreesBuf != nil {
		s.blockTypeTreesBuf.codes = s.blockTypeTrees[:0]
		if poolableHuffmanCodes(s.blockTypeTreesBuf.codes) {
			blockTypeTreesPool.Put(s.blockTypeTreesBuf)
		}
		s.blockTypeTreesBuf = nil
		s.blockTypeTrees = nil
		s.blockLenTrees = nil
	}
	s.literalHtree = nil
	clear(s.literalContextTables[:])
	s.htreeCommand = nil
	s.next = nil
	releaseHuffmanGroup(&s.literalHGroup, &literalCodesPool)
	releaseHuffmanGroup(&s.insertCopyHGroup, &commandCodesPool)
	releaseHuffmanGroup(&s.distanceHGroup, &distanceCodesPool)
	releaseHeaderScratch(s)
}

func releaseHuffmanGroup(group *huffmanGroup, pool *sync.Pool) {
	if group.codesBuf != nil {
		group.codesBuf.codes = group.Codes[:0]
		if poolableHuffmanCodes(group.codesBuf.codes) {
			pool.Put(group.codesBuf)
		}
		group.codesBuf = nil
	}
	group.Codes = nil
	clear(group.HTrees)
	group.HTrees = group.HTrees[:0]
}

func (r *Reader) ensureReadBuf() {
	if r.buf == nil {
		if r.readBufBox == nil {
			r.readBufBox = readBufPool.Get().(*readBufBox)
		}
		r.buf = r.readBufBox.b[:readBufSize]
	}
}

func releaseReadBuf(s *Reader) {
	if s.buf != nil {
		if s.readBufBox != nil {
			s.readBufBox.b = s.buf[:readBufSize]
			s.br.Input = nil
			readBufPool.Put(s.readBufBox)
			s.readBufBox = nil
		}
		s.buf = nil
		s.in = nil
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
	r.pendingErr = nil
	r.reset(src, nil)
	return nil
}

func (r *Reader) ResetBytes(src []byte) {
	r.pendingErr = nil
	r.reset(nil, src)
}

// Keep only reusable storage, the window policy and the new input. Member
// boundaries and pool reuse must reset the same state machine fields.
func (r *Reader) reset(src io.Reader, in []byte) {
	r.src, r.in = src, in
	releaseHeaderScratch(r)
	// Abandoned streams and block decoding skip releaseStreamWorkspace.
	if cap(r.ringbuffer) > maxPooledRingBuffer {
		r.ringbuffer, r.ringBufferPooled = nil, nil
	}
	r.memberState = memberState{}
	r.memberStateTail = memberStateTail{}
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
		r.ringbuffer, r.ringBufferPooled = nil, nil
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
	// Output from one block can overwrite input for later blocks or members.
	r.in = common.PreserveInput(dst[:min(cap(dst), limit)], r.in)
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
			if err := r.fill(); err != nil || len(r.in) == 0 {
				return 0, err
			}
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

		if err := r.fill(); err != nil || len(r.in) == 0 {
			return 0, err
		}
	}
}

// A source error belongs after all bytes from the same read, which can
// span several members. Only an explicit Reset discards a pending error.
func (r *Reader) fill() error {
	err := r.pendingErr
	r.pendingErr = nil
	if err == nil {
		if r.src == nil {
			err = io.EOF
		} else {
			r.ensureReadBuf()
			n, readErr := r.src.Read(r.buf)
			if n > 0 {
				r.in, r.pendingErr = r.buf[:n], readErr
				return nil
			}
			err = readErr
		}
	}
	if err == io.EOF && r.state != stateDone {
		return io.ErrUnexpectedEOF
	}
	return err
}
