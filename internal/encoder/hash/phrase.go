package hash

import (
	"encoding/binary"

	"github.com/nijaru/brotli/internal/common"
)

// PhraseIndex identifies the two-stage Q5–6 matcher.
const PhraseIndex = 8

// For a four-byte copy only the closest occurrence matters. Give it one
// slot and spend the search budget on phrases sharing a fifth byte.
// Extending the hash rather than the search distinguishes continuations
// of frequent prefixes without walking all their recent occurrences;
// deeper rows retain older continuations for higher qualities.
type phraseIndex[P position, R positionRow[P]] struct {
	hasherCommon
	short []P
	long  positionRows[P, R]
	shift uint
}

func (*phraseIndex[P, R]) HashTypeLength() uint             { return 5 }
func (*phraseIndex[P, R]) StoreLookahead() uint             { return 5 }
func (*phraseIndex[P, R]) Initialize(*common.EncoderParams) {}

func (h *phraseIndex[P, R]) Prepare(oneShot bool, size uint, _ []byte) {
	bits := 15
	if h.layout != layoutDefault {
		bits = 16
	}
	if h.layout == layoutFast {
		bits = 17
	}
	if oneShot {
		switch {
		case size <= 1<<12:
			bits = 10
		case size <= 1<<15:
			bits = 12
		case size <= 1<<16:
			bits = 13
		}
	}
	h.shift = uint(32 - bits)
	if cap(h.short) < 2<<bits {
		h.short = make([]P, 2<<bits)
	} else {
		h.short = h.short[:2<<bits]
		clear(h.short)
	}
	h.long.reset(1 << bits)
}

func (h *phraseIndex[P, R]) StitchToPreviousBlock(size, pos uint, data []byte, mask uint) {
	const tail = 4
	if pos+size > tail {
		h.StoreRange(data, mask, pos-min(pos, tail), min(pos, pos+size-tail))
	}
}

// keys hashes the first five bytes from one eight-byte load; the ring
// buffer keeps HashLookahead spare bytes for loads at the final position.
func (h *phraseIndex[P, R]) keys(p []byte) (uint32, uint32) {
	word := binary.LittleEndian.Uint64(p)
	prefix := uint32(word) * KHashMul32
	return prefix >> (h.shift - 1), (prefix + (uint32(word>>32)&0xff)*0x9e3779b9) >> h.shift
}

// ScanLiterals uses the direct index as a cheap signal to resume full
// matching. Collisions can hide a match, but never create a copy: the
// normal search verifies and prices every candidate. Populate both
// indexes so a later copy can start anywhere inside this literal run.
func (h *phraseIndex[P, R]) ScanLiterals(data []byte, mask, pos, end, window uint) uint {
	rows := h.long.positions
	counts := h.long.counts
	slotsMask := uint32(len(rows[0]) - 1)
	for ; pos < end; pos++ {
		word := binary.LittleEndian.Uint64(data[pos&mask:])
		prefix := uint32(word) * KHashMul32
		a := prefix >> (h.shift - 1)
		if last := h.short[a]; last != 0 {
			prev := uint(last - 1)
			if pos-prev <= window && binary.LittleEndian.Uint32(data[prev&mask:]) == uint32(word) {
				break
			}
		}
		h.short[a] = P(pos + 1)
		b := (prefix + (uint32(word>>32)&0xff)*0x9e3779b9) >> h.shift
		n := counts[b]
		rows[b][n&slotsMask] = P(pos)
		counts[b] = n + 1
	}
	return pos
}

// Sparse probes in literal runs only populate the direct index.
func (h *phraseIndex[P, R]) Store(data []byte, mask, pos uint) {
	a := binary.LittleEndian.Uint32(data[pos&mask:]) * KHashMul32 >> (h.shift - 1)
	h.short[a] = P(pos + 1)
}

func (h *phraseIndex[P, R]) StoreRange(data []byte, mask, start, end uint) {
	rows := h.long.positions
	counts := h.long.counts
	slotsMask := uint32(len(rows[0]) - 1)
	insert := func(a, b uint32, pos uint) {
		h.short[a] = P(pos + 1)
		n := counts[b]
		rows[b][n&slotsMask] = P(pos)
		counts[b] = n + 1
	}
	i := start
	for ; i+4 <= end; i += 4 {
		a0, b0 := h.keys(data[i&mask:])
		a1, b1 := h.keys(data[(i+1)&mask:])
		a2, b2 := h.keys(data[(i+2)&mask:])
		a3, b3 := h.keys(data[(i+3)&mask:])
		insert(a0, b0, i)
		insert(a1, b1, i+1)
		insert(a2, b2, i+2)
		insert(a3, b3, i+3)
	}
	for ; i < end; i++ {
		a, b := h.keys(data[i&mask:])
		insert(a, b, i)
	}
}

func (h *phraseIndex[P, R]) FindLongestMatch(dict *common.EncoderDictionary, data []byte, mask uint, cache []int, pos, maxLen, maxBack, gap, maxDistance uint, out *SearchResult) {
	cur := pos & mask
	initial := out.Score
	out.Len, out.Len_code_delta = 0, 0

	// Keep the two hottest probes in this method. Their loops then avoid
	// call overhead and share the current-match bounds for every candidate.
	best := uint(0)
	if best < maxLen && cur+best <= mask {
		probe := data[cur+best]
		for code, d := range cache[:4] {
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

	word := binary.LittleEndian.Uint64(data[cur:])
	prefix := uint32(word) * KHashMul32
	a := prefix >> (h.shift - 1)
	b := (prefix + (uint32(word>>32)&0xff)*0x9e3779b9) >> h.shift
	last := h.short[a]
	h.short[a] = P(pos + 1) // Zero marks an unused slot.
	if best < 5 && last != 0 {
		prev := uint(last - 1)
		distance := pos - prev
		if distance != 0 && distance <= maxBack && binary.LittleEndian.Uint32(data[prev&mask:]) == uint32(word) {
			if score := backwardReferenceScore(4, distance); score > out.Score {
				best = 4
				out.Len, out.Distance, out.Score = 4, distance, score
			}
		}
	}

	if last != 0 && best < maxLen && cur+best <= mask {
		probe := data[cur+best]
		count := h.long.counts[b]
		row := &h.long.positions[b]
		slots := uint32(len(*row))
		limit := min(count, slots)
		// A delay probe only needs a follow-up that clears the parser
		// threshold, so inspect the newest half of a short row and at most
		// eight candidates of a deep row.
		if out.Lookahead {
			limit = min(limit, min(slots/2, 8))
		}
		switch typed := any(row).(type) {
		case *[8]P:
			for i := uint32(1); i <= limit; i++ {
				prev := uint(typed[(count-i)&7])
				distance := pos - prev
				if distance-1 >= maxBack {
					break
				}
				prev &= mask
				if prev+best > mask || data[prev+best] != probe {
					continue
				}
				n := common.FindMatchLengthWithLimit(data[prev:], data[cur:], maxLen)
				if n < 5 {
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
			typed[count&7] = P(pos)
			h.long.counts[b] = count + 1
		case *[16]P:
			for i := uint32(1); i <= limit; i++ {
				prev := uint(typed[(count-i)&15])
				distance := pos - prev
				if distance-1 >= maxBack {
					break
				}
				prev &= mask
				if prev+best > mask || data[prev+best] != probe {
					continue
				}
				n := common.FindMatchLengthWithLimit(data[prev:], data[cur:], maxLen)
				if n < 5 {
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
			typed[count&15] = P(pos)
			h.long.counts[b] = count + 1
		case *[32]P:
			for i := uint32(1); i <= limit; i++ {
				prev := uint(typed[(count-i)&31])
				distance := pos - prev
				if distance-1 >= maxBack {
					break
				}
				prev &= mask
				if prev+best > mask || data[prev+best] != probe {
					continue
				}
				n := common.FindMatchLengthWithLimit(data[prev:], data[cur:], maxLen)
				if n < 5 {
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
			typed[count&31] = P(pos)
			h.long.counts[b] = count + 1
		default:
			for i := uint32(1); i <= limit; i++ {
				prev := uint((*row)[(count-i)&(slots-1)])
				distance := pos - prev
				if distance-1 >= maxBack {
					break
				}
				prev &= mask
				if prev+best > mask || data[prev+best] != probe {
					continue
				}
				n := common.FindMatchLengthWithLimit(data[prev:], data[cur:], maxLen)
				if n < 5 {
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
			(*row)[count&(slots-1)] = P(pos)
			h.long.counts[b] = count + 1
		}
	} else {
		h.long.add(b, pos)
	}
	if out.Score == initial {
		h.searchDictionary(dict, data[cur:], maxLen, maxBack+gap, maxDistance, out, false)
	}
}
