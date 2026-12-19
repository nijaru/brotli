package common

import (
	"crypto/sha256"
	"fmt"
	"testing"
)

func TestRFCTransforms(t *testing.T) {
	// Google Brotli 1.2.1, BrotliTransformDictionaryWord, in length,
	// dictionary index, transform order. Include a length byte after each
	// result so adjacent transforms cannot mask a boundary error.
	const want = "153246659be460a7d3f4800141deaa9b050503aad347f8a0fcf7235a1945a80e"
	d := GetDictionary()
	h := sha256.New()
	for length := 4; length <= 24; length++ {
		for id := 0; id < 1<<d.Size_bits_by_length[length]; id++ {
			word := d.Data[int(d.Offsets_by_length[length])+length*id:]
			for i := range NumTransforms {
				var dst [MaxStaticDictionaryMatchLen + 1]byte
				n := TransformDictionaryWord(dst[:], word, length, i)
				dst[n] = byte(n)
				h.Write(dst[:n+1])
			}
		}
	}
	if got := fmt.Sprintf("%x", h.Sum(nil)); got != want {
		t.Fatalf("dictionary transform digest %s, want %s", got, want)
	}
}
