// Copyright 2010 Google Inc. All Rights Reserved.
// Distributed under MIT license. See LICENSE for details.

package hash

import (
	"encoding/binary"

	"github.com/nijaru/brotli/internal/common"
)

// H5 and H6 differ only in how they hash the input. Specialize the word
// width so StoreRange doesn't need a runtime branch for every position.
type h5 = bucketHasher[uint32]
type h6 = bucketHasher[uint64]

// Each hash key owns a circular buffer of recent absolute positions. Only
// the counters need clearing between streams; stale positions are unreachable.
type bucketHasher[W uint32 | uint64] struct {
	hasherCommon
	shift     uint
	hashMask  uint64
	blockBits uint
	blockMask uint
	num       []uint16
	buckets   []uint32
}

func (*bucketHasher[W]) HashTypeLength() uint {
	if ^W(0) == 0xffffffff {
		return 4
	}
	return 8
}

func (h *bucketHasher[W]) StoreLookahead() uint { return h.HashTypeLength() }

func (h *bucketHasher[W]) Initialize(_ *common.EncoderParams) {
	h.shift = 8*h.HashTypeLength() - uint(h.params.Bucket_bits)
	h.hashMask = ^uint64(0) >> uint(64-8*h.params.Hash_len)
	h.blockBits = uint(h.params.Block_bits)
	h.blockMask = 1<<h.blockBits - 1
	h.num = make([]uint16, 1<<uint(h.params.Bucket_bits))
	h.buckets = make([]uint32, len(h.num)<<h.blockBits)
}

func (h *bucketHasher[W]) key(data []byte) uint {
	if h.HashTypeLength() == 4 {
		return uint(binary.LittleEndian.Uint32(data) * KHashMul32 >> h.shift)
	}
	word := binary.LittleEndian.Uint64(data) & h.hashMask
	return uint(word * kHashMul64Long >> h.shift)
}

func (h *bucketHasher[W]) Prepare(oneShot bool, size uint, data []byte) {
	if oneShot && size <= uint(len(h.num))>>6 {
		for i := range size {
			h.num[h.key(data[i:])] = 0
		}
		return
	}
	clear(h.num)
}

func (h *bucketHasher[W]) insert(key, pos uint) {
	i := uint(h.num[key]) & h.blockMask
	h.buckets[key<<h.blockBits+i] = uint32(pos)
	h.num[key]++
}

// With no separate short-prefix index, check a few recent candidates
// before passing over a bucket. A collision in its newest slot alone
// would otherwise hide useful copies on large inputs.
func (h *bucketHasher[W]) ScanLiterals(data []byte, mask, pos, end, window uint) uint {
	for ; pos < end; pos++ {
		cur := data[pos&mask:]
		key := h.key(cur)
		n := uint(h.num[key])
		for i := uint(1); i <= min(n, 4); i++ {
			prev := uint(h.buckets[(key<<h.blockBits)+((n-i)&h.blockMask)])
			if pos-prev > window {
				break
			}
			if binary.LittleEndian.Uint32(data[prev&mask:]) == binary.LittleEndian.Uint32(cur) {
				return pos
			}
		}
		h.insert(key, pos)
	}
	return pos
}

func (h *bucketHasher[W]) Store(data []byte, mask, pos uint) {
	h.insert(h.key(data[pos&mask:]), pos)
}

func (h *bucketHasher[W]) StoreRange(data []byte, mask, start, end uint) {
	num, buckets := h.num, h.buckets
	blockBits, blockMask := h.blockBits, h.blockMask
	insert := func(key, pos uint) {
		slot := uint(num[key]) & blockMask
		buckets[key<<blockBits+slot] = uint32(pos)
		num[key]++
	}
	i := start
	for ; i+4 <= end; i += 4 {
		// Compute independent keys before updating potentially shared buckets.
		k0 := h.key(data[i&mask:])
		k1 := h.key(data[(i+1)&mask:])
		k2 := h.key(data[(i+2)&mask:])
		k3 := h.key(data[(i+3)&mask:])
		insert(k0, i)
		insert(k1, i+1)
		insert(k2, i+2)
		insert(k3, i+3)
	}
	for ; i < end; i++ {
		h.Store(data, mask, i)
	}
}

func (h *bucketHasher[W]) StitchToPreviousBlock(size, pos uint, data []byte, mask uint) {
	if size >= h.HashTypeLength()-1 && pos >= 3 {
		h.StoreRange(data, mask, pos-3, pos)
	}
}

// Check the four real cache entries first. Each further group covers
// the six offsets around one entry; materialize it only if the prefix
// filter finds a possible match. Keep code order for scoring ties.
func checkRecent(data []byte, mask uint, cache []int, count int, pos, maxLen, maxBack, best uint, out *SearchResult) uint {
	best = checkGroup(data, mask, cache[:min(count, 4)], 0, pos, maxLen, maxBack, best, out)
	for start := 4; start < count && best < maxLen; start += 6 {
		base := cache[(start-4)/6]
		if common.NearPair(data, pos, mask, base) {
			offsets := [6]int{base - 1, base + 1, base - 2, base + 2, base - 3, base + 3}
			best = checkGroup(data, mask, offsets[:], start, pos, maxLen, maxBack, best, out)
		}
	}
	return best
}

func checkGroup(data []byte, mask uint, cache []int, start int, pos, maxLen, maxBack, bestLen uint, out *SearchResult) uint {
	cur := pos & mask
	if bestLen >= maxLen || cur+bestLen > mask {
		return bestLen
	}
	probe := data[cur+bestLen]
	// Recent distances have cheaper codes, so even a two-byte match can win.
	for i, d := range cache {
		code := start + i
		distance := uint(d)
		if distance == 0 || distance > pos || distance > maxBack {
			continue
		}
		prev := (pos - distance) & mask
		if prev+bestLen > mask || data[prev+bestLen] != probe {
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
			bestLen = n
			out.Len, out.Distance, out.Score = n, distance, score
			if bestLen >= maxLen || cur+bestLen > mask {
				return bestLen
			}
			probe = data[cur+bestLen]
		}
	}

	return bestLen
}

func (h *bucketHasher[W]) FindLongestMatch(dict *common.EncoderDictionary, data []byte, mask uint,
	cache []int, pos, maxLen, maxBack, gap, maxDistance uint, out *SearchResult,
) {
	cur := pos & mask
	initialScore, bestLen := out.Score, out.Len
	out.Len, out.Len_code_delta = 0, 0

	bestLen = checkRecent(data, mask, cache, h.params.Num_last_distances_to_check, pos, maxLen, maxBack, bestLen, out)

	key := h.key(data[cur:])
	bucket := h.buckets[key<<h.blockBits:]
	count := uint(h.num[key])
	stop := count - min(count, h.blockMask+1)
	if count > stop && cur+bestLen <= mask {
		// Probe the first byte past the best match. Both the byte and the
		// last valid candidate position stay fixed until the score improves.
		probe, last := data[cur+bestLen], mask-bestLen
		for i := count; i > stop; {
			i--
			prev := uint(bucket[i&h.blockMask])
			distance := pos - prev
			if distance > maxBack {
				break
			}
			prev &= mask
			if prev > last || data[prev+bestLen] != probe {
				continue
			}
			n := common.FindMatchLengthWithLimit(data[prev:], data[cur:], maxLen)
			if n < 4 {
				continue
			}
			score := backwardReferenceScore(n, distance)
			if score <= out.Score {
				continue
			}
			bestLen = n
			out.Len, out.Distance, out.Score = n, distance, score
			if cur+bestLen > mask {
				break
			}
			probe, last = data[cur+bestLen], mask-bestLen
		}
	}
	bucket[count&h.blockMask] = uint32(pos)
	h.num[key]++
	if out.Score == initialScore {
		h.searchDictionary(dict, data[cur:], maxLen, maxBack+gap, maxDistance, out, false)
	}
}
