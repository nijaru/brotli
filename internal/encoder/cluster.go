package encoder

// Copyright 2013 Google Inc. All Rights Reserved.
// Distributed under the MIT license. See LICENSE.

import "github.com/nijaru/brotli/internal/common"

// Keep the three fixed-size alphabets in their native layouts. A view is
// borrowed for one operation, never stored alongside the pooled workspace.
type histogramView struct {
	bins  []uint32
	total *uint
	cost  *float64
}

type histogramOps[H any] func(*H) histogramView

func (h histogramView) price() {
	*h.cost = common.PopulationCost(h.bins, *h.total)
}

func (h histogramView) add(other histogramView) {
	*h.total += *other.total
	for i, n := range other.bins {
		h.bins[i] += n
	}
}

func (h histogramView) combined(other histogramView) float64 {
	if *h.total == 0 {
		return *other.cost
	}
	if *other.total == 0 {
		return *h.cost
	}
	return common.MergedPopulationCost(h.bins, other.bins, *h.total+*other.total)
}

// Prefer the preceding type on ties. This makes repeated context IDs
// cheaper to represent and keeps the result deterministic.
func (view histogramOps[H]) closest(src *H, out []H, active []uint32, best uint32) uint32 {
	h := view(src)
	if *h.total == 0 {
		return best
	}
	distance := func(id uint32) float64 {
		candidate := view(&out[id])
		return common.MergedPopulationCost(h.bins, candidate.bins, *h.total+*candidate.total) - *candidate.cost
	}
	score := distance(best)
	for _, id := range active {
		if id == best {
			continue
		}
		if d := distance(id); d < score {
			score, best = d, id
		}
	}
	return best
}

type histogramPair struct {
	a, b        uint32
	cost, delta float64
}

func (p histogramPair) better(q histogramPair) bool {
	if p.delta != q.delta {
		return p.delta < q.delta
	}
	return p.b-p.a < q.b-q.a
}

// Only the cheapest pair needs to be at the front. Once the buffer fills,
// keep looking for a better first pair without growing it quadratically.
func pushPair(pairs []histogramPair, p histogramPair) []histogramPair {
	if len(pairs) > 0 && p.better(pairs[0]) {
		pairs[0], p = p, pairs[0]
	}
	if len(pairs) < cap(pairs) {
		pairs = append(pairs, p)
	}
	return pairs
}

func (view histogramOps[H]) consider(pairs []histogramPair, out []H, sizes []uint32, a, b uint32) []histogramPair {
	if a == b {
		return pairs
	}
	if b < a {
		a, b = b, a
	}
	x, y := view(&out[a]), view(&out[b])
	// Include the entropy change of the context map in the merge price.
	u, v := uint(sizes[a]), uint(sizes[b])
	change := float64(u)*common.FastLog2(u) + float64(v)*common.FastLog2(v) - float64(u+v)*common.FastLog2(u+v)
	delta := 0.5*change - *x.cost - *y.cost
	cost := x.combined(y)
	if len(pairs) > 0 && *x.total != 0 && *y.total != 0 && cost >= max(0, pairs[0].delta)-delta {
		return pairs
	}
	return pushPair(pairs, histogramPair{a, b, cost, delta + cost})
}

func (view histogramOps[H]) combine(out []H, sizes, symbols, active []uint32, buf []histogramPair, limit int) []uint32 {
	if len(active) < 2 {
		return active
	}
	pairs := buf[:0:len(buf)]
	for i, a := range active {
		for _, b := range active[i+1:] {
			pairs = view.consider(pairs, out, sizes, a, b)
		}
	}
	for len(active) > 1 {
		best := pairs[0]
		if best.delta >= 0 && len(active) <= limit {
			break
		}
		a, b := best.a, best.b
		target := view(&out[a])
		target.add(view(&out[b]))
		*target.cost = best.cost
		sizes[a] += sizes[b]
		for i, id := range symbols {
			if id == b {
				symbols[i] = a
			}
		}
		for i, id := range active {
			if id == b {
				active = append(active[:i], active[i+1:]...)
				break
			}
		}
		// Only pairs touching a merged histogram have stale costs.
		keep := pairs[:0]
		for _, p := range pairs {
			if p.a != a && p.b != a && p.a != b && p.b != b {
				keep = pushPair(keep, p)
			}
		}
		pairs = keep
		for _, id := range active {
			pairs = view.consider(pairs, out, sizes, a, id)
		}
	}
	return active
}

func globalPairs(n int) int { return min(histogramsPerBatch*n, (n/2)*n) }

// clusterContexts merges within batches before the bounded global pass.
// Once assignments are final the aggregate histograms can be discarded:
// rebuild in first-use order directly, without a second reindex buffer.
func (view histogramOps[H]) clusterContexts(w *splitWorkspace, in, out []H, symbols []uint32) uint {
	n := len(in)
	symbols = symbols[:n]
	sizes := scratch(&w.sizes, n)
	active := scratch(&w.clusters, n)[:0]
	copy(out, in)
	for i := range in {
		sizes[i] = 1
		symbols[i] = uint32(i)
		view(&out[i]).price()
	}
	pairs := scratch(&w.pairs, histogramsPerBatch*histogramsPerBatch/2)
	for start := 0; start < n; start += histogramsPerBatch {
		end := min(n, start+histogramsPerBatch)
		offset := len(active)
		for i := start; i < end; i++ {
			active = append(active, uint32(i))
		}
		batch := view.combine(out, sizes, symbols[start:end], active[offset:], pairs, common.MaxNumberOfBlockTypes)
		active = active[:offset+len(batch)]
	}
	pairs = scratch(&w.pairs, globalPairs(len(active)))
	active = view.combine(out, sizes, symbols, active, pairs, common.MaxNumberOfBlockTypes)
	indices := scratch(&w.indices, n)
	clear(indices)
	var count uint32
	best := symbols[0]
	for i := range in {
		best = view.closest(&in[i], out, active, best)
		if indices[best] == 0 {
			count++
			indices[best] = count
		}
		symbols[i] = indices[best] - 1
	}
	clear(out[:count])
	for i, id := range symbols {
		view(&out[id]).add(view(&in[i]))
	}
	return uint(count)
}
