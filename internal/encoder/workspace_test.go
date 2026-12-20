package encoder

import (
	"testing"

	"github.com/nijaru/brotli/internal/common"
	"github.com/nijaru/brotli/internal/encoder/hash"
)

func TestMatchPageReplay(t *testing.T) {
	// The next search belongs on a new page even if its actual matches
	// would have fit in the unused capacity of the previous page.
	first := make([]hash.BackwardMatch, 2, 4)
	first[0].Distance, first[1].Distance = 1, 2
	pages := [][]hash.BackwardMatch{first, {{Distance: 3}, {Distance: 4}}}
	for range 2 {
		cursor := matchCursor{pages: pages}
		want := uint32(1)
		for _, n := range []byte{0, 1, 1, 0, 2, 0} {
			matches := cursor.take(n)
			if len(matches) != int(n) {
				t.Fatalf("got %d matches, want %d", len(matches), n)
			}
			for _, m := range matches {
				if m.Distance != want {
					t.Fatalf("distance %d, want %d", m.Distance, want)
				}
				want++
			}
		}
	}
}

func TestEncoderWorkspaceRetentionBounds(t *testing.T) {
	w := workspace{
		ringData:      make([]byte, maxPooledEncoderRing+1),
		storage:       make([]byte, maxPooledEncoderStorage+1),
		commands:      make([]Command, maxPooledEncoderCommands+1),
		zopfliMatches: make([][]hash.BackwardMatch, maxPooledMatchPages+1),
		largeTable:    make([]uint32, 64),
		hasher:        nil,
	}
	w.trim()
	if w.ringData != nil || w.storage != nil || w.commands != nil || w.zopfliMatches != nil {
		t.Fatal("oversized workspace buffers were retained")
	}
	if w.largeTable == nil {
		t.Fatal("small workspace buffers were discarded")
	}

	mb := MetaBlockSplit{
		Literal_split:            BlockSplit{Types: make([]byte, maxRetainedSplitBlocks+1)},
		Command_split:            BlockSplit{Lengths: make([]uint32, maxRetainedSplitBlocks+1)},
		Literal_histograms:       make([]common.HistogramLiteral, maxRetainedLiteralHistograms+1),
		Literal_histograms_temp:  make([]common.HistogramLiteral, maxRetainedLiteralHistograms+1),
		Command_histograms:       make([]common.HistogramCommand, maxRetainedCommandHistograms+1),
		Distance_histograms:      make([]common.HistogramDistance, maxRetainedDistanceHistograms+1),
		Distance_histograms_temp: make([]common.HistogramDistance, maxRetainedDistanceHistograms+1),
	}
	mb.trim()
	if mb.Literal_split.Types != nil || mb.Command_split.Lengths != nil ||
		mb.Literal_histograms != nil || mb.Literal_histograms_temp != nil ||
		mb.Command_histograms != nil || mb.Distance_histograms != nil ||
		mb.Distance_histograms_temp != nil {
		t.Fatal("oversized metablock buffers were retained")
	}
}
