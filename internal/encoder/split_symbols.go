package encoder

// Copyright 2013 Google Inc. All Rights Reserved.
// Distributed under the MIT license. See LICENSE.

import "github.com/nijaru/brotli/internal/common"

// The three alphabets share the path search. Only clustering needs the
// format-specific histogram types and their population cost functions.
type splitModel[T byte | uint16, H any] struct {
	alphabet, perHistogram, maxHistograms, stride int
	switchCost                                    float64
	add                                           func(*H, []T, uint)
	price                                         func(*H)
	combine                                       func([]H, []uint32, []uint32, []uint32, []HistogramPair, uint, uint, uint, uint) uint
	distance                                      func(*H, *H) float64
}

const maxSplitModels = 100

var literalModel = splitModel[byte, common.HistogramLiteral]{
	common.NumLiteralSymbols, 544, maxSplitModels, 70, 28.1,
	common.HistogramAddVectorLiteral,
	func(h *common.HistogramLiteral) { h.Bit_cost_ = common.PopulationCostLiteral(h) },
	HistogramCombineLiteral, HistogramBitCostDistanceLiteral,
}
var commandModel = splitModel[uint16, common.HistogramCommand]{
	common.NumCommandSymbols, 530, 50, 40, 13.5,
	common.HistogramAddVectorCommand,
	func(h *common.HistogramCommand) { h.Bit_cost_ = common.PopulationCostCommand(h) },
	HistogramCombineCommand, HistogramBitCostDistanceCommand,
}
var distanceModel = splitModel[uint16, common.HistogramDistance]{
	common.NumDistanceSymbols, 544, 50, 40, 14.6,
	common.HistogramAddVectorDistance,
	func(h *common.HistogramDistance) { h.Bit_cost_ = common.PopulationCostDistance(h) },
	HistogramCombineDistance, HistogramBitCostDistanceDistance,
}

type splitWorkspace struct {
	literals, ids, previous, switches          []byte
	codes                                      []uint16
	counts                                     []uint32
	costs                                      []float64
	lengths, symbols, sizes, clusters, indices []uint32
	pairs                                      []HistogramPair
	literalHist                                []common.HistogramLiteral
	commandHist                                []common.HistogramCommand
	distanceHist                               []common.HistogramDistance
}

// Keep normal blocks warm, but don't let a single large traceback or
// unusually fragmented input determine the pool's steady-state footprint.
func (w *splitWorkspace) trim() {
	if cap(w.switches) > 2<<20 ||
		cap(w.ids) > 256<<10 ||
		cap(w.codes) > 256<<10 ||
		cap(w.literals) > 256<<10 ||
		cap(w.pairs) > 8192 ||
		cap(w.literalHist) > 512 ||
		cap(w.commandHist) > 256 ||
		cap(w.distanceHist) > 128 ||
		cap(w.lengths) > 8192 {
		*w = splitWorkspace{}
	}
}

// scratch returns uninitialized storage; callers must overwrite before use.
func scratch[T any](buf *[]T, n int) []T {
	if cap(*buf) < n {
		*buf = make([]T, n)
	}
	return (*buf)[:n]
}

func splitSymbols[T byte | uint16, H any](w *splitWorkspace, data []T, iterations int, out *BlockSplit, m splitModel[T, H], hist *[]H) {
	n := len(data)
	k := min(n/m.perHistogram+1, m.maxHistograms)
	if k == 1 {
		out.Num_types = 1
		if n != 0 {
			out.Types = append(out.Types, 0)
			out.Lengths = append(out.Lengths, uint32(n))
			out.Num_blocks = 1
		}
		return
	}
	ids := scratch(&w.ids, n)
	previous := scratch(&w.previous, n)
	counts := scratch(&w.counts, k*m.alphabet)
	clear(counts)
	var totals [maxSplitModels]uint
	// Seed each model with a stratified sample, then refine with a second
	// deterministic sequence. Accumulate directly instead of merging samples.
	seed := uint32(7)
	for i := range k {
		pos := n * i / k
		if i != 0 {
			pos += int(myRand(&seed) % uint32(n/k))
		}
		pos = min(pos, n-m.stride-1)
		for _, symbol := range data[pos : pos+m.stride] {
			counts[i*m.alphabet+int(symbol)]++
		}
		totals[i] = uint(m.stride)
	}
	seed = 7
	samples := 2*n/m.stride + 100
	for range (samples + k - 1) / k {
		for i := range k {
			pos := int(myRand(&seed) % uint32(n-m.stride+1))
			for _, symbol := range data[pos : pos+m.stride] {
				counts[i*m.alphabet+int(symbol)]++
			}
			totals[i] += uint(m.stride)
		}
	}
	costs := scratch(&w.costs, len(counts))
	blocks := 1
	for pass := range iterations {
		// Transpose once so the inner path search reads contiguous costs.
		for j := range k {
			base := float64(common.Log2FloorNonZero(totals[j]))
			for symbol, count := range counts[j*m.alphabet:][:m.alphabet] {
				costs[symbol*k+j] = base - bitCost(uint(count))
			}
		}
		blocks = findSplitPath(data, ids, k, costs, m.switchCost, scratch(&w.switches, n*((k+7)/8)))
		if blocks == 1 || pass+1 == iterations {
			break
		}
		// Assign dense IDs in order of first use while rebuilding the models.
		var remap [maxSplitModels]byte
		stable := pass > 0
		clear(counts[:k*m.alphabet])
		clear(totals[:k])
		k = 0
		for i, id := range ids {
			if remap[id] == 0 {
				k++
				remap[id] = byte(k)
			}
			ids[i] = remap[id] - 1
			if previous[i] != ids[i] {
				stable = false
			}
			j := int(ids[i])
			totals[j]++
			counts[j*m.alphabet+int(data[i])]++
		}
		// Identical assignments rebuild identical models. All remaining
		// passes would repeat the same deterministic path search.
		if stable {
			break
		}
		previous, ids = ids, previous
	}
	clusterSplit(w, data, ids, blocks, out, m, hist)
}

func findSplitPath[T byte | uint16](data []T, ids []byte, k int, costs []float64, penalty float64, switches []byte) int {
	var running [maxSplitModels]float64
	cost := running[:k]
	width := (k + 7) / 8
	clear(switches)
	for i, symbol := range data {
		row := costs[int(symbol)*k:][:k]
		best := 1e99
		for j, v := range row {
			cost[j] += v
			if cost[j] < best {
				best = cost[j]
				ids[i] = byte(j)
			}
		}
		limit := penalty
		if i < 2000 {
			limit *= 0.77 + 0.07*float64(i)/2000
		}
		bits := switches[i*width:][:width]
		for j, v := range cost {
			v -= best
			if v >= limit {
				v = limit
				bits[j>>3] |= 1 << (j & 7)
			}
			cost[j] = v
		}
	}
	// A capped cost means switching from the cheapest predecessor was
	// preferable to continuing the current model at this position.
	blocks := 1
	id := ids[len(ids)-1]
	for i := len(ids) - 2; i >= 0; i-- {
		if switches[i*width+int(id>>3)]&(1<<(id&7)) != 0 && id != ids[i] {
			id = ids[i]
			blocks++
		}
		ids[i] = id
	}
	return blocks
}
