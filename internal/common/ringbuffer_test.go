package common

import (
	"bytes"
	"testing"
)

func TestRingHistoryAndLookahead(t *testing.T) {
	var rb RingBuffer
	for _, win := range []uint{12, 10, 30} {
		RingBufferInit(&rb)
		RingBufferSetup(&EncoderParams{Lgwin: win, Lgblock: 11, Large_window: win > 24}, &rb)
		src := make([]byte, 30000)
		for i := range src {
			src[i] = byte(i*17 + i/97)
		}
		for i, pos := 0, 0; pos < len(src); i++ {
			steps := [...]int{1, 17, 2048, 2035, 9}
			end := min(pos+steps[i%len(steps)], len(src))
			RingBufferWrite(src[pos:end], uint(end-pos), &rb)
			if win == 30 && rb.Cur_size_ > 2*uint32(len(src)) {
				t.Fatalf("large window allocated %d bytes", rb.Cur_size_)
			}
			// All valid sources must remain readable even after we load a full
			// block. Compare through the contiguous tail at wrap boundaries.
			start := max(0, pos-int(MaxBackwardLimit(win)))
			for j := start; j < end; j += 79 {
				n := min(end-j, int(rb.Tail_size_))
				if !bytes.Equal(rb.Buffer_[uint32(j)&rb.Mask_:][:n], src[j:j+n]) {
					t.Fatalf("window %d, input %d..%d: stale history at %d", win, pos, end, j)
				}
			}
			pos = end
		}
	}
}
