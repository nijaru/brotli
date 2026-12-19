package encoder

import "testing"

func TestLiteralRepeatCodes(t *testing.T) {
	// Decode each prepacked run using the RFC 7932 repeat recurrence.
	for _, tc := range []struct {
		runs                 []repeatCode
		first, symbol, extra int
	}{{zeroRuns[:], 1, 17, 3}, {nonzeroRuns[:], 3, 16, 2}} {
		for n := tc.first; n < len(tc.runs); n++ {
			run := tc.runs[n]
			literal, repeated := 0, 0
			for width := int(run.width); width > 0; {
				code := run.bits & 15
				run.bits >>= 4
				width -= 4
				if code == 0 && tc.symbol == 17 && repeated == 0 {
					literal++
					continue
				}
				if code != codeLengthBits[tc.symbol] || width < tc.extra {
					t.Fatalf("invalid repeat code for symbol %d, run %d", tc.symbol, n)
				}
				if repeated != 0 {
					repeated = (repeated - 2) << tc.extra
				}
				repeated += 3 + int(run.bits&((1<<tc.extra)-1))
				run.bits >>= tc.extra
				width -= tc.extra
			}
			if literal+repeated != n || run.bits != 0 {
				t.Fatalf("symbol %d: decoded %d repetitions, want %d", tc.symbol, literal+repeated, n)
			}
		}
	}
}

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
			space += 1 << (14 - d)
		}
	}
	if space != 1<<14 {
		t.Fatalf("used %d of %d code slots", space, 1<<14)
	}
}
