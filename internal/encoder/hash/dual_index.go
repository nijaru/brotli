package hash

import (
	"encoding/binary"
	"math/bits"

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
	[4]P | [8]P | [16]P | [32]P | [64]P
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

// add4 loads independent counters together, falling back to ordered
// inserts when two positions share a row.
func (r *positionRows[P, R]) add4(a, b, c, d uint32, pos uint) {
	if a == b || a == c || a == d || b == c || b == d || c == d {
		r.add(a, pos)
		r.add(b, pos+1)
		r.add(c, pos+2)
		r.add(d, pos+3)
		return
	}
	counts, rows := r.counts, r.positions
	mask := uint32(len(rows[0]) - 1)
	i, j, k, l := counts[a], counts[b], counts[c], counts[d]
	rows[a][i&mask] = P(pos)
	rows[b][j&mask] = P(pos + 1)
	rows[c][k&mask] = P(pos + 2)
	rows[d][l&mask] = P(pos + 3)
	counts[a], counts[b], counts[c], counts[d] = i+1, j+1, k+1, l+1
}

func (*dualIndex[P, N, F]) HashTypeLength() uint             { return 8 }
func (*dualIndex[P, N, F]) StoreLookahead() uint             { return 8 }
func (*dualIndex[P, N, F]) Initialize(*common.EncoderParams) {}

func (h *dualIndex[P, N, F]) Prepare(oneShot bool, size uint, _ []byte) {
	if h.layout == layoutFast {
		h.bits = 16
	} else {
		h.bits = uint(h.params.Bucket_bits)
		if oneShot && size <= 1<<15 {
			h.bits = 11
		}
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

func (h *dualIndex[P, N, F]) keys(word uint64) (uint32, uint32) {
	a := uint32(word) * KHashMul32 >> (32 - h.bits)
	return a, uint32(word * kHashMul64Long >> (63 - h.bits))
}

// Only the newest short prefix gates the full search. Still index the
// eight-byte context: a later copy can start inside this run.
func (h *dualIndex[P, N, F]) ScanLiterals(data []byte, mask, pos, end, window uint) uint {
	nearShift, farShift := 32-h.bits, 63-h.bits
	nearRows := h.near.positions
	nearCounts := h.near.counts
	nearMask := uint32(len(nearRows[0]) - 1)
	farRows := h.far.positions
	farCounts := h.far.counts
	farMask := uint32(len(farRows[0]) - 1)
	for ; pos < end; pos++ {
		word := binary.LittleEndian.Uint64(data[pos&mask:])
		prefix := uint32(word)
		a := prefix * KHashMul32 >> nearShift
		b := uint32(word * kHashMul64Long >> farShift)
		count := nearCounts[a]
		row := &nearRows[a]
		if count != 0 {
			prev := uint((*row)[(count-1)&nearMask])
			if pos-prev <= window && binary.LittleEndian.Uint32(data[prev&mask:]) == prefix {
				break
			}
		}
		(*row)[count&nearMask] = P(pos)
		nearCounts[a] = count + 1
		fcount := farCounts[b]
		frow := &farRows[b]
		(*frow)[fcount&farMask] = P(pos)
		farCounts[b] = fcount + 1
	}
	return pos
}

// Sparse search calls Store on isolated positions in literal runs.
// Keep those inexpensive probes out of the longer-context index.
func (h *dualIndex[P, N, F]) Store(data []byte, mask, pos uint) {
	a := binary.LittleEndian.Uint32(data[pos&mask:]) * KHashMul32 >> (32 - h.bits)
	h.near.add(a, pos)
}

func (h *dualIndex[P, N, F]) StoreRange(data []byte, mask, start, end uint) {
	nearShift, farShift := 32-h.bits, 63-h.bits
	i := start
	for ; i+4 <= end; i += 4 {
		w0 := binary.LittleEndian.Uint64(data[i&mask:])
		w1 := binary.LittleEndian.Uint64(data[(i+1)&mask:])
		w2 := binary.LittleEndian.Uint64(data[(i+2)&mask:])
		w3 := binary.LittleEndian.Uint64(data[(i+3)&mask:])
		a0, b0 := uint32(w0)*KHashMul32>>nearShift, uint32(w0*kHashMul64Long>>farShift)
		a1, b1 := uint32(w1)*KHashMul32>>nearShift, uint32(w1*kHashMul64Long>>farShift)
		a2, b2 := uint32(w2)*KHashMul32>>nearShift, uint32(w2*kHashMul64Long>>farShift)
		a3, b3 := uint32(w3)*KHashMul32>>nearShift, uint32(w3*kHashMul64Long>>farShift)
		h.near.add4(a0, a1, a2, a3, i)
		h.far.add4(b0, b1, b2, b3, i)
	}
	for ; i < end; i++ {
		word := binary.LittleEndian.Uint64(data[i&mask:])
		h.near.add(uint32(word)*KHashMul32>>nearShift, i)
		h.far.add(uint32(word*kHashMul64Long>>farShift), i)
	}
}

func (h *dualIndex[P, N, F]) FindLongestMatch(dict *common.EncoderDictionary, data []byte, mask uint, cache []int, pos, maxLen, maxBack, gap, maxDistance uint, out *SearchResult) {
	cur := pos & mask
	initial := out.Score
	out.Len, out.Len_code_delta = 0, 0
	// Keep recent-distance probes local; they run at every search and
	// the generic helper costs a call plus a bounds-heavy slice loop.
	best := uint(0)
	if best < maxLen && cur <= mask {
		probe := data[cur]
		countDist := min(h.params.Num_last_distances_to_check, 4)
		for code := 0; code < countDist; code++ {
			distance := uint(cache[code])
			if distance == 0 || distance > pos || distance > maxBack {
				continue
			}
			prev := (pos - distance) & mask
			if prev+best > mask || data[prev+best] != probe {
				continue
			}
			n := common.FindMatchLengthWithLimit(data[prev:], data[cur:], maxLen)
			if n < 3 && !(n == 2 && code < 2) {
				continue
			}
			score := backwardReferenceScoreUsingLastDistance(n)
			if code != 0 {
				score -= backwardReferencePenaltyUsingLastDistance(uint(code))
			}
			if score > out.Score {
				best = n
				out.Len, out.Distance, out.Score = n, distance, score
				if best >= maxLen || cur+best > mask {
					break
				}
				probe = data[cur+best]
			}
		}
		for start, countDist := 4, h.params.Num_last_distances_to_check; start < countDist && best < maxLen; start += 6 {
			base := cache[(start-4)/6]
			if !common.NearPair(data, pos, mask, base) {
				continue
			}
			offsets := [6]int{base - 1, base + 1, base - 2, base + 2, base - 3, base + 3}
			if best >= maxLen || cur+best > mask {
				break
			}
			probe := data[cur+best]
			for i, d := range offsets {
				code := start + i
				distance := uint(d)
				if distance == 0 || distance > pos || distance > maxBack {
					continue
				}
				prev := (pos - distance) & mask
				if prev+best > mask || data[prev+best] != probe {
					continue
				}
				n := common.FindMatchLengthWithLimit(data[prev:], data[cur:], maxLen)
				if n < 3 && !(n == 2 && code < 2) {
					continue
				}
				score := backwardReferenceScoreUsingLastDistance(n)
				if code != 0 {
					score -= backwardReferencePenaltyUsingLastDistance(uint(code))
				}
				if score > out.Score {
					best = n
					out.Len, out.Distance, out.Score = n, distance, score
					if best >= maxLen || cur+best > mask {
						break
					}
					probe = data[cur+best]
				}
			}
		}
	}
	curWord := binary.LittleEndian.Uint64(data[cur:])
	a, b := h.keys(curWord)

	// Probe the far row first. An eight-byte match makes probing the
	// short row redundant. Keep the loops local to avoid a call per
	// search and let the compiler share bounds checks.
	farDone := false
	if best < maxLen && cur+best <= mask {
		probe := data[cur+best]
		count := h.far.counts[b]
		row := &h.far.positions[b]
		slots := uint32(len(*row))
		slotsMask := slots - 1
		limit := min(count, slots)
		for i := uint32(1); i <= limit; i++ {
			prev := uint((*row)[(count-i)&slotsMask])
			distance := pos - prev
			if distance-1 >= maxBack {
				break
			}
			prev &= mask
			if prev+best > mask || data[prev+best] != probe {
				continue
			}
			if maxLen < 8 || binary.LittleEndian.Uint64(data[prev:]) != curWord {
				continue
			}
			n := maxLen
			if maxLen > 8 {
				n = 8 + common.FindMatchLengthWithLimit(data[prev+8:], data[cur+8:], maxLen-8)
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
		(*row)[count&slotsMask] = P(pos)
		h.far.counts[b] = count + 1
		farDone = true
	}
	nearDone := false
	if best < 8 && best < maxLen && cur+best <= mask {
		probe := data[cur+best]
		count := h.near.counts[a]
		row := &h.near.positions[a]
		slots := uint32(len(*row))
		slotsMask := slots - 1
		limit := min(count, slots)
		for i := uint32(1); i <= limit; i++ {
			prev := uint((*row)[(count-i)&slotsMask])
			distance := pos - prev
			if distance-1 >= maxBack {
				break
			}
			prev &= mask
			if prev+best > mask || data[prev+best] != probe {
				continue
			}
			prevWord := binary.LittleEndian.Uint64(data[prev:])
			diff := prevWord ^ curWord
			if maxLen < 4 || uint32(diff) != 0 {
				continue
			}
			n := min(maxLen, uint(bits.TrailingZeros64(diff)>>3))
			if diff == 0 && maxLen > 8 {
				n += common.FindMatchLengthWithLimit(data[prev+8:], data[cur+8:], maxLen-8)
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
		(*row)[count&slotsMask] = P(pos)
		h.near.counts[a] = count + 1
		nearDone = true
	}
	if !farDone {
		h.far.add(b, pos)
	}
	if !nearDone {
		h.near.add(a, pos)
	}
	if out.Score == initial {
		h.searchDictionary(dict, data[cur:], maxLen, maxBack+gap, maxDistance, out, false)
	}
}
