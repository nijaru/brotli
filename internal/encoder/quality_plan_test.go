package encoder

import (
	"github.com/nijaru/brotli/internal/common"
	"testing"
)

func TestNewPlan(t *testing.T) {
	for _, tc := range []struct {
		quality, window int
		large           bool
		want            Plan
	}{
		{-1, 9, true, Plan{0, 10, 10, TierQ0, false}},
		{1, 22, false, Plan{1, 22, 22, TierQ1, false}},
		{2, 26, true, Plan{2, 24, 14, TierGeneric, false}},
		{3, 26, true, Plan{3, 26, 14, TierGeneric, true}},
		{4, 22, false, Plan{4, 22, 16, TierGeneric, false}},
		{9, 15, false, Plan{9, 15, 16, TierGeneric, false}},
		{9, 17, false, Plan{9, 17, 17, TierGeneric, false}},
		{10, 99, true, Plan{10, 30, 18, TierZopfli, true}},
		{99, 99, false, Plan{11, 24, 18, TierZopfli, false}},
	} {
		if got := NewPlan(tc.quality, tc.window, tc.large); got != tc.want {
			t.Errorf("plan for %+v: got %+v", tc, got)
		}
	}
}

func TestMatcherSelection(t *testing.T) {
	for _, tc := range []struct {
		window int
		size   uint
		types  [10]int
	}{
		{16, 0, [10]int{2, 3, 4, 40, 40, 41, 41, 42, 10, 10}},
		{22, 1<<20 - 1, [10]int{2, 3, 4, 5, 5, 9, 9, 9, 10, 10}},
		{22, 1 << 20, [10]int{2, 3, 54, 6, 6, 9, 9, 9, 10, 10}},
		{25, 1 << 20, [10]int{2, 35, 55, 65, 65, 65, 65, 65, 10, 10}},
	} {
		for i, want := range tc.types {
			q := i + 2
			got := NewPlan(q, tc.window, tc.window > 24).hasher(tc.size)
			if got.Type_ != want {
				t.Errorf("Q%d window %d size %d: got H%d, want H%d", q, tc.window, tc.size, got.Type_, want)
			}
		}
	}
}

func TestZopfliParams(t *testing.T) {
	for _, tc := range []struct {
		quality            int
		length, candidates uint
	}{{10, 150, 1}, {11, 325, 5}} {
		p := common.EncoderParams{Quality: tc.quality}
		if maxZopfliLen(&p) != tc.length || maxZopfliCandidates(&p) != tc.candidates {
			t.Errorf("unexpected search budget for Q%d", tc.quality)
		}
	}
}
