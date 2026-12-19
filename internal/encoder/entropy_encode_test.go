package encoder

import "testing"

func TestSkewedLiteralDepths(t *testing.T) {
	// The twelve frequent symbols take 16380 of 16384 slots. Rounding
	// each rare symbol up to a single slot would oversubscribe the tree.
	var hist [256]uint32
	for i := range 12 {
		hist[i] = 65536 >> i
	}
	for i := 12; i < 20; i++ {
		hist[i] = 4
	}
	var depth [256]byte
	chooseBitDepths(hist[:], depth[:], 14)
	space := 0
	for i, d := range depth {
		if d > 14 || (d == 0) != (hist[i] == 0) {
			t.Fatalf("symbol %d: count %d, depth %d", i, hist[i], d)
		}
		if d != 0 {
			space += 1 << (14-d)
		}
	}
	if space != 1<<14 {
		t.Fatalf("used %d of %d code slots", space, 1<<14)
	}
}
