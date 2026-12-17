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
		if got := preferFastIndex(tc.data, uint(len(tc.data))); got != tc.want {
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
	if h.Common().layout != layoutFast {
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
	if h.Common().layout != layoutFast {
		t.Fatal("fast layout did not return for high-entropy input")
	}

	// A multi-block stream keeps the first block's choice even if later
	// blocks look different, and releases it on the next stream.
	const block = 64 << 10
	var blocks Handle
	HasherSetup(&blocks, &p, fast[:block], 0, block, false)
	if blocks.Common().layout != layoutFast {
		t.Fatal("first block did not select fast layout")
	}
	HasherReset(blocks)
	HasherSetup(&blocks, &p, normal[:block], block, block, true)
	if blocks.Common().layout != layoutFast {
		t.Fatal("multi-block stream changed layout")
	}
	HasherReset(blocks)
	HasherSetup(&blocks, &p, normal[:block], 0, block, true)
	if blocks.Common().layout != layoutDefault {
		t.Fatal("new stream kept previous adaptive layout")
	}
}

func TestAdaptiveDualLayoutReuse(t *testing.T) {
	const size = 96 << 10
	fast := adaptiveSample(true, size)
	normal := adaptiveSample(false, size)
	p := common.EncoderParams{Hasher: common.HasherParams{Type_: DualIndex, Block_bits: 3, Bucket_bits: 15, Num_last_distances_to_check: 4}}
	var h Handle
	HasherSetup(&h, &p, fast, 0, size, true)
	if h.Common().layout != layoutFast {
		t.Fatal("high-entropy input did not select fast dual layout")
	}
	if _, ok := h.(*dualIndex[uint32, [4]uint32, [4]uint32]); !ok {
		t.Fatalf("unexpected fast dual matcher %T", h)
	}
	HasherReset(h)
	HasherSetup(&h, &p, normal, 0, size, true)
	if h.Common().layout != layoutDefault {
		t.Fatal("text input did not restore default dual layout")
	}
	if _, ok := h.(*dualIndex[uint32, [8]uint32, [8]uint32]); !ok {
		t.Fatalf("unexpected default dual matcher %T", h)
	}
	HasherReset(h)
	HasherSetup(&h, &p, fast[:64<<10], 0, 64<<10, false)
	if h.Common().layout != layoutFast {
		t.Fatal("first block did not select fast dual layout")
	}
	saved := h
	HasherReset(h)
	HasherSetup(&h, &p, normal[:64<<10], 64<<10, 64<<10, true)
	if h != saved || h.Common().layout != layoutFast {
		t.Fatal("multi-block dual stream changed layout")
	}
}

func TestAdaptiveQ5Layout(t *testing.T) {
	const size = 96 << 10
	fast := adaptiveSample(true, size)
	normal := adaptiveSample(false, size)
	p := common.EncoderParams{Hasher: common.HasherParams{Type_: PhraseIndex, Block_bits: 3, Num_last_distances_to_check: 4}}
	var h Handle
	HasherSetup(&h, &p, fast, 0, size, true)
	if h.Common().layout != layoutFast {
		t.Fatal("high-entropy Q5 input did not select fast layout")
	}
	if _, ok := h.(*phraseIndex[uint32, [4]uint32]); !ok {
		t.Fatalf("unexpected Q5 fast layout %T", h)
	}
	HasherReset(h)
	HasherSetup(&h, &p, normal, 0, size, true)
	if h.Common().layout != layoutDefault {
		t.Fatal("normal Q5 input did not restore default layout")
	}
	if _, ok := h.(*phraseIndex[uint32, [8]uint32]); !ok {
		t.Fatalf("unexpected Q5 default layout %T", h)
	}
}
