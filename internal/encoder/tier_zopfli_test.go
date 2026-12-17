package encoder

import (
	"testing"

	"github.com/nijaru/brotli/internal/common"
)

func TestShortMatchCodes(t *testing.T) {
	cache := [4]int{16, 32, 48, 64}
	for code, distance := range []uint{16, 32, 48, 64, 15, 17, 14, 18, 13, 19, 31, 33, 30, 34, 29, 35} {
		var data [256]byte
		const pos = 128
		copy(data[pos:], "abcdef")
		copy(data[pos-distance:], "abcdef")
		var got [common.NumDistanceShortCodes]shortMatch
		n := shortMatches(&got, cache, data[:], pos, 255, pos, 1, 6)
		want := shortMatch{distance, 6, uint(code)}
		if n != 1 || got[0] != want {
			t.Fatalf("code %d: got %v, want %v", code, got[:n], want)
		}
	}
}

func TestShortMatchFrontier(t *testing.T) {
	// Only strict improvements matter. Equal lengths must keep the earlier
	// short code, and a distance beyond the history limit cannot compete.
	var data [256]byte
	copy(data[128:], "abcdefg")
	copy(data[112:], "abc")
	copy(data[96:], "abc")
	copy(data[80:], "abcdef")
	copy(data[64:], "abcdefg")
	var got [common.NumDistanceShortCodes]shortMatch
	n := shortMatches(&got, [4]int{16, 32, 48, 64}, data[:], 128, 255, 48, 1, 7)
	if n != 2 || got[0] != (shortMatch{16, 3, 0}) || got[1] != (shortMatch{48, 6, 2}) {
		t.Fatalf("unexpected frontier: %v", got[:n])
	}
}
