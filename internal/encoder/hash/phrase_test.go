package hash

import "testing"

func TestPhraseIndexContinuations(t *testing.T) {
	var h phraseIndex[uint32, [8]uint32]
	data := make([]byte, 1024)
	h.Prepare(true, 1024, data)
	copy(data, "name: alice")
	h.StoreRange(data, 1023, 0, 1)
	// Replace the direct candidate repeatedly without displacing the
	// matching continuation from the five-byte index.
	for i := uint(1); i <= 16; i++ {
		pos := 16 * i
		copy(data[pos:], "name")
		data[pos+4] = byte(i)
		h.StoreRange(data, 1023, pos, pos+1)
	}
	var cache [4]int
	for _, tc := range []struct {
		pos              uint
		input            string
		distance, length uint
	}{
		{512, "name=clara", 256, 4},
		{768, "name: alice", 768, 11},
	} {
		copy(data[tc.pos:], tc.input)
		var got SearchResult
		h.FindLongestMatch(nil, data, 1023, cache[:], tc.pos, uint(len(tc.input)), tc.pos, 0, tc.pos, &got)
		if got.Distance != tc.distance || got.Len != tc.length {
			t.Fatalf("%q: got %+v", tc.input, got)
		}
	}
}

func TestScanLiterals(t *testing.T) {
	// The prefix crosses the ring boundary. Mirror its tail as the encoder does.
	data := make([]byte, 64+8)
	for i := range 64 {
		data[i] = byte(i)
	}
	copy(data[62:], []byte{17, 18, 19, 20, 21})
	copy(data[:3], data[64:67])
	var h phraseIndex[uint32, [16]uint32]
	h.Prepare(false, 64, data)
	if got := h.ScanLiterals(data, 63, 12, 62, 63); got != 62 {
		t.Fatalf("scan stopped at %d before limit", got)
	}
	if got := h.ScanLiterals(data, 63, 62, 63, 63); got != 62 {
		t.Fatalf("missed repeated prefix at %d", got)
	}
	a, b := h.keys(data[62:])
	if h.short[a] != 18 || h.long.counts[b] != 1 {
		t.Fatal("scan indexed its stopping position")
	}
	var result SearchResult
	// The full matcher can use the direct four-byte match at the wrap.
	h.FindLongestMatch(nil, data, 63, []int{0, 0, 0, 0}, 62, 5, 62, 0, 62, &result)
	if result.Len < 4 || result.Distance != 45 {
		t.Fatalf("lost scanned history: %+v", result)
	}

	h.Prepare(false, 64, data)
	h.Store(data, 63, 17)
	if got := h.ScanLiterals(data, 63, 62, 63, 44); got != 63 {
		t.Fatalf("stopped at expired prefix: %d", got)
	}
}

func TestPhraseIndexReuse(t *testing.T) {
	var h phraseIndex[uint32, [16]uint32]
	data := make([]byte, 64)
	for _, size := range []uint{1 << 16, 4096, 32768, 1 << 16} {
		h.Prepare(true, size, data)
		if h.short[0] != 0 || h.long.counts[0] != 0 {
			t.Fatal("stale candidates after resize")
		}
		for pos := range uint(16) {
			h.StitchToPreviousBlock(1, pos, data, 63)
		}
		if h.short[0] != 12 || h.long.counts[0] != 12 {
			t.Fatalf("size %d: expected 12 complete prefixes, got %d and %d", size, h.short[0], h.long.counts[0])
		}
	}
}

func TestPhraseIndexDeepRow(t *testing.T) {
	var h phraseIndex[uint32, [32]uint32]
	data := make([]byte, 8192+8)
	h.Prepare(true, 8192, data)
	const mask = 8191
	const oldest = "abcde-oldest-example"
	copy(data, oldest)
	h.StoreRange(data, mask, 0, 1)
	for i := 1; i <= 31; i++ {
		pos := uint(64 * i)
		copy(data[pos:], "abcde-")
		data[pos+6] = byte(i)
		h.StoreRange(data, mask, pos, pos+1)
	}
	const pos = 3000
	copy(data[pos:], oldest)
	var got SearchResult
	h.FindLongestMatch(nil, data, mask, []int{0, 0, 0, 0}, pos, uint(len(oldest)), pos, 0, pos, &got)
	if got.Distance != pos || got.Len != uint(len(oldest)) {
		t.Fatalf("deep row lost oldest continuation: %+v", got)
	}
}
