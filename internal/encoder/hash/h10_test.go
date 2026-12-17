package hash

import (
	"testing"

	"github.com/nijaru/brotli/internal/common"
)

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
