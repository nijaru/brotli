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

func TestIndexLayout(t *testing.T) {
	const size = 96 << 10
	for _, tc := range []struct {
		name string
		data []byte
		want uint8
	}{
		{"text", adaptiveSample(false, size), layoutWide},
		{"structured-random", adaptiveSample(true, size), layoutFast},
		{"uniform-random", func() []byte {
			data := make([]byte, size)
			rand.New(rand.NewSource(11)).Read(data)
			return data
		}(), layoutDefault},
		{"mixed", func() []byte {
			data := adaptiveSample(false, size)
			copy(data[size/2:], adaptiveSample(true, size/2))
			return data
		}(), layoutWide},
	} {
		if got := chooseIndexLayout(tc.data, uint(len(tc.data))); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestPhraseReuseAcrossSizes(t *testing.T) {
	data := adaptiveSample(false, 64<<10)
	for _, bits := range []int{4, 5} { // Q5 and Q6
		p := common.EncoderParams{Hasher: common.HasherParams{Type_: PhraseIndex, Block_bits: bits}}
		var h Handle
		// A full non-final block selects wide keys and 32-bit positions.
		HasherSetup(&h, &p, data, 0, uint(len(data)), false)
		wide := h
		for _, size := range []uint{256, 1024, 8192, 65536} {
			HasherReset(h)
			final := size < 65536
			HasherSetup(&h, &p, data[:size], 0, size, final)
			want := uint8(layoutWide)
			if final {
				want = layoutDefault
			}
			if h != wide || h.Common().layout != want {
				t.Fatalf("block bits %d, size %d: reuse=%t layout=%d, want reuse with layout %d", bits, size, h == wide, h.Common().layout, want)
			}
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
	if h.Common().layout != layoutWide {
		t.Fatal("text input did not select wide layout")
	}
	if shot, ok := h.(*phraseIndex[uint32, [16]uint32]); !ok || shot.shift != 16 {
		t.Fatalf("unexpected wide phrase layout %T", h)
	}
	HasherReset(h)
	HasherSetup(&h, &p, fast, 0, size, true)
	if h.Common().layout != layoutFast {
		t.Fatal("fast layout did not return for high-entropy input")
	}

	// A multi-block stream keeps the first block's choice even if later
	// blocks look different, and releases it on the next stream.
	const block = 65 << 10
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
	if blocks.Common().layout != layoutWide {
		t.Fatal("new stream did not select wide layout")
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
	if h.Common().layout != layoutWide {
		t.Fatal("normal Q5 input did not select wide layout")
	}
	if _, ok := h.(*phraseIndex[uint32, [8]uint32]); !ok {
		t.Fatalf("unexpected Q5 default layout %T", h)
	}
}

func TestAdaptiveQ6Layout(t *testing.T) {
	const size = 96 << 10
	fast := adaptiveSample(true, size)
	normal := adaptiveSample(false, size)
	p := common.EncoderParams{Hasher: common.HasherParams{Type_: PhraseIndex, Block_bits: 5, Num_last_distances_to_check: 4}}
	var h Handle
	HasherSetup(&h, &p, fast, 0, size, true)
	if h.Common().layout != layoutFast {
		t.Fatal("high-entropy Q6 input did not select fast layout")
	}
	if _, ok := h.(*phraseIndex[uint32, [16]uint32]); !ok {
		t.Fatalf("unexpected Q6 fast layout %T", h)
	}
	HasherReset(h)
	HasherSetup(&h, &p, normal, 0, size, true)
	if h.Common().layout != layoutWide {
		t.Fatal("normal Q6 input did not select wide layout")
	}
	if _, ok := h.(*phraseIndex[uint32, [32]uint32]); !ok {
		t.Fatalf("unexpected Q6 wide layout %T", h)
	}
}

func TestAdaptiveDualQ9Layout(t *testing.T) {
	const size = 96 << 10
	fast := adaptiveSample(true, size)
	normal := adaptiveSample(false, size)
	p := common.EncoderParams{Hasher: common.HasherParams{Type_: DualIndex, Block_bits: 6, Bucket_bits: 15, Num_last_distances_to_check: 16}}
	var h Handle
	HasherSetup(&h, &p, fast, 0, size, true)
	if h.Common().layout != layoutFast {
		t.Fatal("high-entropy Q9 input did not select fast layout")
	}
	if _, ok := h.(*dualIndex[uint32, [16]uint32, [32]uint32]); !ok {
		t.Fatalf("unexpected Q9 fast layout %T", h)
	}
	HasherReset(h)
	HasherSetup(&h, &p, normal, 0, size, true)
	if h.Common().layout != layoutDefault {
		t.Fatal("text input did not restore default dual layout")
	}
	if _, ok := h.(*dualIndex[uint32, [32]uint32, [64]uint32]); !ok {
		t.Fatalf("unexpected Q9 default layout %T", h)
	}
}
