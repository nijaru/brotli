package hash

import "github.com/nijaru/brotli/internal/common"

/* Copyright 2018 Google Inc. All Rights Reserved.

   Distributed under MIT license.
   See file LICENSE for detail or copy at https://opensource.org/licenses/MIT
*/

// The primary matcher controls lookahead and stores. The rolling matcher
// catches up lazily and never prevents a short match near the block end.
type hashComposite struct {
	hasherCommon
	primary Matcher
	rolling hashRolling
}

func (h *hashComposite) HashTypeLength() uint { return h.primary.HashTypeLength() }
func (h *hashComposite) StoreLookahead() uint { return h.primary.StoreLookahead() }

func (h *hashComposite) Initialize(params *common.EncoderParams) {
	h.primary.Common().params = params.Hasher
	h.primary.Initialize(params)
}

func (h *hashComposite) Prepare(oneShot bool, size uint, data []byte) {
	c := h.primary.Common()
	c.dict_num_lookups, c.dict_num_matches = 0, 0
	h.primary.Prepare(oneShot, size, data)
	h.rolling.reset()
}

func (h *hashComposite) Store(data []byte, mask, pos uint) {
	h.primary.Store(data, mask, pos)
}

func (h *hashComposite) StoreRange(data []byte, mask, start, end uint) {
	h.primary.StoreRange(data, mask, start, end)
}

func (h *hashComposite) StitchToPreviousBlock(size, pos uint, data []byte, mask uint) {
	h.primary.StitchToPreviousBlock(size, pos, data, mask)
	h.rolling.seed(size, pos, data, mask)
}

func (h *hashComposite) FindLongestMatch(dict *common.EncoderDictionary, data []byte, mask uint, cache []int, pos, limit, back, gap, maxDistance uint, out *SearchResult) {
	h.primary.FindLongestMatch(dict, data, mask, cache, pos, limit, back, gap, maxDistance, out)
	h.rolling.search(data, mask, pos, limit, back, out)
}
