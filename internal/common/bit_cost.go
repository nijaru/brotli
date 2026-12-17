package common

// Copyright 2013 Google Inc. All Rights Reserved.
// Distributed under the MIT license. See LICENSE.

import "math/bits"

// Histogram comparisons repeatedly price the same small counts.
var countBits = func() [2048]float64 {
	var table [2048]float64
	for i := 1; i < len(table); i++ {
		table[i] = float64(i) * FastLog2(uint(i))
	}
	return table
}()

func xlogx(n uint) float64 {
	if n < uint(len(countBits)) {
		return countBits[n]
	}
	return float64(n) * FastLog2(n)
}

func entropy(counts []uint32) (float64, uint) {
	var total uint
	var cost float64
	for _, n := range counts {
		total += uint(n)
		cost -= xlogx(uint(n))
	}
	return cost + xlogx(total), total
}

func ShannonEntropy(counts []uint32) float64 {
	cost, _ := entropy(counts)
	return cost
}

// BitsEntropy charges at least one bit per symbol for greedy splitting.
func BitsEntropy(counts []uint32) float64 {
	cost, total := entropy(counts)
	return max(cost, float64(total))
}

// MergedBitsEntropy scores a candidate without copying either histogram.
// The distance splitter prices only a prefix of the distance alphabet.
func MergedBitsEntropy(a, b []uint32) float64 {
	b = b[:len(a)]
	var total uint
	var cost float64
	for i, x := range a {
		n := uint(x + b[i])
		total += n
		cost -= xlogx(n)
	}
	return max(cost+xlogx(total), float64(total))
}

var emptyCounts [NumDistanceSymbols]uint32

func PopulationCost(counts []uint32, total uint) float64 {
	return MergedPopulationCost(counts, emptyCounts[:], total)
}

// MergedPopulationCost estimates a Huffman tree and its payload directly
// from two populations. The clustering search only materializes accepted
// merges. The first slice determines the alphabet size.
func MergedPopulationCost(a, b []uint32, total uint) float64 {
	width := bits.Len(uint(len(a) - 1))
	if total == 0 {
		return float64(4 + width)
	}
	b = b[:len(a)]
	var largest, second uint32
	var live, zeroBits, next int
	var entropy float64
	for i, x := range a {
		n := x + b[i]
		if n == 0 {
			continue
		}
		live++
		if live <= 4 {
			second = max(second, min(largest, n))
			largest = max(largest, n)
		}
		entropy -= xlogx(uint(n))
		// Code 17 encodes zero runs in base eight. Trailing zeros are omitted.
		if gap := i - next; gap > 0 {
			zeroBits += min(2*gap, 5*((bits.Len(uint(gap))+2)/3))
		}
		next = i + 1
	}
	// Simple trees store literal symbol IDs and have only two possible
	// four-symbol shapes: 2/2/2/2 or 1/2/3/3.
	header := float64(4 + width*live)
	sum := float64(total)
	switch live {
	case 1:
		return header
	case 2:
		return header + sum
	case 3:
		return header + 2*sum - float64(largest)
	case 4:
		return header + 1 + min(2*sum, 3*sum-2*float64(largest)-float64(second))
	}
	// Approximate the code-length tree with a fixed setup cost and
	// 2.5 bits per nonzero depth, plus the zero runs measured above.
	return xlogx(total) + entropy + float64(32+zeroBits) + 2.5*float64(live)
}
