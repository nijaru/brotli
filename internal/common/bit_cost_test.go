package common

import (
	"math"
	"testing"
)

func TestSimpleTreeCosts(t *testing.T) {
	for _, width := range []int{NumLiteralSymbols, NumCommandSymbols, NumDistanceSymbols} {
		for _, tc := range []struct {
			bins []uint32
			bits float64
		}{
			{nil, 12}, {[]uint32{63}, 12}, {[]uint32{1, 4}, 20 + 5},
			{[]uint32{2, 9, 1}, 28 + 15}, {[]uint32{4, 4, 4, 4}, 37 + 32},
			{[]uint32{1, 3, 1, 8}, 37 + 20},
		} {
			a := make([]uint32, width)
			copy(a, tc.bins)
			var total uint
			for _, n := range a {
				total += uint(n)
			}
			if got := PopulationCost(a, total); got != tc.bits {
				t.Fatalf("width %d %v: cost %v, want %v", width, tc.bins, got, tc.bits)
			}
		}
	}
}

func TestPopulationTreeOverhead(t *testing.T) {
	var compact, spread, dense [256]uint32
	for i := range 8 {
		compact[i] = 8
		spread[30*i] = 8
	}
	for i := range 64 {
		dense[i] = 1
	}
	overhead := func(bins []uint32) float64 { return PopulationCost(bins, 64) - ShannonEntropy(bins) }
	if overhead(compact[:]) >= overhead(spread[:]) {
		t.Fatal("missing internal zero-run cost")
	}
	if overhead(compact[:]) >= overhead(dense[:]) {
		t.Fatal("tree cost ignored symbols after the fifth")
	}
}

func TestMergedPopulationCost(t *testing.T) {
	var a, b, sum [NumDistanceSymbols]uint32
	var total uint
	for i := range a {
		if i%11 == 0 {
			a[i] = uint32(i * 3)
		}
		if i%17 == 0 {
			b[i] = uint32(i + 1)
		}
		sum[i] = a[i] + b[i]
		total += uint(sum[i])
	}
	got := MergedPopulationCost(a[:], b[:], total)
	if want := PopulationCost(sum[:], total); got != want {
		t.Fatalf("merged %g, materialized %g", got, want)
	}
	if e := ShannonEntropy(sum[:]); math.IsNaN(e) || e <= 0 || e >= got {
		t.Fatalf("entropy %g, tree plus payload %g", e, got)
	}
}
