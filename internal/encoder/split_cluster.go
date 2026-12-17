package encoder

// Copyright 2013 Google Inc. All Rights Reserved.
// Distributed under the MIT license. See LICENSE.

import "github.com/nijaru/brotli/internal/common"

func clusterSplit[T byte | uint16, H any](w *splitWorkspace, data []T, ids []byte, blocks int, out *BlockSplit, m splitModel[T, H], storage *[]H) {
	lengths := scratch(&w.lengths, blocks)
	symbols := scratch(&w.symbols, blocks)
	start, b := 0, 0
	for i, id := range ids {
		if i+1 == len(ids) || ids[i+1] != id {
			lengths[b] = uint32(i + 1 - start)
			start = i + 1
			b++
		}
	}
	// Merge small batches first to bound the global pair search. Reserve
	// the front of the histogram workspace for the next incoming batch.
	batchSize := min(blocks, histogramsPerBatch)
	estimate := min(blocks, clustersPerBatch*((blocks+histogramsPerBatch-1)/histogramsPerBatch))
	buf := scratch(storage, batchSize+estimate)[:batchSize]
	sizes := scratch(&w.sizes, blocks)
	const batchPairs = histogramsPerBatch * histogramsPerBatch / 2
	pairs := scratch(&w.pairs, batchPairs+1)
	var weights, local, active, remap [histogramsPerBatch]uint32
	pos := 0
	for first := 0; first < blocks; first += histogramsPerBatch {
		n := min(blocks-first, histogramsPerBatch)
		batch := buf[:n]
		clear(batch)
		for i := range batch {
			length := int(lengths[first+i])
			m.add(&batch[i], data[pos:pos+length], uint(length))
			pos += length
			m.price(&batch[i])
			weights[i] = 1
			local[i] = uint32(i)
			active[i] = uint32(i)
		}
		count := m.combine(batch, weights[:], local[:], active[:], pairs, uint(n), uint(n), histogramsPerBatch, batchPairs)
		for _, index := range active[:count] {
			id := len(buf) - batchSize
			remap[index] = uint32(id)
			sizes[id] = weights[index]
			buf = append(buf, batch[index])
		}
		for i, id := range local[:n] {
			symbols[first+i] = remap[id]
		}
	}
	*storage = buf
	all := buf[batchSize:]
	k := len(all)
	clusters := scratch(&w.clusters, k)
	for i := range clusters {
		clusters[i] = uint32(i)
	}
	maxPairs := min(64*k, (k/2)*k)
	pairs = scratch(&w.pairs, maxPairs+1)
	final := m.combine(all, sizes, symbols, clusters, pairs, uint(k), uint(blocks), common.MaxNumberOfBlockTypes, uint(maxPairs))
	// Prefer the preceding type on ties, then number types by first use.
	indices := scratch(&w.indices, k)
	clear(indices)
	pos = 0
	best := symbols[0]
	h := &buf[0]
	for i, length := range lengths {
		clear(buf[:1])
		m.add(h, data[pos:pos+int(length)], uint(length))
		pos += int(length)
		score := m.distance(h, &all[best])
		for _, candidate := range clusters[:final] {
			if candidate == best {
				continue
			}
			if d := m.distance(h, &all[candidate]); d < score {
				best, score = candidate, d
			}
		}
		if indices[best] == 0 {
			out.Num_types++
			indices[best] = uint32(out.Num_types)
		}
		id := byte(indices[best] - 1)
		if i > 0 && id == out.Types[len(out.Types)-1] {
			out.Lengths[len(out.Lengths)-1] += length
		} else {
			out.Types = append(out.Types, id)
			out.Lengths = append(out.Lengths, length)
		}
	}
	out.Num_blocks = uint(len(out.Types))
}
