package hash

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/nijaru/brotli/internal/common"
)

func (h *quickTable) tableForTest() *quickTable { return h }

func TestQuickSlidingRows(t *testing.T) {
	data := pseudoRandom(4096 + 8)
	for _, tc := range []struct {
		kind                int
		bits, width, prefix uint
	}{{2, 16, 1, 5}, {3, 16, 2, 5}, {4, 17, 4, 5}, {54, 20, 4, 7}} {
		h := newHasher(common.HasherParams{Type_: tc.kind})
		h.Initialize(nil)
		q := h.(interface{ tableForTest() *quickTable }).tableForTest()
		// Include a physical wrap and a partially filled rotation group.
		h.StoreRange(data, 4095, 4077, 4351)
		want := make(map[uint]uint32)
		for i := uint(4077); i < 4351; i++ {
			word := binary.LittleEndian.Uint64(data[i&4095:])
			key := uint((word << (64 - 8*tc.prefix)) * kHashMul64 >> (64 - tc.bits))
			want[key+(i>>3)%tc.width] = uint32(i)
		}
		for slot, pos := range want {
			if q.positions[slot] != pos {
				t.Fatalf("H%d slot %d: got %d, want %d", tc.kind, slot, q.positions[slot], pos)
			}
		}
		h.Prepare(true, 255, data)
		for i := range 255 {
			key := q.key(data[i:])
			for _, pos := range q.positions[key : key+tc.width] {
				if pos != 0 {
					t.Fatalf("H%d stale partial row", tc.kind)
				}
			}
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
