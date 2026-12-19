package encoder

import (
	"math/rand/v2"
	"testing"

	"github.com/nijaru/brotli/internal/common"
)

func TestCopyPrefixForLength(t *testing.T) {
	// Check the cached range and the fallback through the final prefix.
	for n := uint(2); n <= 2118; n++ {
		p := copyPrefixForLength(n)
		base := uint(GetCopyBase(uint16(p.code)))
		if n < base || n-base >= 1<<p.extra || uint32(p.extra) != GetCopyExtra(uint16(p.code)) {
			t.Fatalf("length %d: invalid prefix %+v (base %d)", n, p, base)
		}
	}
}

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

func TestShortMatchesAgainstScalar(t *testing.T) {
	rng := rand.New(rand.NewPCG(42, 17))
	const mask = 127
	var data [mask + 1 + 16]byte
	for trial := range 10000 {
		alphabet := 1 << rng.IntN(9)
		for i := range data[:mask+1] {
			data[i] = byte(rng.IntN(alphabet))
		}
		copy(data[mask+1:], data[:16])
		pos := uint(rng.IntN(256))
		maxDistance := min(pos, uint(rng.IntN(128)))
		cache := [4]int{rng.IntN(130) + 1, rng.IntN(130) + 1, 4, 11}
		limit := uint(2 + rng.IntN(15))
		best := uint(1 + rng.IntN(int(limit)))
		var got, want [16]shortMatch
		n := shortMatches(&got, cache, data[:], pos, mask, maxDistance, best, limit)
		a, b := cache[0], cache[1]
		count := 0
		cur := pos & mask
		for code, d := range [...]int{a, b, 4, 11, a - 1, a + 1, a - 2, a + 2, a - 3, a + 3, b - 1, b + 1, b - 2, b + 2, b - 3, b + 3} {
			prev := (pos - uint(d)) & mask
			if d <= 0 || uint(d) > maxDistance || cur+best > mask || prev+best > mask {
				continue
			}
			var length uint
			for length < limit && data[cur+length] == data[prev+length] {
				length++
			}
			if length > best {
				want[count] = shortMatch{uint(d), length, uint(code)}
				count++
				best = length
			}
		}
		if n != count || got != want {
			t.Fatalf("trial %d: got %v, want %v", trial, got[:n], want[:count])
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

func TestStartPosQueueOrder(t *testing.T) {
	var q startPosQueue
	initStartPosQueue(&q)
	for pos, cost := range []float32{5, 1, 3, 2, 0, 8, 7, 4} {
		startPosQueuePush(&q, &posData{pos: uint(pos), costdiff: cost})
	}
	if got := startPosQueueSize(&q); got != 8 {
		t.Fatalf("size %d, want 8", got)
	}
	for i, want := range []float32{0, 1, 2, 3, 4, 5, 7, 8} {
		if got := startPosQueueAt(&q, uint(i)).costdiff; got != want {
			t.Fatalf("entry %d: got %v, want %v", i, got, want)
		}
	}
	// Ties prefer the newer entry, matching the previous bubble insertion.
	initStartPosQueue(&q)
	for pos, cost := range []float32{5, 1, 3, 2} {
		startPosQueuePush(&q, &posData{pos: uint(pos), costdiff: cost})
	}
	startPosQueuePush(&q, &posData{pos: 4, costdiff: 2})
	if got := startPosQueueAt(&q, 1); got.pos != 4 || got.costdiff != 2 {
		t.Fatalf("tie entry: got %+v", got)
	}
	if got := startPosQueueAt(&q, 2); got.pos != 3 || got.costdiff != 2 {
		t.Fatalf("older tie entry: got %+v", got)
	}
}
