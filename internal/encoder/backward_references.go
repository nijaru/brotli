package encoder

import "github.com/nijaru/brotli/internal/common"

/* Copyright 2013 Google Inc. All Rights Reserved.

   Distributed under MIT license.
   See file LICENSE for detail or copy at https://opensource.org/licenses/MIT
*/

/* Function to find backward reference copies. */

func computeDistanceCode(distance uint, max_distance uint, dist_cache []int) uint {
	if distance <= max_distance {
		var distance_plus_3 uint = distance + 3
		var offset0 uint = distance_plus_3 - uint(dist_cache[0])
		var offset1 uint = distance_plus_3 - uint(dist_cache[1])
		if distance == uint(dist_cache[0]) {
			return 0
		} else if distance == uint(dist_cache[1]) {
			return 1
		} else if offset0 < 7 {
			return (0x9750468 >> (4 * offset0)) & 0xF
		} else if offset1 < 7 {
			return (0xFDB1ACE >> (4 * offset1)) & 0xF
		} else if distance == uint(dist_cache[2]) {
			return 2
		} else if distance == uint(dist_cache[3]) {
			return 3
		}
	}

	return distance + common.NumDistanceShortCodes - 1
}

// parseLazy advances the stream's match index and emits commands. A lookup
// also indexes its position, so a winning lookahead becomes the current
// candidate without searching (or inserting) that position twice.
func (s *State) parseLazy(data []byte, mask, pos, size uint) {
	const minScore = ScoreBase + 100
	const delayCost = 175
	h := s.Hasher_
	p := &s.Params
	cache := s.DistCache[:]
	h.PrepareDistanceCache(cache)
	current, ahead := &s.candidates[0], &s.candidates[1]
	window := common.MaxBackwardLimit(p.Lgwin)
	end := pos + size
	keyLen, lookahead := h.HashTypeLength(), h.StoreLookahead()
	storeEnd := pos
	if size >= lookahead {
		storeEnd = end - lookahead + 1
	}
	spree := literalSpreeLengthForSparseSearch(p)
	sparseAt := pos + spree
	insert := s.LastInsertLen
	for pos+keyLen < end {
		*current = SearchResult{Score: minScore}
		h.FindLongestMatch(&p.Dictionary, data, mask, cache, pos, end-pos, min(pos, window), 0, p.Dist.Max_distance, current)
		if current.Score <= minScore {
			pos++
			insert++
			if pos > sparseAt {
				// Progressively thin the index during long literal runs.
				stride := uint(2)
				if pos > sparseAt+16*spree {
					stride = 8
				} else if pos > sparseAt+4*spree {
					stride = 4
				}
				stop := min(pos+4*stride, end-max(lookahead-1, stride))
				for pos < stop {
					h.Store(data, mask, pos)
					pos += stride
					insert += stride
				}
			}
			continue
		}

		for delay := 0; delay < 4 && pos+keyLen < end; delay++ {
			*ahead = SearchResult{Score: minScore}
			if p.Quality < MinQualityForExtensiveReferenceSearch {
				ahead.Len = min(current.Len-1, end-pos-1)
			}
			h.FindLongestMatch(&p.Dictionary, data, mask, cache, pos+1, end-pos-1, min(pos+1, window), 0, p.Dist.Max_distance, ahead)
			if ahead.Score < current.Score+delayCost {
				break
			}
			pos++
			insert++
			current, ahead = ahead, current
		}

		length, distance := current.Len, current.Distance
		maxBack := min(pos, window)
		code := computeDistanceCode(distance, maxBack, cache)
		if distance <= maxBack && code != 0 {
			cache[3], cache[2], cache[1], cache[0] = cache[2], cache[1], cache[0], int(distance)
			h.PrepareDistanceCache(cache)
		}
		s.Commands = append(s.Commands, MakeCommand(&p.Dist, insert, length, current.Len_code_delta, code))
		s.NumLiterals += insert
		insert = 0
		sparseAt = pos + 2*length + spree

		// Retain just the tail of highly periodic copies. Repeated inserts
		// would evict useful history without adding new contexts.
		first, last := pos+2, min(pos+length, storeEnd)
		if distance < length>>2 {
			first = min(last, max(first, pos+length-4*distance))
		}
		h.StoreRange(data, mask, first, last)
		pos += length
	}
	s.LastInsertLen = insert + end - pos
}
