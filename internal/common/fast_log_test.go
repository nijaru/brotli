package common

import (
	"math"
	"testing"
)

func TestFastLog2TableMatchesMath(t *testing.T) {
	for _, v := range []uint{256, 257, 495, 1024, 2047, 4000, 4095, 4096} {
		if got, want := FastLog2(v), math.Log2(float64(v)); got != want {
			t.Fatalf("FastLog2(%d) = %v, want %v", v, got, want)
		}
	}
}
