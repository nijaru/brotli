package common

// Copyright 2013 Google Inc. All Rights Reserved.
// Distributed under the MIT license. See LICENSE.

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

const (
	oneSymbolHistogramCost   = 12.0
	twoSymbolHistogramCost   = 20.0
	threeSymbolHistogramCost = 28.0
	fourSymbolHistogramCost  = 37.0
)

// MergedPopulationCost estimates the Huffman tree and payload cost of the
// combined population without materializing it.
func MergedPopulationCost(a, b []uint32, total uint) float64 {
	if total == 0 {
		return oneSymbolHistogramCost
	}
	b = b[:len(a)]
	var values [4]uint32
	live := 0
	for i, x := range a {
		n := x + b[i]
		if n == 0 {
			continue
		}
		if live < 4 {
			values[live] = n
		}
		live++
		if live > 4 {
			break
		}
	}
	switch live {
	case 1:
		return oneSymbolHistogramCost
	case 2:
		return twoSymbolHistogramCost + float64(total)
	case 3:
		return threeSymbolHistogramCost + 2*float64(total) - float64(max(values[0], values[1], values[2]))
	case 4:
		for i := 0; i < 4; i++ {
			for j := i + 1; j < 4; j++ {
				if values[j] > values[i] {
					values[i], values[j] = values[j], values[i]
				}
			}
		}
		h23 := values[2] + values[3]
		return fourSymbolHistogramCost + 3*float64(h23) + 2*float64(values[0]+values[1]) - float64(max(h23, values[0]))
	}
	maxDepth := uint(1)
	var depthHisto [CodeLengthCodes]uint32
	log2Total := FastLog2(total)
	bits := 0.0
	var zeroRun uint32
	for i, x := range a {
		n := x + b[i]
		if n == 0 {
			zeroRun++
			continue
		}
		if zeroRun != 0 {
			if zeroRun < 3 {
				depthHisto[0] += zeroRun
			} else {
				for reps := zeroRun - 2; reps > 0; reps >>= 3 {
					depthHisto[RepeatZeroCodeLength]++
					bits += 3
				}
			}
			zeroRun = 0
		}
		log2p := log2Total - FastLog2(uint(n))
		bits += float64(n) * log2p
		depth := uint(log2p + 0.5)
		if depth > 15 {
			depth = 15
		}
		if depth > maxDepth {
			maxDepth = depth
		}
		depthHisto[depth]++
	}
	bits += float64(18 + 2*maxDepth)
	bits += BitsEntropy(depthHisto[:])
	return bits
}
