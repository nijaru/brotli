package hash

import (
	"bytes"
	"math/bits"
	"math/rand"
	"reflect"
	"testing"

	"github.com/nijaru/brotli/internal/common"
)

func TestStitchHistory(t *testing.T) {
	data := pseudoRandom(128)
	for _, typ := range []int{2, 3, 4, 54, 5, 6, 40, 41, 42, PhraseIndex, DualIndex} {
		p := common.EncoderParams{Quality: 6, Hasher: common.HasherParams{Type_: typ, Bucket_bits: 10, Block_bits: 4, Hash_len: 5}}
		makeIndex := func() Matcher {
			h := newHasher(p.Hasher)
			h.Common().params = p.Hasher
			h.Initialize(&p)
			h.Prepare(false, 64, data)
			return h
		}
		got, want := makeIndex(), makeIndex()
		// Include complete blocks as well as prefixes split across several flushes.
		var pos uint
		for _, size := range []uint{1, 2, 1, 3, 1, 17, 2, 1, 16} {
			stitch(got, size, pos, data, 127)
			if size >= got.StoreLookahead() {
				got.StoreRange(data, 127, pos, pos+size-got.StoreLookahead()+1)
			}
			pos += size
		}
		want.StoreRange(data, 127, 0, pos-want.StoreLookahead()+1)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("matcher %d: stitched history differs from uninterrupted insertion", typ)
		}
	}
}

func TestIndexPositionWidth(t *testing.T) {
	const size = 1 << 16
	data := pseudoRandom(size + 1)
	for _, typ := range []int{PhraseIndex, DualIndex} {
		bits := []int{4, 5}
		if typ == DualIndex {
			bits = append(bits, 6)
		}
		for _, blockBits := range bits {
			p := common.EncoderParams{Hasher: common.HasherParams{Type_: typ, Block_bits: blockBits, Bucket_bits: 10, Num_last_distances_to_check: 4}}
			for _, next := range []struct {
				size  uint
				final bool
			}{{size + 1, true}, {64, false}} {
				var h Handle
				HasherSetup(&h, &p, data, 0, size, true)
				if !h.Common().compact {
					t.Fatalf("index %d did not select compact positions", typ)
				}
				compact := h
				HasherReset(h)
				HasherSetup(&h, &p, data, 0, next.size, next.final)
				if h == compact || h.Common().compact {
					t.Fatalf("index %d kept compact positions for size %d final=%v", typ, next.size, next.final)
				}
				wide := h
				HasherReset(h)
				HasherSetup(&h, &p, data, 0, size, true)
				if h != wide {
					t.Fatalf("index %d discarded reusable wide storage", typ)
				}
			}
		}
	}
}

func TestLiteralScanHistory(t *testing.T) {
	// Each position must enter the index exactly once, even when a scan
	// hands control back to the parser early. Use small tables to force
	// collisions and repeated passes through the circular rows.
	data := pseudoRandom(4096)
	copy(data[3000:], data[2900:3000])
	for _, p := range []common.HasherParams{
		{Type_: 5, Bucket_bits: 6, Block_bits: 4},
		{Type_: 6, Bucket_bits: 6, Block_bits: 5, Hash_len: 5},
		{Type_: DualIndex, Bucket_bits: 6, Block_bits: 3},
		{Type_: DualIndex, Bucket_bits: 6, Block_bits: 5},
		{Type_: DualIndex, Bucket_bits: 6, Block_bits: 6},
	} {
		makeIndex := func() Handle {
			h := newHasher(p)
			h.Common().params = p
			h.Initialize(&common.EncoderParams{Hasher: p})
			h.Prepare(false, 0, data)
			return h
		}
		h, want := makeIndex(), makeIndex()
		scanner := h.(interface {
			ScanLiterals([]byte, uint, uint, uint, uint) uint
		})
		const mask = 4095
		hit := false
		for pos := uint(0); pos < 4088; {
			stop := min(pos+97, 4088)
			next := scanner.ScanLiterals(data, mask, pos, stop, 512)
			if next < pos || next > stop {
				t.Fatalf("H%d: scan returned %d outside [%d,%d]", p.Type_, next, pos, stop)
			}
			want.StoreRange(data, mask, pos, next)
			if !reflect.DeepEqual(h, want) {
				t.Fatalf("H%d: history differs at %d", p.Type_, next)
			}
			if next < stop {
				hit = true
				h.StoreRange(data, mask, next, next+1)
				want.StoreRange(data, mask, next, next+1)
				next++
			}
			pos = next
		}
		if !hit {
			t.Fatalf("H%d: never resumed full search", p.Type_)
		}
	}
}

func TestRecentGroups(t *testing.T) {
	// Compare filtered probes against a fully expanded, unfiltered cache.
	// Include wraparound, invalid offsets and equal-length scoring ties.
	rng := rand.New(rand.NewSource(52))
	const mask = 127
	var data [mask + 1 + 16]byte
	for trial := range 10000 {
		alphabet := 1 << rng.Intn(9)
		for i := range data[:mask+1] {
			data[i] = byte(rng.Intn(alphabet))
		}
		copy(data[mask+1:], data[:16])
		pos := uint(rng.Intn(256))
		limit := uint(2 + rng.Intn(15))
		back := min(pos, uint(rng.Intn(128)))
		best := uint(rng.Intn(int(limit)))
		a, b := 1+rng.Intn(130), 1+rng.Intn(130)
		expanded := [16]int{a, b, 4, 11, a - 1, a + 1, a - 2, a + 2, a - 3, a + 3, b - 1, b + 1, b - 2, b + 2, b - 3, b + 3}
		for _, count := range []int{4, 10, 16} {
			var got, want SearchResult
			n := checkRecent(data[:], mask, expanded[:4:4], count, pos, limit, back, best, &got)
			m := checkGroup(data[:], mask, expanded[:count], 0, pos, limit, back, best, &want)
			if n != m || got != want {
				t.Fatalf("trial %d count %d: got %+v (%d), want %+v (%d)", trial, count, got, n, want, m)
			}
		}
	}
}

func TestBucketSearchImprovesMatch(t *testing.T) {
	// The newest candidate matches four bytes, the next eight, and the
	// oldest twelve. Each improvement moves the probe to a different byte.
	data := make([]byte, 64)
	copy(data, "abcdefghijkl")
	copy(data[16:], "abcdefgh")
	copy(data[32:], "abcd")
	copy(data[48:], "abcdefghijkl")
	for _, typ := range []int{5, 6} {
		h := newHasher(common.HasherParams{Type_: typ})
		params := common.HasherParams{Bucket_bits: 8, Block_bits: 2, Hash_len: 4}
		h.Common().params = params
		h.Initialize(&common.EncoderParams{Hasher: params})
		for _, pos := range []uint{0, 16, 32} {
			h.Store(data, 63, pos)
		}
		var got SearchResult
		h.FindLongestMatch(nil, data, 63, nil, 48, 12, 48, 0, 48, &got)
		if got.Len != 12 || got.Distance != 48 {
			t.Errorf("H%d: got length %d, distance %d; want 12, 48", typ, got.Len, got.Distance)
		}
	}
}

func BenchmarkStoreRangeH5(b *testing.B) {
	params := &common.EncoderParams{
		Hasher: common.HasherParams{
			Bucket_bits: 15,
			Block_bits:  7,
		},
	}

	h := &h5{}
	h.params = params.Hasher
	h.Initialize(params)

	data := pseudoRandom(1 << 20)
	mask := uint(len(data) - 1)

	h.Prepare(false, uint(len(data)), data)

	b.ReportAllocs()
	b.SetBytes(int64(len(data) - 64))
	b.ResetTimer()

	for b.Loop() {
		h.StoreRange(data, mask, 0, uint(len(data)-64))
	}
}

func BenchmarkStoreRangeH6(b *testing.B) {
	params := &common.EncoderParams{
		Hasher: common.HasherParams{
			Bucket_bits: 15,
			Block_bits:  4,
		},
	}

	h := &h6{}
	h.params = params.Hasher
	h.Initialize(params)

	data := pseudoRandom(1 << 20)
	mask := uint(len(data) - 1)

	h.Prepare(false, uint(len(data)), data)

	b.ReportAllocs()
	b.SetBytes(int64(len(data) - 64))
	b.ResetTimer()

	for b.Loop() {
		h.StoreRange(data, mask, 0, uint(len(data)-64))
	}
}

// pseudoRandom returns deterministic pseudo-random data so the benchmark
// touches the full bucket table, matching real encode working sets.
func pseudoRandom(n int) []byte {
	rng := rand.New(rand.NewSource(0xB10721))
	data := make([]byte, n)
	rng.Read(data)
	return data
}

func BenchmarkStoreRangeForgetful(b *testing.B) {
	// Small-window Q7/Q8: 1 bank, 16-bit slot index, 15-bit buckets.
	h := &hashForgetfulChain{
		bucketBits: 15,
		numBanks:   1,
		bankBits:   16,
	}
	params := &common.EncoderParams{Quality: 7}
	h.Initialize(params)

	data := pseudoRandom(1 << 20)
	mask := uint(len(data) - 1)

	h.Prepare(false, uint(len(data)), data)

	b.ReportAllocs()
	b.SetBytes(int64(len(data) - 64))
	b.ResetTimer()

	for b.Loop() {
		h.StoreRange(data, mask, 0, uint(len(data)-64))
	}
}

// TestStoreRangeParity verifies the unrolled StoreRange produces identical
// table state (num[] and buckets[]) to sequential Store calls.
func TestStoreRangeParity(t *testing.T) {
	for name, params := range map[string]common.HasherParams{
		"depth128": {Bucket_bits: 15, Block_bits: 7},
		"depth16":  {Bucket_bits: 15, Block_bits: 4},
	} {
		params := params
		e := &common.EncoderParams{Hasher: params}

		for _, tc := range []struct {
			name string
			data []byte
		}{
			{"random", pseudoRandom(1 << 16)},
			{"allSame", bytes.Repeat([]byte{0x41}, 1<<10)},
			{"periodic", bytes.Repeat([]byte("abcdefghij"), 128)},
			{"shortOdd", bytes.Repeat([]byte("xyz"), 501)}, // odd length, tail path
		} {
			tc := tc
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				for _, ht := range []struct {
					name string
					new  func() Handle
					same func(a, b Handle) bool
				}{
					{"h5", newH5ForTest, sameH5},
					{"h6", newH6ForTest, sameH6},
				} {
					t.Run(ht.name, func(t *testing.T) {
						ref := ht.new()
						got := ht.new()
						ref.Initialize(e)
						got.Initialize(e)
						ref.Prepare(false, uint(len(tc.data)), tc.data)
						got.Prepare(false, uint(len(tc.data)), tc.data)

						// Realistic ring-buffer mask: next power of two minus one.
						mask := (uint(1) << uint(bits.Len(uint(len(tc.data)-1)))) - 1
						end := uint(len(tc.data) - 64)
						var i uint
						for i = 0; i < end; i++ {
							ref.Store(tc.data, mask, i)
						}
						got.StoreRange(tc.data, mask, 0, end)
						if !ht.same(ref, got) {
							t.Fatalf("table state differs after StoreRange")
						}
					})
				}
			})
		}
	}
}

// TestForgetfulChainStoreRangeParity verifies the unrolled StoreRange
// produces identical table state to sequential Store calls, including the
// 512-bank small-window Q9 configuration where lanes can share a bank.
func TestForgetfulChainStoreRangeParity(t *testing.T) {
	for _, cfg := range []struct {
		name     string
		numBanks uint
		bankBits uint
	}{
		{"Q7-oneBank", 1, 16},
		{"Q9-512Banks", 512, 9},
	} {
		cfg := cfg
		t.Run(cfg.name, func(t *testing.T) {
			for _, data := range [][]byte{
				pseudoRandom(1 << 16),
				bytes.Repeat([]byte{0x41}, 1<<10),
				bytes.Repeat([]byte("abcdefghij"), 128),
			} {
				ref := &hashForgetfulChain{bucketBits: 15, numBanks: cfg.numBanks, bankBits: cfg.bankBits}
				got := &hashForgetfulChain{bucketBits: 15, numBanks: cfg.numBanks, bankBits: cfg.bankBits}
				params := &common.EncoderParams{Quality: 7}
				ref.Initialize(params)
				got.Initialize(params)
				ref.Prepare(false, uint(len(data)), data)
				got.Prepare(false, uint(len(data)), data)

				mask := (uint(1) << uint(bits.Len(uint(len(data)-1)))) - 1
				end := uint(len(data) - 64)
				var i uint
				for i = 0; i < end; i++ {
					ref.Store(data, mask, i)
				}
				got.StoreRange(data, mask, 0, end)
				if !sameForgetfulChain(ref, got) {
					t.Fatalf("table state differs after StoreRange (numBanks=%d)", cfg.numBanks)
				}
			}
		})
	}
}

func sameForgetfulChain(a, b *hashForgetfulChain) bool {
	if !bytes.Equal(a.tiny_hash[:], b.tiny_hash[:]) {
		return false
	}
	for i := range a.addr {
		if a.addr[i] != b.addr[i] || a.head[i] != b.head[i] {
			return false
		}
	}
	for i := range a.free_slot_idx {
		if a.free_slot_idx[i] != b.free_slot_idx[i] {
			return false
		}
	}
	for bank := range a.banks {
		for i := range a.banks[bank] {
			if a.banks[bank][i] != b.banks[bank][i] {
				return false
			}
		}
	}
	return true
}

func newH5ForTest() Handle { return &h5{} }
func newH6ForTest() Handle { return &h6{} }

func sameH5(a, b Handle) bool {
	x, y := a.(*h5), b.(*h5)
	return sameTables(x.num, y.num, x.buckets, y.buckets)
}

func sameH6(a, b Handle) bool {
	x, y := a.(*h6), b.(*h6)
	return sameTables(x.num, y.num, x.buckets, y.buckets)
}

func sameTables(n1, n2 []uint16, b1, b2 []uint32) bool {
	for i := range n1 {
		if n1[i] != n2[i] {
			return false
		}
	}
	for i := range b1 {
		if b1[i] != b2[i] {
			return false
		}
	}
	return true
}
