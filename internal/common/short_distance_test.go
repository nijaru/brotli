package common

import "testing"

func TestNearPair(t *testing.T) {
	// Compare every pair against a scalar search, including adjacent
	// zero and one bytes that can propagate borrows between lanes.
	for _, data := range [][8]byte{
		{0, 1, 2, 3, 4, 5, 6, 7},
		{0, 0, 1, 1, 0, 1, 0, 0},
		{255, 128, 127, 0, 255, 254, 255, 255},
	} {
		for pair := range 1 << 16 {
			a, b := byte(pair), byte(pair>>8)
			want := false
			for i := range 7 {
				if i != 3 && data[i] == a && data[i+1] == b {
					want = true
				}
			}
			if NearPair(data[:], 3, 7, a, b) != want {
				t.Fatalf("%x: pair %02x%02x, want %t", data, a, b, want)
			}
		}
	}
}
