package common

import (
	"crypto/sha256"
	"fmt"
	"testing"
)

func TestContextTables(t *testing.T) {
	// All 2048 entries in wire mode order, from the original Brotli LUT.
	const want = "0e4abc034ef46244934d117f15876cd477d0fb2ac94a023093338e72e37f7ad9"
	h := sha256.New()
	for mode := range contextTables {
		h.Write(GetContextLUT(mode)[:])
	}
	if got := fmt.Sprintf("%x", h.Sum(nil)); got != want {
		t.Fatalf("context table digest %s, want %s", got, want)
	}
}

func TestMostlyUTF8(t *testing.T) {
	for _, tc := range []struct {
		text string
		want bool
	}{
		{"", false}, {"abc\x00", false}, {"abcd\x00", true},
		{"météo", true}, {"\xef\xbf\xbd", true}, {"\xed\xa0\x80", false},
		{"\xf0\x9f\x8d\x8e", true}, {"abc\xe2\x82", false},
	} {
		if got := IsMostlyUTF8([]byte(tc.text), 0, ^uint(0), uint(len(tc.text))); got != tc.want {
			t.Errorf("%q: got %t, want %t", tc.text, got, tc.want)
		}
	}
	// The two-byte rune starts at the final byte of the ring.
	ring := []byte("\xa9ab\xc3\xa9ab")
	if !IsMostlyUTF8(ring, 3, 3, 4) || IsMostlyUTF8(ring, 3, 3, 1) {
		t.Fatal("misclassified a wrapped or truncated rune")
	}
}
