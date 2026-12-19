package encoder

import (
	"testing"

	"github.com/nijaru/brotli/internal/common"
	"github.com/nijaru/brotli/internal/encoder/hash"
)

func TestEncoderWorkspaceRetentionBounds(t *testing.T) {
	w := workspace{
		ringData:      make([]byte, maxPooledEncoderRing+1),
		storage:       make([]byte, maxPooledEncoderStorage+1),
		commands:      make([]Command, maxPooledEncoderCommands+1),
		zopfliMatches: make([]hash.BackwardMatch, maxPooledZopfliMatches+1),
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
