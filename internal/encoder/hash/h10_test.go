package hash

import (
	"testing"

	"github.com/nijaru/brotli/internal/common"
)

func TestComparePrefix(t *testing.T) {
	var a, b [144]byte
	for i := range a {
		a[i] = byte(i)
		b[i] = a[i]
	}
	for limit := uint(4); limit <= uint(len(a)); limit++ {
		for mismatch := uint(0); mismatch <= limit; mismatch++ {
			if mismatch < limit {
				b[mismatch]++
			}
			for _, prefix := range []uint{0, mismatch / 2, mismatch} {
				n, greater := comparePrefix(b[:limit], a[:limit], prefix, limit)
				if n != mismatch || greater != (mismatch < limit) {
					t.Fatalf("limit %d, prefix %d, mismatch %d: got %d, %t", limit, prefix, mismatch, n, greater)
				}
			}
			if mismatch < limit {
				b[mismatch]--
			}
		}
	}
}

func TestH10ShortJoins(t *testing.T) {
	var h H10
	h.Initialize(&common.EncoderParams{Lgwin: 10, Size_hint: 384})
	h.Prepare(false, 0, nil)
	data := pseudoRandom(1024)
	copy(data[256:384], data[:128])
	for pos := range uint(128) {
		h.StitchToPreviousBlock(1, pos, data, 1023)
	}
	var matches [MaxNumMatchesH10]BackwardMatch
	n, best := h.search(data, 1023, 256, 128, 256, matches[:])
	if n != 1 || best != 128 || matches[0].Distance != 256 {
		t.Fatalf("missing prefix across short joins: n=%d best=%d match=%+v", n, best, matches[0])
	}
}

func TestH10ForestRetention(t *testing.T) {
	var h H10
	h.Initialize(&common.EncoderParams{Lgwin: 25})
	h.forest = make([]uint32, 0, 2*maxPooledForestNodes+1)
	h.TrimForest()
	if h.forest != nil {
		t.Fatal("oversized forest retained")
	}
	h.Prepare(false, 512, nil)
	h.StitchToPreviousBlock(512, 0, make([]byte, 1024), 1023)
	h.TrimForest()
	if len(h.forest) != 1024 {
		t.Fatal("small forest not rebuilt and retained")
	}
}

func TestH10ForestGrowth(t *testing.T) {
	var h H10
	h.Initialize(&common.EncoderParams{Lgwin: 30, Size_hint: 512})
	if len(h.forest) != 2*512 {
		t.Fatalf("small input reserved %d links", len(h.forest))
	}
	h.Prepare(false, 512, nil)
	data := make([]byte, 4096)
	h.StitchToPreviousBlock(512, 0, data, 4095)
	h.forest[0], h.forest[1] = 41, 42
	h.StitchToPreviousBlock(1024, 512, data, 4095)
	if len(h.forest) < 2*1536 || h.forest[0] != 41 || h.forest[1] != 42 {
		t.Fatal("growth lost earlier tree links")
	}
}
