package hash

import "github.com/nijaru/brotli/internal/common"

/* Copyright 2018 Google Inc. All Rights Reserved.

   Distributed under MIT license.
   See file LICENSE for detail or copy at https://opensource.org/licenses/MIT
*/

const (
	rollingFactor uint32 = 69069
	rollingSlots         = 1 << 24
	rollingWidth         = 32
)

// Long-distance backup for the short matcher. Sample every byte or every
// fourth byte of a 32-byte window. Only one in 64 hashes indexes the table.
type hashRolling struct {
	jump          uint
	next          uint
	state, remove uint32
	table         []uint32
}

func (h *hashRolling) reset() {
	clear(h.table)
	// Coefficient of the outgoing byte after advancing, modulo 2^32.
	h.remove = 1
	for i := uint(0); i < rollingWidth; i += h.jump {
		h.remove *= rollingFactor
	}
}

// Start at the first aligned window wholly inside the new block. The
// logical window can straddle the end of the physical ring.
func (h *hashRolling) seed(size, pos uint, data []byte, mask uint) {
	skip := -pos & (h.jump - 1)
	h.next = pos + skip
	if size < skip+rollingWidth {
		return
	}
	if h.table == nil {
		h.table = make([]uint32, rollingSlots)
	}
	h.state = 0
	for i := uint(0); i < rollingWidth; i += h.jump {
		h.state = rollingFactor*h.state + uint32(data[(h.next+i)&mask]) + 1
	}
}

// Advance through positions skipped by the short matcher. Complementing
// stored positions lets zero represent an empty slot, even at position 0.
func (h *hashRolling) search(data []byte, mask, cur, limit, back uint, out *SearchResult) {
	if cur&(h.jump-1) != 0 || limit < rollingWidth {
		return
	}
	for pos := h.next; pos <= cur; pos += h.jump {
		code := h.state & (rollingSlots*64 - 1)
		rem := uint32(data[pos&mask]) + 1
		add := uint32(data[(pos+rollingWidth)&mask]) + 1
		h.state = rollingFactor*h.state + add - h.remove*rem
		if code >= rollingSlots {
			continue
		}
		entry := h.table[code]
		h.table[code] = ^uint32(pos)
		if pos != cur || entry == 0 {
			continue
		}
		// Subtract modulo 2^32 for streams longer than 4 GiB.
		prev := ^entry
		distance := uint(uint32(cur) - prev)
		if distance > back {
			continue
		}
		n := common.FindMatchLengthWithLimit(data[uint(prev)&mask:], data[cur&mask:], limit)
		if n >= 4 && n > out.Len {
			if score := backwardReferenceScore(n, distance); score > out.Score {
				out.Len, out.Distance, out.Score, out.Len_code_delta = n, distance, score, 0
			}
		}
	}
	h.next = cur + h.jump
}
