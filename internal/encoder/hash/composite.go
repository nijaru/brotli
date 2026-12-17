package hash

import (
	"github.com/nijaru/brotli/internal/common"
)

/* Copyright 2018 Google Inc. All Rights Reserved.

   Distributed under MIT license.
   See file LICENSE for detail or copy at https://opensource.org/licenses/MIT
*/

// A composite pairs a short-match hasher with a rolling long-distance search.
type hashComposite struct {
	hasherCommon
	ha, hb Handle
}

func (h *hashComposite) HashTypeLength() uint {
	return max(h.ha.HashTypeLength(), h.hb.HashTypeLength())
}

func (h *hashComposite) StoreLookahead() uint {
	return max(h.ha.StoreLookahead(), h.hb.StoreLookahead())
}

func (h *hashComposite) Initialize(params *common.EncoderParams) {
	for _, child := range []Handle{h.ha, h.hb} {
		child.Common().params = params.Hasher
		child.Initialize(params)
	}
}

func (h *hashComposite) Prepare(oneShot bool, size uint, data []byte) {
	for _, child := range []Handle{h.ha, h.hb} {
		c := child.Common()
		c.dict_num_lookups, c.dict_num_matches = 0, 0
		child.Prepare(oneShot, size, data)
	}
}

func (h *hashComposite) Store(data []byte, mask uint, ix uint) {
	h.ha.Store(data, mask, ix)
	h.hb.Store(data, mask, ix)
}

func (h *hashComposite) StoreRange(data []byte, mask uint, ix_start uint, ix_end uint) {
	h.ha.StoreRange(data, mask, ix_start, ix_end)
	h.hb.StoreRange(data, mask, ix_start, ix_end)
}

func (h *hashComposite) StitchToPreviousBlock(
	num_bytes uint,
	position uint,
	ringbuffer []byte,
	ring_buffer_mask uint,
) {
	h.ha.StitchToPreviousBlock(num_bytes, position, ringbuffer, ring_buffer_mask)
	h.hb.StitchToPreviousBlock(num_bytes, position, ringbuffer, ring_buffer_mask)
}

func (h *hashComposite) PrepareDistanceCache(distance_cache []int) {
	h.ha.PrepareDistanceCache(distance_cache)
	h.hb.PrepareDistanceCache(distance_cache)
}

func (h *hashComposite) FindLongestMatch(
	dictionary *common.EncoderDictionary,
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
	h.ha.FindLongestMatch(
		dictionary,
		data,
		ring_buffer_mask,
		distance_cache,
		cur_ix,
		max_length,
		max_backward,
		gap,
		max_distance,
		out,
	)
	h.hb.FindLongestMatch(
		dictionary,
		data,
		ring_buffer_mask,
		distance_cache,
		cur_ix,
		max_length,
		max_backward,
		gap,
		max_distance,
		out,
	)
}
