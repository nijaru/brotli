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
	histogramOps[H]
}

const maxSplitModels = 100

var literalModel = splitModel[byte, common.HistogramLiteral]{
	common.NumLiteralSymbols, 544, maxSplitModels, 70, 28.1,
	common.HistogramAddVectorLiteral,
	func(h *common.HistogramLiteral) histogramView {
		return histogramView{h.Data_[:], &h.Total_count_, &h.Bit_cost_}
	},
}
var commandModel = splitModel[uint16, common.HistogramCommand]{
	common.NumCommandSymbols, 530, 50, 40, 13.5,
	common.HistogramAddVectorCommand,
	func(h *common.HistogramCommand) histogramView {
		return histogramView{h.Data_[:], &h.Total_count_, &h.Bit_cost_}
	},
}
var distanceModel = splitModel[uint16, common.HistogramDistance]{
	common.NumDistanceSymbols, 544, 50, 40, 14.6,
	common.HistogramAddVectorDistance,
	func(h *common.HistogramDistance) histogramView {
		return histogramView{h.Data_[:], &h.Total_count_, &h.Bit_cost_}
	},
}

type splitWorkspace struct {
	literals, ids, previous                    []byte
	codes                                      []uint16
	counts, starts                             []uint32
	costs                                      []float64
	lengths, symbols, sizes, clusters, indices []uint32
	pairs                                      []histogramPair
	literalHist                                []common.HistogramLiteral
	commandHist                                []common.HistogramCommand
	distanceHist                               []common.HistogramDistance
}

// Keep normal blocks warm, but don't let a single large traceback or
// unusually fragmented input determine the pool's steady-state footprint.
func (w *splitWorkspace) trim() {
	if cap(w.starts) > 512<<10 ||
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
		fillSplitModelCosts(costs, counts, totals[:k], k, m.alphabet)
		blocks = findSplitPath(data, ids, k, costs, m.switchCost, scratch(&w.starts, n))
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

// fillSplitModelCosts transposes the model costs so the path search reads
// contiguous rows. Fractions matter here: segment sizes differ, and a floor
// log2 would bias the split toward larger models.
func fillSplitModelCosts(costs []float64, counts []uint32, totals []uint, k, alphabet int) {
	for j := range k {
		base := common.FastLog2(totals[j])
		for symbol, count := range counts[j*alphabet:][:alphabet] {
			costs[symbol*k+j] = base - bitCost(uint(count))
		}
	}
}

func findSplitPath[T byte | uint16](data []T, ids []byte, k int, costs []float64, penalty float64, starts []uint32) int {
	var running [maxSplitModels]float64
	cost := running[:k]
	var start [maxSplitModels]uint32
	// Keep each model's current run start. Only the winning run can be
	// the predecessor of a switch, so traceback needs one index per
	// symbol regardless of the number of models.
	best := 0.0
	for i, symbol := range data {
		row := costs[int(symbol)*k:][:k]
		limit := penalty
		if i <= 2000 {
			limit *= 0.77 + 0.07*float64(i-1)/2000
		}

		next := 1e99
		var winner byte
		for j, v := range row {
			delta := cost[j] - best
			begin := start[j]
			if delta >= limit {
				begin = uint32(i)
			}
			start[j] = begin
			v += min(delta, limit)
			cost[j] = v
			if v < next {
				next, winner = v, byte(j)
			}
		}
		best, ids[i] = next, winner
		starts[i] = start[winner]
	}
	blocks := 0
	for end := len(ids); end > 0; {
		begin := int(starts[end-1])
		id := ids[end-1]
		for j := begin; j < end; j++ {
			ids[j] = id
		}
		blocks++
		end = begin
	}
	return blocks
}
