package hash

import (
	"encoding/binary"

	"github.com/nijaru/brotli/internal/common"
)

// Index short prefixes and eight-byte contexts separately. Frequent short
// prefixes must not evict a rare long phrase from the history.
type dualIndex struct {
	hasherCommon
	near                []nearRow
	far                 []farRow
	nearCount, farCount []uint32
	fiveBytePrefix      bool
	bits                uint
}

// One cache line for recent prefixes, two for longer contexts.
type nearRow [16]uint32
type farRow [32]uint32

func (*dualIndex) HashTypeLength() uint             { return 8 }
func (*dualIndex) StoreLookahead() uint             { return 8 }
func (*dualIndex) PrepareDistanceCache(cache []int) { prepareDistanceCache(cache, 16) }
func (h *dualIndex) Initialize(_ *common.EncoderParams) {
	h.fiveBytePrefix = h.params.Hash_len == 5
}

func (h *dualIndex) Prepare(oneShot bool, size uint, _ []byte) {
	// Small complete inputs cannot populate a full index. A streaming
	// prefix, in contrast, is not an upper bound on future history.
	bits := 15
	if oneShot && size <= 1<<bits {
		bits = 11
	}
	if len(h.nearCount) == 1<<bits {
		clear(h.nearCount)
		clear(h.farCount)
		return
	}
	h.bits = uint(bits)
	h.nearCount = make([]uint32, 1<<bits)
	h.farCount = make([]uint32, 2<<bits)
	h.near = make([]nearRow, 1<<bits)
	h.far = make([]farRow, 2<<bits)
}

func (h *dualIndex) StitchToPreviousBlock(size, pos uint, data []byte, mask uint) {
	// Insert exactly the old positions that gained eight bytes of
	// lookahead. Flush can divide a prefix across several tiny blocks.
	const tail = 7
	if pos+size > tail {
		first := pos - min(pos, tail)
		h.StoreRange(data, mask, first, min(pos, pos+size-tail))
	}
}

func (h *dualIndex) keys(data []byte) (uint32, uint32) {
	word := binary.LittleEndian.Uint64(data)
	a := uint32(word) * KHashMul32 >> (32 - h.bits)
	if h.fiveBytePrefix {
		a = uint32((word & 0xffffffffff) * kHashMul64Long >> (64 - h.bits))
	}
	return a, uint32(word * kHashMul64Long >> (63 - h.bits))
}

func (h *dualIndex) put(a, b uint32, pos uint) {
	h.near[a][h.nearCount[a]&15] = uint32(pos)
	h.nearCount[a]++
	h.far[b][h.farCount[b]&31] = uint32(pos)
	h.farCount[b]++
}

// Sparse search calls Store on isolated positions in literal runs.
// Keep those inexpensive probes out of the longer-context index.
func (h *dualIndex) Store(data []byte, mask, pos uint) {
	a, _ := h.keys(data[pos&mask:])
	h.near[a][h.nearCount[a]&15] = uint32(pos)
	h.nearCount[a]++
}

func (h *dualIndex) StoreRange(data []byte, mask, start, end uint) {
	for i := start; i < end; i++ {
		a, b := h.keys(data[i&mask:])
		h.put(a, b, i)
	}
}

func (h *dualIndex) FindLongestMatch(dict *common.EncoderDictionary, data []byte, mask uint, cache []int, pos, maxLen, maxBack, gap, maxDistance uint, out *SearchResult) {
	cur := pos & mask
	initial := out.Score
	out.Len, out.Len_code_delta = 0, 0
	best := checkRecent(data, mask, cache[:16], pos, maxLen, maxBack, 0, out)
	a, b := h.keys(data[cur:])

	// Every match of eight or more bytes hashes to the same long row.
	// Once one wins, skip the short row instead of probing its duplicates.
	best = probeRow(data, mask, pos, maxLen, maxBack, best, out, h.far[b][:], h.farCount[b], 8)
	if best < 8 {
		probeRow(data, mask, pos, maxLen, maxBack, best, out, h.near[a][:], h.nearCount[a], 4)
	}
	h.put(a, b, pos)
	if out.Score == initial {
		searchInStaticDictionary(dict, h, data[cur:], maxLen, maxBack+gap, maxDistance, out, false)
	}
}

func probeRow(data []byte, mask, pos, maxLen, maxBack, best uint, out *SearchResult, row []uint32, count uint32, minLen uint) uint {
	cur := pos & mask
	if best >= maxLen || cur+best > mask {
		return best
	}
	probe := data[cur+best]
	slots := uint32(len(row))
	for i := uint32(1); i <= min(count, slots); i++ {
		prev := uint(row[(count-i)&(slots-1)])
		distance := pos - prev
		if distance == 0 || distance > maxBack {
			break
		}
		prev &= mask
		if prev+best > mask || data[prev+best] != probe {
			continue
		}
		n := common.FindMatchLengthWithLimit(data[prev:], data[cur:], maxLen)
		if n < minLen {
			continue
		}
		score := backwardReferenceScore(n, distance)
		if score > out.Score {
			best = n
			out.Len, out.Distance, out.Score = n, distance, score
			if best >= maxLen || cur+best > mask {
				break
			}
			probe = data[cur+best]
		}
	}
	return best
}
