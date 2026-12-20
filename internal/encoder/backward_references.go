package encoder

import (
	"github.com/nijaru/brotli/internal/common"
	"github.com/nijaru/brotli/internal/encoder/hash"
)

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

const (
	minMatchGain  = 100
	literalSample = 1024
)

// Estimate the opportunity cost of a four-byte copy from the literals
// left by the matcher, not the raw input (which also contains copies).
// Reserve eight bits for command overhead on cheap literal runs. For
// each bit above five per literal, credit the copy four more bits, down
// to the usual minimum gain for high-entropy data.
func matchThreshold(hist *[256]uint32) uint {
	price := common.BitsEntropy(hist[:]) / literalSample
	bits := 8 - 4*max(0, price-5)
	return hash.ScoreBase + uint(max(minMatchGain, bits*hash.ScorePerBit))
}

// Beyond the six exact insert codes a literal can extend an existing
// run without changing its command. Charge the marginal extra bits;
// a tie keeps the earlier match.
func delayPenalty(insert uint) uint {
	before := GetInsertExtra(GetInsertLengthCode(insert))
	after := GetInsertExtra(GetInsertLengthCode(insert + 1))
	return 1 + hash.ScorePerBit*uint(after-before)
}

// literalScanner can index a run of likely literals without doing a full
// search at each byte. The returned position is not yet indexed.
type literalScanner interface {
	ScanLiterals(data []byte, mask, pos, end, window uint) uint
}

// parseLazy advances the stream's match index and emits commands. A lookup
// also indexes its position, so a winning lookahead becomes the current
// candidate without searching (or inserting) that position twice.
func (s *State) parseLazy(data []byte, mask, pos, size uint) {
	switch h := s.Hasher_.(type) {
	case *hash.Quick[[6]byte]:
		parseQuick(s, h, data, mask, pos, size)
		return
	case *hash.Quick[[7]byte]:
		parseQuick(s, h, data, mask, pos, size)
		return
	case *hash.Quick[[8]byte]:
		parseQuick(s, h, data, mask, pos, size)
		return
	}
	minScore := uint(hash.ScoreBase + minMatchGain)
	var freq [256]uint32
	samples := 0
	// Sample literal prices for the exhaustive lazy parsers. Only the
	// two-index matchers spend extra lookahead on marginal insert costs.
	adaptive := s.Params.Quality >= MinQualityForExtensiveReferenceSearch
	h := s.Hasher_.(hash.Matcher)
	p := &s.Params
	cache := s.DistCache[:]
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
	initial := len(s.Commands)
	insert := s.LastInsertLen
	for pos+keyLen < end {
		*current = hash.SearchResult{Score: minScore}
		h.FindLongestMatch(&p.Dictionary, data, mask, cache, pos, end-pos, min(pos, window), 0, p.Dist.Max_distance, current)
		if current.Score <= minScore {
			if adaptive {
				// Sparse search intentionally samples only the probed positions.
				freq[data[pos&mask]]++
				samples++
				if samples == literalSample {
					minScore = matchThreshold(&freq)
					clear(freq[:])
					samples = 0
				}
			}
			pos++
			insert++
			// After a dozen misses, scan for the next repeated prefix.
			// Keep indexing every byte through medium-length literal fields;
			// on longer runs hand back to sparse search.
			const scanStart, scanLimit = 12, 128
			if insert >= scanStart && insert < scanLimit && pos+keyLen < end {
				if scanner, ok := h.(literalScanner); ok {
					stop := min(pos+(scanLimit-insert), end-keyLen)
					next := scanner.ScanLiterals(data, mask, pos, stop, window)
					insert += next - pos
					pos = next
					continue
				}
			}
			if pos > sparseAt {
				// Progressively thin the index during long literal runs.
				stride := sparseStride(pos, sparseAt, spree, 8)
				if adaptive && pos > sparseAt+32*spree && minScore == hash.ScoreBase+minMatchGain {
					// Long high-entropy runs rarely repay dense hash probes.
					stride = 16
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
			*ahead = hash.SearchResult{Score: minScore, Lookahead: true}
			if p.Quality < MinQualityForExtensiveReferenceSearch {
				ahead.Len = min(current.Len-1, end-pos-1)
			}
			h.FindLongestMatch(&p.Dictionary, data, mask, cache, pos+1, end-pos-1, min(pos+1, window), 0, p.Dist.Max_distance, ahead)
			penalty := uint(175)
			if (p.Hasher.Type_ == hash.DualIndex || p.Hasher.Type_ == hash.PhraseIndex) && insert >= 6 {
				penalty = delayPenalty(insert)
			}
			if ahead.Score < current.Score+penalty {
				break
			}
			pos++
			insert++
			current, ahead = ahead, current
		}

		length, distance := current.Len, current.Distance
		s.emitLazy(current, insert, min(pos, window), initial, size, end-pos-length)
		insert = 0
		sparseAt = pos + 2*length + spree

		first, last := historyRange(pos, length, distance, storeEnd)
		h.StoreRange(data, mask, first, last)
		pos += length
	}
	s.LastInsertLen = insert + end - pos
}

// Retain just the tail of highly periodic copies. Repeated inserts
// would evict useful history without adding new contexts.
func historyRange(pos, length, distance, storeEnd uint) (uint, uint) {
	first, last := pos+2, min(pos+length, storeEnd)
	if distance < length>>2 {
		first = min(last, max(first, pos+length-4*distance))
	}
	return first, last
}

func sparseStride(pos, sparseAt, spree, maxStride uint) uint {
	if pos > sparseAt+16*spree {
		return maxStride
	}
	if pos > sparseAt+4*spree {
		return 4
	}
	return 2
}

// Keep the quick matcher concrete throughout the loop. These plans have
// fixed match prices and need neither literal sampling nor a prefix scan.
func parseQuick[P hash.QuickPrefix](s *State, h *hash.Quick[P], data []byte, mask, pos, size uint) {
	minScore := uint(hash.ScoreBase + minMatchGain)
	p := &s.Params
	cache := s.DistCache[:]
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
	initial := len(s.Commands)
	insert := s.LastInsertLen
	for pos+keyLen < end {
		*current = hash.SearchResult{Score: minScore}
		h.FindLongestMatch(&p.Dictionary, data, mask, cache, pos, end-pos, min(pos, window), 0, p.Dist.Max_distance, current)
		if current.Score <= minScore {
			pos++
			insert++
			if pos > sparseAt {
				// After a sustained literal run, sample one position per 16 bytes.
				stride := sparseStride(pos, sparseAt, spree, 16)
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
			*ahead = hash.SearchResult{Score: minScore, Lookahead: true}
			ahead.Len = min(current.Len-1, end-pos-1)
			h.FindLongestMatch(&p.Dictionary, data, mask, cache, pos+1, end-pos-1, min(pos+1, window), 0, p.Dist.Max_distance, ahead)
			if ahead.Score < current.Score+175 {
				break
			}
			pos++
			insert++
			current, ahead = ahead, current
		}

		length, distance := current.Len, current.Distance
		s.emitLazy(current, insert, min(pos, window), initial, size, end-pos-length)
		insert = 0
		sparseAt = pos + 2*length + spree

		first, last := historyRange(pos, length, distance, storeEnd)
		h.StoreRange(data, mask, first, last)
		pos += length
	}
	s.LastInsertLen = insert + end - pos
}

func (s *State) emitLazy(current *hash.SearchResult, insert, maxBack uint, initial int, size, left uint) {
	p := &s.Params
	cache := s.DistCache[:]
	length, distance := current.Len, current.Distance
	code := computeDistanceCode(distance, maxBack, cache)
	if distance <= maxBack && code != 0 {
		cache[3], cache[2], cache[1], cache[0] = cache[2], cache[1], cache[0], int(distance)
	}
	if len(s.Commands) == cap(s.Commands) {
		s.growLazyCommands(len(s.Commands)-initial, size, left)
	}
	cmd := Command{
		Insert_len_: uint32(insert),
		Copy_len_:   uint32(uint32(length) | uint32(byte(int8(current.Len_code_delta)))<<25),
	}
	common.PrefixEncodeCopyDistance(code,
		uint(p.Dist.Num_direct_distance_codes), uint(p.Dist.Distance_postfix_bits),
		&cmd.Dist_prefix_, &cmd.Dist_extra_)
	GetLengthCode(insert, uint(int(length)+current.Len_code_delta), cmd.Dist_prefix_&0x3FF == 0, &cmd.Cmd_prefix_)
	s.Commands = append(s.Commands, cmd)
	s.NumLiterals += insert
}

// Sample command density before projecting the rest of the block. Pure
// literal runs never call this, and long repeats need only the first batch.
func (s *State) growLazyCommands(copies int, size, remaining uint) {
	const sample = 64
	extra := uint(sample)
	if copies >= sample {
		consumed := size - remaining
		// Several input blocks may share a command buffer. Only project
		// ahead on the first block, and never beyond the first MiB.
		if s.LastProcessedPos == 0 {
			remaining = max(size, min(s.Params.Size_hint, 1<<20, maxMetablockSize(&s.Params))) - consumed
		}
		extra = uint(uint64(copies+1) * uint64(remaining) / uint64(consumed))
		extra += extra / 2
		if s.Plan.Quality < MinQualityForBlockSplit {
			extra = min(extra, MaxNumDelayedSymbols)
		}
	}
	// Every copy consumes at least two bytes.
	s.Commands = reserveCommands(s.Commands, 1+int(min(extra, remaining/2)))
}
