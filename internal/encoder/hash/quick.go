package hash

// Copyright 2010 Google Inc. All Rights Reserved.
// Distributed under the MIT license. See LICENSE.

import (
	"encoding/binary"

	"github.com/nijaru/brotli/internal/common"
)

// QuickPrefix specializes the hot loop for Q2, Q3 and Q4 respectively.
type QuickPrefix interface {
	[6]byte | [7]byte | [8]byte
}

// Quick indexes long prefixes throughout the history. Q3 and Q4 also
// remember five-byte prefixes at search positions. A copy updates only
// the long table, keeping bulk stores cheap and preserving the earlier
// phrase boundaries in the short table.
type Quick[P QuickPrefix] struct {
	hasherCommon
	positions []uint32
	short     []uint32
	shift     uint
}

func newQuick[P QuickPrefix](bits uint) *Quick[P] {
	return &Quick[P]{shift: 64 - bits}
}

func (*Quick[P]) HashTypeLength() uint { return 8 }
func (*Quick[P]) StoreLookahead() uint { return 8 }

func (h *Quick[P]) Initialize(*common.EncoderParams) {
	var prefix P
	h.positions = make([]uint32, 1<<(64-h.shift))
	if len(prefix) > 6 {
		h.short = make([]uint32, 1<<16)
	}
}

func (h *Quick[P]) key(word uint64) uint64 {
	var prefix P
	return (word << (64 - 8*len(prefix))) * kHashMul64Long >> h.shift
}

func shortKey(word uint64) uint16 {
	return uint16((word << 24) * kHashMul64Long >> 48)
}

func (h *Quick[P]) Prepare(oneShot bool, n uint, data []byte) {
	if oneShot && n <= uint(len(h.positions))>>5 {
		for i := range n {
			word := binary.LittleEndian.Uint64(data[i:])
			h.positions[h.key(word)] = 0
			if h.short != nil {
				h.short[shortKey(word)] = 0
			}
		}
		return
	}
	clear(h.positions)
	clear(h.short)
}

func (h *Quick[P]) Store(data []byte, mask, pos uint) {
	word := binary.LittleEndian.Uint64(data[pos&mask:])
	h.positions[h.key(word)] = uint32(pos)
}

func (h *Quick[P]) StoreRange(data []byte, mask, start, end uint) {
	for i := start; i < end; i++ {
		h.Store(data, mask, i)
	}
}

func (h *Quick[P]) FindLongestMatch(dict *common.EncoderDictionary, data []byte, mask uint, cache []int, pos, limit, back, gap, maxDistance uint, out *SearchResult) {
	var prefix P
	cur := data[pos&mask:]
	word := binary.LittleEndian.Uint64(cur)
	long, short := h.index(h.key(word), word, pos)

	// Lookahead supplies a minimum length. Check the byte past it and
	// the first four bytes before extending any candidate.
	best := out.Len
	out.Len_code_delta = 0
	if best >= limit {
		return
	}
	probe := cur[best]
	if d := uint(cache[0]); d != 0 && d <= back {
		prev := data[(pos-d)&mask:]
		if binary.LittleEndian.Uint32(prev) == uint32(word) && prev[best] == probe {
			n := 4 + common.FindMatchLengthWithLimit(prev[4:], cur[4:], limit-4)
			if score := backwardReferenceScoreUsingLastDistance(n); score > out.Score {
				out.Len, out.Distance, out.Score = n, d, score
				return
			}
		}
	}

	// Prefer the longer key. Only probe the second position on a miss.
	d := pos - long
	prev := data[long&mask:]
	if binary.LittleEndian.Uint32(prev) != uint32(word) || prev[best] != probe || d-1 >= back {
		if len(prefix) == 6 {
			// Q2 uses the dictionary only while building its initial history.
			if pos < 4096 && !out.Lookahead {
				h.searchDictionary(dict, cur, limit, back+gap, maxDistance, out, true)
			}
			return
		}
		d = pos - short
		prev = data[short&mask:]
		if prev[best] != probe || binary.LittleEndian.Uint32(prev) != uint32(word) || d-1 >= back {
			if len(prefix) == 8 && h.params.Type_ == 4 && !out.Lookahead {
				h.searchDictionary(dict, cur, limit, back+gap, maxDistance, out, true)
			}
			return
		}
	}
	n := 4 + common.FindMatchLengthWithLimit(prev[4:], cur[4:], limit-4)
	if score := backwardReferenceScore(n, d); score > out.Score {
		out.Len, out.Distance, out.Score = n, d, score
	}
}

// Pass the long key separately to keep both updates inline in the search loops.
func (h *Quick[P]) index(key, word uint64, pos uint) (uint, uint) {
	var prefix P
	long := uint(h.positions[key])
	h.positions[key] = uint32(pos)
	var short uint
	if len(prefix) > 6 {
		k := shortKey(word)
		short = uint(h.short[k])
		h.short[k] = uint32(pos)
	}

	return long, short
}

// Scan searches a literal run in one pass. Unlike a lazy probe it starts
// without a minimum length, so a four-byte prefix is enough to extend a
// candidate. A miss returns the first unsearched position with Score unchanged.
func (h *Quick[P]) Scan(dict *common.EncoderDictionary, data []byte, mask uint, cache []int, pos, end, window, sparseAt, spree, maxDistance uint, out *SearchResult) uint {
	stop := end - h.HashTypeLength()
	last := uint(cache[0])
	threshold := out.Score
	for ; ; pos++ {
		if pos > sparseAt {
			stride := SparseStride(pos, sparseAt, spree, 16)
			until := min(pos+4*stride, end-max(h.StoreLookahead()-1, stride))
			for pos < until {
				h.Store(data, mask, pos)
				pos += stride
			}
		}
		if pos >= stop {
			return pos
		}
		limit := end - pos
		back := min(pos, window)
		var prefix P
		cur := data[pos&mask:]
		word := binary.LittleEndian.Uint64(cur)
		long, short := h.index(h.key(word), word, pos)
		if d := last; d != 0 && d <= back {
			prev := data[(pos-d)&mask:]
			if binary.LittleEndian.Uint32(prev) == uint32(word) {
				n := 4 + common.FindMatchLengthWithLimit(prev[4:], cur[4:], limit-4)
				if score := backwardReferenceScoreUsingLastDistance(n); score > threshold {
					out.Len, out.Distance, out.Score = n, d, score
					return pos
				}
			}
		}

		// Prefer the longer key. Only probe the second position on a miss.
		d := pos - long
		prev := data[long&mask:]
		if binary.LittleEndian.Uint32(prev) != uint32(word) || d-1 >= back {
			if len(prefix) == 6 {
				// Q2 uses the dictionary only while building its initial history.
				if pos < 4096 {
					h.searchDictionary(dict, cur, limit, back, maxDistance, out, true)
					if out.Score > threshold {
						return pos
					}
				}
				continue
			}
			d = pos - short
			prev = data[short&mask:]
			if binary.LittleEndian.Uint32(prev) != uint32(word) || d-1 >= back {
				if len(prefix) == 8 && h.params.Type_ == 4 {
					h.searchDictionary(dict, cur, limit, back, maxDistance, out, true)
					if out.Score > threshold {
						return pos
					}
				}
				continue
			}
		}
		n := 4 + common.FindMatchLengthWithLimit(prev[4:], cur[4:], limit-4)
		if score := backwardReferenceScore(n, d); score > threshold {
			out.Len, out.Distance, out.Score = n, d, score
			return pos
		}
	}
}
