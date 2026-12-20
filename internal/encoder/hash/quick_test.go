package hash

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/nijaru/brotli/internal/common"
)

func TestQuickHistory(t *testing.T) {
	checkQuickHistory(t, newQuick[[6]byte](16))
	checkQuickHistory(t, newQuick[[7]byte](16))
	checkQuickHistory(t, newQuick[[8]byte](17))
	checkQuickHistory(t, newQuick[[8]byte](19))
}

func checkQuickHistory[P QuickPrefix](t *testing.T, h *Quick[P]) {
	t.Helper()
	h.Initialize(nil)
	data := pseudoRandom(4096 + 8)
	// Include a physical wrap. Bulk stores must leave the fallback alone.
	h.StoreRange(data, 4095, 4077, 4351)
	want := make(map[uint64]uint32)
	for i := uint(4077); i < 4351; i++ {
		word := binary.LittleEndian.Uint64(data[i&4095:])
		want[h.key(word)] = uint32(i)
	}
	for key, pos := range want {
		if h.positions[key] != pos {
			t.Fatalf("key %d: got %d, want %d", key, h.positions[key], pos)
		}
	}
	for _, pos := range h.short {
		if pos != 0 {
			t.Fatal("bulk store displaced a short prefix")
		}
	}
	for i := range 255 {
		if h.short != nil {
			h.short[shortKey(binary.LittleEndian.Uint64(data[i:]))] = 123
		}
	}
	h.Prepare(true, 255, data)
	for i := range 255 {
		word := binary.LittleEndian.Uint64(data[i:])
		if h.positions[h.key(word)] != 0 || h.short != nil && h.short[shortKey(word)] != 0 {
			t.Fatalf("stale entry after partial reset at %d", i)
		}
	}
}

func TestQuickFallback(t *testing.T) {
	for _, kind := range []int{3, 4, 54} {
		h := newHasher(common.HasherParams{Type_: kind})
		h.Initialize(nil)
		data := []byte("abcde123abcde123abcde456abcde789")
		var out SearchResult
		// Learn the first phrase boundary. A skipped copy shares its short
		// prefix but must not displace it. At the last position, the long
		// prefix is new and position zero is outside the search window.
		h.FindLongestMatch(nil, data, 31, []int{8}, 8, 8, 8, 0, 100, &out)
		out = SearchResult{}
		h.Store(data, 31, 16)
		h.FindLongestMatch(nil, data, 31, []int{0}, 24, 8, 16, 0, 100, &out)
		if out.Len != 5 || out.Distance != 16 {
			t.Fatalf("H%d: %+v", kind, out)
		}
	}
}

func TestQuickScan(t *testing.T) {
	checkScan(t, newQuick[[6]byte](16), newQuick[[6]byte](16))
	checkScan(t, newQuick[[7]byte](16), newQuick[[7]byte](16))
	checkScan(t, newQuick[[8]byte](17), newQuick[[8]byte](17))
}

func checkScan[P QuickPrefix](t *testing.T, batch, single *Quick[P]) {
	t.Helper()
	batch.Initialize(nil)
	single.Initialize(nil)
	// Disable dictionary probes so the comparison isolates history matches.
	batch.dict_num_lookups, single.dict_num_lookups = 128, 128
	cache := []int{17}
	const start, sparseAt, spree = 32, 96, 64
	for _, end := range []uint{104, 105, 114, 360, 1130, 4096, 8192} {
		data := pseudoRandom(8192)
		batch.Prepare(false, end, data)
		single.Prepare(false, end, data)
		if end >= 360 {
			copy(data[end-40:], data[end-57:end-40])
		}
		var got, want SearchResult
		next := batch.Scan(nil, data, 8191, cache, start, end, 1024, sparseAt, spree, 0, &got)
		pos := uint(start)
		for pos+8 < end {
			single.FindLongestMatch(nil, data, 8191, cache, pos, end-pos, min(pos, 1024), 0, 0, &want)
			if want.Score != 0 {
				break
			}
			pos++
			if pos > sparseAt {
				stride := SparseStride(pos, sparseAt, spree, 16)
				stop := min(pos+4*stride, end-max(7, stride))
				for pos < stop {
					single.Store(data, 8191, pos)
					pos += stride
				}
			}
		}
		if next != pos || got != want || !slices.Equal(batch.positions, single.positions) || !slices.Equal(batch.short, single.short) {
			t.Fatalf("end %d: scan at %d %+v, individual probes at %d %+v", end, next, got, pos, want)
		}
	}
}

func TestQuickMatchAtEnd(t *testing.T) {
	data := bytes.Repeat([]byte("abcdefgh"), 2)
	for _, kind := range []int{2, 3, 4, 54} {
		h := newHasher(common.HasherParams{Type_: kind})
		h.Initialize(nil)
		var out SearchResult
		h.FindLongestMatch(nil, data, 15, []int{1}, 8, 8, 8, 0, 100, &out)
		if out.Len != 8 || out.Distance != 8 {
			t.Fatalf("H%d: %+v", kind, out)
		}
	}
}
