package hash

// Copyright 2010 Google Inc. All Rights Reserved.
// Distributed under the MIT license. See LICENSE.

import (
	"encoding/binary"

	"github.com/nijaru/brotli/internal/common"
)

// A key selects a sliding window of adjacent positions, not an aligned
// bucket. Rotate the replacement slot every eight bytes.
type quickTable struct {
	hasherCommon
	positions     []uint32
	multiplier    uint64
	shift, rotate uint
	dictionary    bool
}

// QuickRow selects the number of candidate positions per hash key.
type QuickRow interface {
	[1]uint32 | [2]uint32 | [4]uint32
}

// Quick specializes the search loop for a fixed row width. Storage and
// setup are shared across widths.
type Quick[R QuickRow] struct{ quickTable }

func newQuick[R QuickRow](bits, prefix uint, dictionary bool) Matcher {
	var row R
	width := uint(len(row))
	// Shift the multiplier once to discard unused high bytes on every load.
	q := quickTable{
		multiplier: kHashMul64 << (64 - 8*prefix),
		shift:      64 - bits,
		rotate:     width - 1,
		dictionary: dictionary,
	}
	return &Quick[R]{q}
}

func (*quickTable) HashTypeLength() uint { return 8 }
func (*quickTable) StoreLookahead() uint { return 8 }

func (h *quickTable) Initialize(*common.EncoderParams) {
	h.positions = make([]uint32, 1<<(64-h.shift)+h.rotate)
}

func (h *quickTable) key(data []byte) uint {
	return uint(binary.LittleEndian.Uint64(data) * h.multiplier >> h.shift)
}

func (h *quickTable) Prepare(oneShot bool, n uint, data []byte) {
	if oneShot && n <= uint(len(h.positions))>>5 {
		for i := range n {
			key := h.key(data[i:])
			clear(h.positions[key : key+h.rotate+1])
		}
		return
	}
	clear(h.positions)
}

func (h *quickTable) Store(data []byte, mask, pos uint) {
	h.positions[h.key(data[pos&mask:])+((pos>>3)&h.rotate)] = uint32(pos)
}

func (h *quickTable) StoreRange(data []byte, mask, start, end uint) {
	for i := start; i < end; i++ {
		h.Store(data, mask, i)
	}
}

func (h *quickTable) StitchToPreviousBlock(n, pos uint, data []byte, mask uint) {
	if n >= 7 && pos >= 3 {
		h.StoreRange(data, mask, pos-3, pos)
	}
}

func (h *Quick[R]) FindLongestMatch(dict *common.EncoderDictionary, data []byte, mask uint, cache []int, pos, limit, back, gap, maxDistance uint, out *SearchResult) {
	var rowSize R
	width := uint(len(rowSize))
	if width == 1 {
		// The direct-mapped plan can replace the slot before checking the cache:
		// there is only one candidate and a cache hit always wins.
		cur := data[pos&mask:]
		key := h.key(cur)
		slot := uint(h.positions[key])
		h.positions[key] = uint32(pos)
		best := out.Len
		probe := cur[best]
		out.Len_code_delta = 0
		if d := uint(cache[0]); d != 0 && d <= pos {
			prev := data[(pos-d)&mask:]
			if prev[best] == probe {
				n := common.FindMatchLengthWithLimit(prev, cur, limit)
				if n >= 4 && backwardReferenceScoreUsingLastDistance(n) > out.Score {
					out.Len, out.Distance, out.Score = n, d, backwardReferenceScoreUsingLastDistance(n)
					return
				}
			}
		}
		d := pos - slot
		prev := data[slot&mask:]
		if prev[best] != probe || d == 0 || d > back {
			return
		}
		n := common.FindMatchLengthWithLimit(prev, cur, limit)
		if n >= 4 {
			if score := backwardReferenceScore(n, d); score > out.Score {
				out.Len, out.Distance, out.Score = n, d, score
				return
			}
		}
		h.searchDictionary(dict, cur, limit, back+gap, maxDistance, out, true)
		return
	}
	cur := data[pos&mask:]
	word := binary.LittleEndian.Uint64(cur)
	key := uint(word * h.multiplier >> h.shift)
	row := h.positions[key : key+width]
	initial := out.Score
	best := out.Len
	probe := cur[best]
	out.Len_code_delta = 0
	// A cached distance needs no explicit distance code.
	if d := uint(cache[0]); d != 0 && d <= pos {
		prev := data[(pos-d)&mask:]
		if prev[best] == probe {
			n := common.FindMatchLengthWithLimit(prev, cur, limit)
			if n >= 4 && backwardReferenceScoreUsingLastDistance(n) > initial {
				best = n
				out.Len, out.Distance, out.Score = n, d, backwardReferenceScoreUsingLastDistance(n)
				if n == limit {
					row[(pos>>3)&(width-1)] = uint32(pos)
					return
				}
				probe = cur[best]
			}
		}
	}
	for _, slot := range row {
		prev := data[uint(slot)&mask:]
		if prev[best] != probe || binary.LittleEndian.Uint32(prev) != uint32(word) {
			continue
		}
		d := pos - uint(slot)
		if d == 0 || d > back {
			continue
		}
		n := 4 + common.FindMatchLengthWithLimit(prev[4:], cur[4:], limit-4)
		if score := backwardReferenceScore(n, d); score > out.Score {
			out.Len, out.Distance, out.Score = n, d, score
			if n == limit {
				break
			}
			best = n
			probe = cur[best]
		}
	}
	row[(pos>>3)&(width-1)] = uint32(pos)
	if h.dictionary && out.Score == initial {
		h.searchDictionary(dict, cur, limit, back+gap, maxDistance, out, true)
	}
}
