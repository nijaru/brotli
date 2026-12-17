package hash

import (
	"encoding/binary"

	"github.com/nijaru/brotli/internal/common"
)

// DualIndex identifies the budgeted two-index matcher in HasherParams.
const DualIndex = 9

// Index short prefixes and eight-byte contexts separately. Frequent short
// prefixes must not evict a rare long phrase from the history.
type dualIndex[P position, N, F positionRow[P]] struct {
	hasherCommon
	near positionRows[P, N]
	far  positionRows[P, F]
	bits uint
}

// Select the position width once per index, not on each insertion or probe.
type position interface{ uint16 | uint32 }

// A row is a power-of-two circular queue. Separate counters keep resets
// proportional to the number of keys rather than to the search depth.
type positionRow[P position] interface {
	[8]P | [16]P | [32]P
}
type positionRows[P position, R positionRow[P]] struct {
	positions []R
	counts    []uint32
}

func (r *positionRows[P, R]) reset(keys int) {
	if cap(r.counts) >= keys {
		r.counts = r.counts[:keys]
		r.positions = r.positions[:keys]
		clear(r.counts)
		return
	}
	r.counts = make([]uint32, keys)
	r.positions = make([]R, keys)
}

func (r *positionRows[P, R]) add(key uint32, pos uint) {
	n := r.counts[key]
	row := &r.positions[key]
	(*row)[n&uint32(len(*row)-1)] = P(pos)
	r.counts[key] = n + 1
}

func (*dualIndex[P, N, F]) HashTypeLength() uint { return 8 }
func (*dualIndex[P, N, F]) StoreLookahead() uint { return 8 }
func (h *dualIndex[P, N, F]) PrepareDistanceCache(cache []int) {
	prepareDistanceCache(cache, h.params.Num_last_distances_to_check)
}
func (*dualIndex[P, N, F]) Initialize(*common.EncoderParams) {}

func (h *dualIndex[P, N, F]) Prepare(oneShot bool, size uint, _ []byte) {
	h.bits = uint(h.params.Bucket_bits)
	if oneShot && size <= 1<<15 {
		h.bits = 11
	}
	h.near.reset(1 << h.bits)
	h.far.reset(2 << h.bits)
}

func (h *dualIndex[P, N, F]) StitchToPreviousBlock(size, pos uint, data []byte, mask uint) {
	// Insert exactly the old positions that gained eight bytes of
	// lookahead. Flush can divide a prefix across several tiny blocks.
	const tail = 7
	if pos+size > tail {
		first := pos - min(pos, tail)
		h.StoreRange(data, mask, first, min(pos, pos+size-tail))
	}
}

func (h *dualIndex[P, N, F]) keys(data []byte) (uint32, uint32) {
	word := binary.LittleEndian.Uint64(data)
	a := uint32(word) * KHashMul32 >> (32 - h.bits)
	return a, uint32(word * kHashMul64Long >> (63 - h.bits))
}

func (h *dualIndex[P, N, F]) put(a, b uint32, pos uint) {
	h.near.add(a, pos)
	h.far.add(b, pos)
}

// Only the newest short prefix gates the full search. Still index the
// eight-byte context: a later copy can start inside this run.
func (h *dualIndex[P, N, F]) ScanLiterals(data []byte, mask, pos, end, window uint) uint {
	for ; pos < end; pos++ {
		cur := data[pos&mask:]
		a, b := h.keys(cur)
		if count := h.near.counts[a]; count != 0 {
			row := &h.near.positions[a]
			prev := uint((*row)[(count-1)&uint32(len(*row)-1)])
			if pos-prev <= window && binary.LittleEndian.Uint32(data[prev&mask:]) == binary.LittleEndian.Uint32(cur) {
				break
			}
		}
		h.put(a, b, pos)
	}
	return pos
}

// Sparse search calls Store on isolated positions in literal runs.
// Keep those inexpensive probes out of the longer-context index.
func (h *dualIndex[P, N, F]) Store(data []byte, mask, pos uint) {
	a, _ := h.keys(data[pos&mask:])
	h.near.add(a, pos)
}

func (h *dualIndex[P, N, F]) StoreRange(data []byte, mask, start, end uint) {
	for i := start; i < end; i++ {
		a, b := h.keys(data[i&mask:])
		h.put(a, b, i)
	}
}

func (h *dualIndex[P, N, F]) FindLongestMatch(dict *common.EncoderDictionary, data []byte, mask uint, cache []int, pos, maxLen, maxBack, gap, maxDistance uint, out *SearchResult) {
	cur := pos & mask
	initial := out.Score
	out.Len, out.Len_code_delta = 0, 0
	best := checkRecent(data, mask, cache[:h.params.Num_last_distances_to_check], pos, maxLen, maxBack, 0, out)
	a, b := h.keys(data[cur:])

	// Every match of eight or more bytes hashes to the same long row.
	// Once one wins, skip the short row instead of probing its duplicates.
	best = probeRow(data, mask, pos, maxLen, maxBack, best, out, &h.far, b, 8)
	if best < 8 {
		probeRow(data, mask, pos, maxLen, maxBack, best, out, &h.near, a, 4)
	}
	h.put(a, b, pos)
	if out.Score == initial {
		h.searchDictionary(dict, data[cur:], maxLen, maxBack+gap, maxDistance, out, false)
	}
}

func probeRow[P position, R positionRow[P]](data []byte, mask, pos, maxLen, maxBack, best uint, out *SearchResult, r *positionRows[P, R], key uint32, minLen uint) uint {
	cur := pos & mask
	if best >= maxLen || cur+best > mask {
		return best
	}
	probe := data[cur+best]
	count := r.counts[key]
	row := &r.positions[key]
	slots := uint32(len(*row))
	for i := uint32(1); i <= min(count, slots); i++ {
		prev := uint((*row)[(count-i)&(slots-1)])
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
