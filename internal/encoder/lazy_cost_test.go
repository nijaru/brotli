package encoder

import (
	"testing"

	"github.com/nijaru/brotli/internal/encoder/hash"
)

func TestLazyMatchThreshold(t *testing.T) {
	// Cheap literals should discourage short, expensive copies. A literal
	// distribution with six bits of entropy is between the two limits.
	for _, tc := range []struct {
		symbols int
		gain    uint
	}{{16, 8 * hash.ScorePerBit}, {64, 4 * hash.ScorePerBit}, {256, minMatchGain}} {
		var hist [256]uint32
		for i := range tc.symbols {
			hist[i] = uint32(literalSample / tc.symbols)
		}
		if got := matchThreshold(&hist) - hash.ScoreBase; got != tc.gain {
			t.Errorf("%d symbols: gain %d, want %d", tc.symbols, got, tc.gain)
		}
	}
}

func TestLazyDelayPenalty(t *testing.T) {
	for _, tc := range []struct{ insert, extra uint }{{6, 0}, {7, 0}, {9, 1}, {129, 1}, {2113, 2}, {22593, 10}} {
		if got := delayPenalty(tc.insert); got != 1+tc.extra*hash.ScorePerBit {
			t.Errorf("insert length %d: penalty %d", tc.insert, got)
		}
	}
}
