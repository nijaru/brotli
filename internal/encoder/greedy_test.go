package encoder

import (
	"slices"
	"testing"

	"github.com/nijaru/brotli/internal/common"
)

func TestGreedyContextReuse(t *testing.T) {
	var split BlockSplit
	var rows []common.HistogramLiteral
	// Alternate disjoint two-symbol populations within each context to
	// force A/B/A, then extend A twice and finish on an exact boundary.
	run := func() {
		g := newGreedy(literalModel.histogramOps, &split, rows, 2, 256, 512, 400)
		for _, base := range []uint{0, 8, 0, 0, 0} {
			for i := range 512 {
				ctx := i % 2
				common.HistogramAddLiteral(&g.rows[len(g.rows)-2+ctx], base+uint(i%4))
				g.advance()
			}
		}
		rows = g.finish()
	}
	run()
	if allocs := testing.AllocsPerRun(10, run); allocs != 0 {
		t.Fatalf("warm split: %g allocations", allocs)
	}
	if !slices.Equal(split.Types, []byte{0, 1, 0}) || !slices.Equal(split.Lengths, []uint32{512, 512, 1536}) {
		t.Fatalf("unexpected split %+v", split)
	}
	if len(rows) != 4 {
		t.Fatalf("got %d histograms", len(rows))
	}
	for i, h := range rows {
		want := uint(1024)
		if i >= 2 {
			want = 256
		}
		if h.Total_count_ != want {
			t.Fatalf("row %d: %d symbols, want %d", i, h.Total_count_, want)
		}
	}
}

func TestGreedyTypeLimit(t *testing.T) {
	var split BlockSplit
	const contexts = maxStaticContexts
	g := newGreedy(literalModel.histogramOps, &split, nil, contexts, 256, 512, 400)
	for block := range 30 {
		for i := range 512 {
			common.HistogramAddLiteral(&g.rows[len(g.rows)-contexts], uint(2*block+i%2))
			g.advance()
		}
	}
	rows := g.finish()
	if split.Num_types != common.MaxNumberOfBlockTypes/contexts || len(rows) != int(split.Num_types)*contexts {
		t.Fatalf("%d types, %d rows", split.Num_types, len(rows))
	}
	var count uint
	for i := range rows {
		count += rows[i].Total_count_
	}
	if count != 30*512 {
		t.Fatalf("got %d symbols", count)
	}
}
