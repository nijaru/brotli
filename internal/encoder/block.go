package encoder

import "github.com/nijaru/brotli/internal/common"

// EncodeBlock finishes a fresh encoder in one call. The input size is known,
// so a block that fits before the first wrap needs only len(src) bytes of
// history plus the match finder's lookahead, not a full streaming window.
func (s *State) EncodeBlock(dst, src []byte) []byte {
	s.blockDst = dst
	defer func() { s.blockDst = nil }()

	ensureInitialized(s)
	rb := &s.Ringbuffer_
	if s.Plan.Tier == TierQ1 || len(src) > int(rb.Mask_) {
		// Q1 already reads directly from the input. Larger inputs need the
		// streaming ring's wrap and tail handling.
		remaining := uint(len(src))
		if !CompressStream(s, operationFinish, &remaining, &src) || remaining != 0 {
			panic("brotli: incomplete block encoding")
		}
		return s.blockDst
	}

	updateSizeHint(s, uint(len(src)))
	common.RingBufferInitBuffer(uint32(len(src)), rb)
	// Load one chunk at a time so hash lookahead at chunk boundaries sees
	// the same zero padding as a streaming write, not future input bytes.
	for {
		n := min(len(src), int(inputBlockSize(s)))
		copy(rb.Buffer_[s.InputPos:], src[:n])
		s.InputPos += uint64(n)
		clear(rb.Buffer_[s.InputPos:][:common.HashLookahead])
		src = src[n:]
		if !encodeData(s, len(src) == 0, false) {
			panic("brotli: invalid block encoder state")
		}
		if len(src) == 0 {
			return s.blockDst
		}
	}
}
