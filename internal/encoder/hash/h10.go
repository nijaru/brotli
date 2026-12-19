package hash

import (
	"encoding/binary"
	"math/bits"

	"github.com/nijaru/brotli/internal/common"
)

/* Copyright 2016 Google Inc. All Rights Reserved.

   Distributed under MIT license.
   See file LICENSE for detail or copy at https://opensource.org/licenses/MIT
*/

func (*H10) HashTypeLength() uint {
	return 4
}

func (*H10) StoreLookahead() uint {
	return 128
}

// Each hash bucket is a tree ordered by the next 128 input bytes.
// Its root is the most recent position. Each descent splits the older
// tree into the left and right children of the new root.
type H10 struct {
	hasherCommon
	windowMask uint
	roots      [1 << 17]uint32
	invalid    uint32
	forest     []uint32
}

const maxPooledForestNodes = 4 << 20

// TrimForest drops links beyond the default 22-bit window. The next
// stream rebuilds its roots in Prepare and grows links before stitching.
func (h *H10) TrimForest() {
	if cap(h.forest) > 2*maxPooledForestNodes {
		h.forest = nil
	}
}

func (h *H10) Initialize(params *common.EncoderParams) {
	h.windowMask = 1<<params.Lgwin - 1
	h.invalid = uint32(-h.windowMask)
	// Reserve known input once across chunks. A large advertised window
	// alone must not force a multi-gigabyte allocation.
	nodes := min(params.Size_hint, h.windowMask+1, maxPooledForestNodes)
	h.forest = make([]uint32, 2*nodes)
}

func (h *H10) Prepare(bool, uint, []byte) {
	for i := range h.roots {
		h.roots[i] = h.invalid
	}
}

// Compare from a known shared prefix. Big-endian words give both the
// lexicographic branch and the first differing byte from the same loads.
func comparePrefix(a, b []byte, matched, limit uint) (uint, bool) {
	for matched+8 <= limit {
		x := binary.BigEndian.Uint64(a[matched:])
		y := binary.BigEndian.Uint64(b[matched:])
		if x != y {
			return matched + uint(bits.LeadingZeros64(x^y)>>3), x > y
		}
		matched += 8
	}
	for matched < limit {
		if a[matched] != b[matched] {
			return matched, a[matched] > b[matched]
		}
		matched++
	}
	return matched, false
}

// search reports only improvements, in increasing distance order. With
// less than 128 bytes of lookahead the sort order isn't final: search
// without mutating the tree and let the next block stitch the tail.
func (h *H10) search(data []byte, mask, pos, limit, back uint, matches []BackwardMatch) (int, uint) {
	if limit < 128 {
		return h.searchNoInsert(data, mask, pos, limit, back, matches)
	}
	cur := data[pos&mask:]
	key := binary.LittleEndian.Uint32(cur) * KHashMul32 >> (32 - 17)
	prev := uint(h.roots[key])
	h.roots[key] = uint32(pos)
	forest := h.forest
	left := 2 * (pos & h.windowMask)
	right := left + 1
	var lo, hi uint
	best := uint(1)
	n := 0
	for range 64 {
		distance := pos - prev
		if distance == 0 || distance > back {
			break
		}
		length, greater := comparePrefix(cur, data[prev&mask:], min(lo, hi), limit)
		if matches != nil && length > best {
			best = length
			initBackwardMatch(&matches[n], distance, length)
			n++
		}
		child := 2 * (prev & h.windowMask)
		if length >= 128 || length == limit {
			forest[left], forest[right] = forest[child], forest[child+1]
			return n, best
		}
		if greater {
			lo = length
			forest[left] = uint32(prev)
			left = child + 1
			prev = uint(forest[left])
		} else {
			hi = length
			forest[right] = uint32(prev)
			right = child
			prev = uint(forest[right])
		}
	}
	forest[left], forest[right] = h.invalid, h.invalid
	return n, best
}

func (h *H10) searchNoInsert(data []byte, mask, pos, limit, back uint, matches []BackwardMatch) (int, uint) {
	cur := data[pos&mask:]
	key := binary.LittleEndian.Uint32(cur) * KHashMul32 >> (32 - 17)
	prev := uint(h.roots[key])
	forest := h.forest
	var lo, hi uint
	best := uint(1)
	n := 0
	for range 64 {
		distance := pos - prev
		if distance == 0 || distance > back {
			break
		}
		length, greater := comparePrefix(cur, data[prev&mask:], min(lo, hi), limit)
		if matches != nil && length > best {
			best = length
			initBackwardMatch(&matches[n], distance, length)
			n++
		}
		child := 2 * (prev & h.windowMask)
		if length >= 128 || length == limit {
			return n, best
		}
		if greater {
			lo = length
			prev = uint(forest[child+1])
		} else {
			hi = length
			prev = uint(forest[child])
		}
	}
	return n, best
}

// FindMatches returns successively longer copies. The parser separately
// considers two- and three-byte copies using its recent distance codes.
func (h *H10) FindMatches(data []byte, mask, pos, limit, back uint, params *common.EncoderParams, matches []BackwardMatch) uint {
	n, best := h.search(data, mask, pos, limit, back, matches)
	first := max(best+1, 4)
	last := min(common.MaxStaticDictionaryMatchLen, limit)
	if first > last || first > 24 {
		return uint(n)
	}
	var words [common.MaxStaticDictionaryMatchLen + 1]uint32
	if common.FindAllStaticDictionaryMatches(&params.Dictionary, data[pos&mask:], first, limit, words[:]) {
		for length := first; length <= last; length++ {
			id := words[length]
			if id == common.KInvalidMatch {
				continue
			}
			distance := back + uint(id>>5) + 1
			if distance <= params.Dist.Max_distance {
				initDictionaryBackwardMatch(&matches[n], distance, length, uint(id&31))
				n++
			}
		}
	}
	return uint(n)
}

func (h *H10) Store(data []byte, mask, pos uint) {
	h.search(data, mask, pos, 128, h.windowMask+1-common.WindowGap, nil)
}

func (h *H10) StoreRange(data []byte, mask, start, end uint) {
	// Index the tail densely. Sample the interior only for long skips.
	tail := max(start, end-min(end, 63))
	if tail >= start+512 {
		for i := start; i < tail; i += 8 {
			h.Store(data, mask, i)
		}
	}
	for i := tail; i < end; i++ {
		h.Store(data, mask, i)
	}
}

func (h *H10) StitchToPreviousBlock(
	num_bytes uint,
	position uint,
	ringbuffer []byte,
	ringbuffer_mask uint,
) {
	// Before the first wrap, every live node has an absolute index below
	// the end of this block. Grow geometrically without changing the mask:
	// previously stored child indices must stay valid across growth.
	nodes := min(position+num_bytes, h.windowMask+1)
	if nodes > uint(len(h.forest))/2 {
		nodes = min(max(nodes, uint(len(h.forest))), h.windowMask+1)
		forest := make([]uint32, 2*nodes)
		if position != 0 {
			copy(forest, h.forest)
		}
		h.forest = forest
	}
	// Insert exactly the positions that gained a full comparison prefix,
	// even when several short flushes together supplied the lookahead.
	const tail = 127
	if position+num_bytes > tail {
		for i := position - min(position, tail); i < min(position, position+num_bytes-tail); i++ {
			// At the join, older bytes may already have been overwritten.
			back := h.windowMask - max(uint(common.WindowGap-1), position-i)
			h.search(ringbuffer, ringbuffer_mask, i, 128, back, nil)
		}
	}
}

// At most one improvement per tree level and one per dictionary length.
const MaxNumMatchesH10 = 64 + common.MaxStaticDictionaryMatchLen

func (*H10) FindLongestMatch(
	dict *common.EncoderDictionary,
	data []byte,
	ring_buffer_mask uint,
	distance_cache []int,
	cur_ix uint,
	max_length uint,
	max_backward uint,
	gap uint,
	max_distance uint,
	out *SearchResult,
) {
	panic("unimplemented")
}
