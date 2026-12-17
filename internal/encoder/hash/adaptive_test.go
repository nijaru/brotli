package hash

import (
	"bytes"
	"math/rand"
	"testing"

	"github.com/nijaru/brotli/internal/common"
)

func adaptiveSample(highEntropy bool, size int) []byte {
	if !highEntropy {
		word := []byte("the quick brown fox jumps over the lazy dog; ")
		return bytes.Repeat(word, size/len(word)+1)[:size]
	}
	rng := rand.New(rand.NewSource(7))
	data := make([]byte, size)
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	// Framing plus a broad alphabet resembles the high-entropy records
	// where a wider key space lowers probe cost without hurting density.
	for i := 0; i < size; i++ {
		if i%96 == 0 {
			copy(data[i:], `{"integrity":"sha512-`)
		}
		data[i] = alphabet[rng.Intn(len(alphabet))]
	}
	return data
}

func TestPreferFastPhrase(t *testing.T) {
	const size = 96 << 10
	for _, tc := range []struct {
		name string
		data []byte
		want bool
	}{
		{"text", adaptiveSample(false, size), false},
		{"structured-random", adaptiveSample(true, size), true},
		{"uniform-random", func() []byte {
			data := make([]byte, size)
			rand.New(rand.NewSource(11)).Read(data)
			return data
		}(), false},
		{"mixed", func() []byte {
			data := adaptiveSample(false, size)
			copy(data[size/2:], adaptiveSample(true, size/2))
			return data
		}(), false},
	} {
		if got := preferFastPhrase(tc.data, uint(len(tc.data))); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestAdaptiveLayoutReuse(t *testing.T) {
	const size = 96 << 10
	fast := adaptiveSample(true, size)
	normal := adaptiveSample(false, size)
	p := common.EncoderParams{Hasher: common.HasherParams{Type_: PhraseIndex, Block_bits: 4, Num_last_distances_to_check: 4}}
	var h Handle
	HasherSetup(&h, &p, fast, 0, size, true)
	if h.Common().layout != layoutPhraseFast {
		t.Fatal("high-entropy input did not select fast phrase layout")
	}
	first := h
	HasherReset(h)
	HasherSetup(&h, &p, fast, 0, size, true)
	if h != first {
		t.Fatal("matching layout did not reuse matcher")
	}
	HasherReset(h)
	HasherSetup(&h, &p, normal, 0, size, true)
	if h.Common().layout != layoutDefault {
		t.Fatal("text input did not restore default layout")
	}
	HasherReset(h)
	HasherSetup(&h, &p, fast, 0, size, true)
	if h.Common().layout != layoutPhraseFast {
		t.Fatal("fast layout did not return for high-entropy input")
	}

	// A multi-block stream keeps the first block's choice even if later
	// blocks look different, and releases it on the next stream.
	const block = 64 << 10
	var blocks Handle
	HasherSetup(&blocks, &p, fast[:block], 0, block, false)
	if blocks.Common().layout != layoutPhraseFast {
		t.Fatal("first block did not select fast layout")
	}
	HasherReset(blocks)
	HasherSetup(&blocks, &p, normal[:block], block, block, true)
	if blocks.Common().layout != layoutPhraseFast {
		t.Fatal("multi-block stream changed layout")
	}
	HasherReset(blocks)
	HasherSetup(&blocks, &p, normal[:block], 0, block, true)
	if blocks.Common().layout != layoutDefault {
		t.Fatal("new stream kept previous adaptive layout")
	}
}
