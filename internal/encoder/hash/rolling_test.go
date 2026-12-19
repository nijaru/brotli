package hash

import "testing"

func TestRollingSeedAcrossWrap(t *testing.T) {
	var ring [64]byte
	for i := range ring {
		ring[i] = byte(i + 1)
	}
	for _, jump := range []uint{1, 4} {
		h := hashRolling{jump: jump, table: make([]uint32, 1)}
		for _, start := range []uint{32, 48, 61} {
			pos := (start + jump - 1) &^ (jump-1)
			var want uint32
			for i := uint(0); i < 32; i += jump {
				want = want*69069 + uint32(ring[(pos+i)&63]) + 1
			}
			h.reset()
			h.seed(32+pos-start, start, ring[:], 63)
			if h.state != want {
				t.Fatalf("jump %d start %d: seed %x, want %x", jump, start, h.state, want)
			}
		}
	}
}
