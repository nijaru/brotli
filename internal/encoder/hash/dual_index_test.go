package hash

import (
	"testing"

	"github.com/nijaru/brotli/internal/common"
)

func TestDualIndexKeepsLongContext(t *testing.T) {
	data := make([]byte, 1024)
	copy(data, "prefix: original phrase")
	// Evict position zero from the short-prefix row without evicting
	// its eight-byte context. The long index should still find it.
	for i := 1; i <= 32; i++ {
		copy(data[i*16:], "prefix:")
		data[i*16+7] = byte(64 + i)
	}
	copy(data[768:], data[:16])
	var h dualIndex[uint32, [16]uint32, [32]uint32]
	h.params = common.HasherParams{Bucket_bits: 15, Block_bits: 5, Num_last_distances_to_check: 16}
	h.Initialize(nil)
	h.Prepare(true, 1024, data)
	for i := uint(0); i <= 32; i++ {
		h.StoreRange(data, 1023, i*16, i*16+1)
	}
	var cache [common.NumDistanceShortCodes]int
	var match SearchResult
	h.FindLongestMatch(nil, data, 1023, cache[:], 768, 16, 768, 0, 768, &match)
	if match.Len != 16 || match.Distance != 768 {
		t.Fatalf("got %+v", match)
	}
}

func TestDualIndexTinyStitches(t *testing.T) {
	var h dualIndex[uint32, [16]uint32, [32]uint32]
	h.params = common.HasherParams{Bucket_bits: 15, Block_bits: 5, Num_last_distances_to_check: 16}
	data := make([]byte, 64)
	h.Prepare(true, 64, data)
	for pos := range uint(16) {
		h.StitchToPreviousBlock(1, pos, data, 63)
	}
	if h.near.counts[0] != 9 || h.far.counts[0] != 9 {
		t.Fatalf("expected 9 complete contexts, got %d and %d", h.near.counts[0], h.far.counts[0])
	}
	h.Prepare(true, 64, data)
	if h.near.counts[0] != 0 || h.far.counts[0] != 0 {
		t.Fatal("stale indexes after reset")
	}
}
