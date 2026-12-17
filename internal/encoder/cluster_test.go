package encoder

import (
	"testing"

	"github.com/nijaru/brotli/internal/common"
)

func TestClusterContexts(t *testing.T) {
	// Distinct, heavily used symbols force the global pass to merge even
	// when doing so costs bits. Reuse the buffers with sparse contexts too.
	const n = common.MaxNumberOfBlockTypes + 3
	in := make([]common.HistogramDistance, n)
	out := make([]common.HistogramDistance, n)
	ids := make([]uint32, n)
	var w splitWorkspace
	for _, size := range []int{n, 73, 1} {
		clear(in)
		for i := range size {
			if size < n && i%3 == 0 {
				continue
			}
			in[i].Data_[i] = 1000
			in[i].Total_count_ = 1000
		}
		count := distanceModel.clusterContexts(&w, in[:size], out, ids)
		if count == 0 || count > common.MaxNumberOfBlockTypes {
			t.Fatalf("%d contexts: %d types", size, count)
		}
		if size == n && count != common.MaxNumberOfBlockTypes {
			t.Fatalf("forced merge produced %d types", count)
		}
		var seen uint32
		totals := make([]uint, count)
		for i, id := range ids[:size] {
			if id > seen || uint(id) >= count {
				t.Fatalf("noncanonical type %d at %d", id, i)
			}
			if id == seen {
				seen++
			}
			totals[id] += in[i].Total_count_
			if out[id].Data_[i] != in[i].Data_[i] {
				t.Fatalf("lost symbol %d", i)
			}
		}
		if uint(seen) != count {
			t.Fatal("unused type in output")
		}
		for i, total := range totals {
			if out[i].Total_count_ != total {
				t.Fatalf("type %d: got %d, want %d", i, out[i].Total_count_, total)
			}
		}
	}
}
