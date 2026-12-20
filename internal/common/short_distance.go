package common

import "encoding/binary"

// ShortDistance expands one of Brotli's sixteen short codes using only
// the four distances actually stored in the stream's cache.
func ShortDistance(cache []int, code int) uint {
	return uint(cache[shortBase[code]] + int(shortDelta[code]))
}

var shortBase = [16]byte{0, 1, 2, 3, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 1, 1}
var shortDelta = [16]int8{0, 0, 0, 0, -1, 1, -2, 2, -3, 3, -1, 1, -2, 2, -3, 3}

// NearPair reports whether any of the six offsets can match two bytes.
// At a ring boundary let the caller check candidates individually.
func NearPair(data []byte, center, mask uint, a, b byte) bool {
	p := (center - 3) & mask
	if p+7 > mask || p+7 >= uint(len(data)) {
		return true
	}
	return pairMatches(binary.LittleEndian.Uint64(data[p:]), a, b)
}

// pairMatches tests the seven overlapping pairs in a little-endian word.
// Exclude the center pair, which direct distance codes check separately.
// A lane is zero only when both bytes match. Set the center and the
// incomplete last lane to nonzero before testing for any zero byte.
func pairMatches(word uint64, a, b byte) bool {
	const ones = 0x0101010101010101
	const highs = ones * 128
	x := word ^ uint64(a)*ones
	y := word ^ uint64(b)*ones
	diff := x | y>>8 | 0x8000000080000000
	return (diff-ones)&^diff&highs != 0
}
