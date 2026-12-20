package decoder

import "testing"

func TestRefillFastPreservesStream(t *testing.T) {
	var input [1024]byte
	for i := range input {
		input[i] = byte(i*73 + i>>3 + 19)
	}
	for start := uint32(0); start <= 32; start++ {
		// Start with a suffix of the first word, then consume varying bit
		// counts so later refills overlap any partial lookahead byte.
		offset := 64 - start
		bit := func(i uint32) uint64 { return uint64(input[i/8]>>(i%8)) & 1 }
		var val uint64
		for i := range start {
			val |= bit(offset+i) << i
		}
		avail, rem := start, input[8:]
		for step := range uint32(64) {
			if avail <= 32 {
				val, avail, rem = refillFast(val, avail, rem)
				if avail < 57 || avail > 64 || int(offset+avail) != 8*(len(input)-len(rem)) {
					t.Fatalf("offset %d: %d available bits, %d bytes left", offset, avail, len(rem))
				}
				for i := range avail {
					if val>>i&1 != bit(offset+i) {
						t.Fatalf("start %d step %d: mismatch at bit %d", start, step, offset+i)
					}
				}
			}
			drop := 1 + (step*13+start)%avail
			val >>= drop
			avail -= drop
			offset += drop
		}
	}
}
