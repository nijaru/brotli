package encoder

// Copyright 2013 Google Inc. All Rights Reserved.
// Distributed under the MIT license. See LICENSE.

import "github.com/nijaru/brotli/internal/common"

// Each type owns a row of context histograms. Accumulate the next sample
// directly in the spare row: accepting a new type just advances the cursor.
type greedySplit[H any] struct {
	view               histogramOps[H]
	split              *BlockSplit
	rows               []H
	contexts, alphabet int
	step, target, size uint
	threshold          float64
	recent             [2]int
	costs              [2][maxStaticContexts]float64
	extending          bool
}

func newGreedy[H any](view histogramOps[H], split *BlockSplit, storage []H, contexts, alphabet int, step uint, threshold float64) greedySplit[H] {
	InitBlockSplit(split)
	g := greedySplit[H]{view: view, split: split, rows: storage[:0], contexts: contexts, alphabet: alphabet, step: step, target: step, threshold: threshold}
	g.nextRow()
	return g
}

func (g *greedySplit[H]) nextRow() {
	n := len(g.rows)
	if n+g.contexts > cap(g.rows) {
		rows := make([]H, n+g.contexts, min(max(2*n, n+g.contexts), common.MaxNumberOfBlockTypes+g.contexts))
		copy(rows, g.rows)
		g.rows = rows
	} else {
		g.rows = g.rows[:n+g.contexts]
		clear(g.rows[n:])
	}
}

func (g *greedySplit[H]) advance() {
	g.size++
	if g.size == g.target {
		g.commit(false)
	}
}

func (g *greedySplit[H]) finish() []H {
	if g.size != 0 || g.split.Num_blocks == 0 {
		g.commit(true)
	}
	return g.rows[:int(g.split.Num_types)*g.contexts]
}

func (g *greedySplit[H]) commit(final bool) {
	s := g.split
	start := len(g.rows) - g.contexts
	var current [maxStaticContexts]float64
	var merged [2][maxStaticContexts]float64
	var penalty [2]float64
	// With just one type the two recent alternatives are identical.
	choices := min(int(s.Num_types), 2)
	for i := 0; i < g.contexts; i++ {
		bins := g.view(&g.rows[start+i]).bins[:g.alphabet]
		current[i] = common.BitsEntropy(bins)
		for j := 0; j < choices; j++ {
			prior := g.view(&g.rows[g.recent[j]+i])
			merged[j][i] = common.MergedBitsEntropy(bins, prior.bins)
			penalty[j] += merged[j][i] - current[i] - g.costs[j][i]
		}
	}
	fresh := choices == 0 || (start+g.contexts <= common.MaxNumberOfBlockTypes && penalty[0] > g.threshold && (choices == 1 || penalty[1] > g.threshold))
	rollback := !fresh && choices == 2 && penalty[1] < penalty[0]-20
	// The meta-block ends the last block implicitly. Give short final
	// samples the usual minimum length so they can reuse its length code.
	length := uint32(max(g.size, g.step))
	if fresh || rollback {
		g.recent[1], g.recent[0] = g.recent[0], g.recent[1]
		g.costs[1] = g.costs[0]
		if fresh {
			g.recent[0] = start
			g.costs[0] = current
			s.Num_types++
		}
		s.Types = append(s.Types, byte(g.recent[0]/g.contexts))
		s.Lengths = append(s.Lengths, length)
		s.Num_blocks++
		g.extending = false
		g.target = g.step
	} else {
		s.Lengths[s.Num_blocks-1] += length
		if g.extending {
			g.target += g.step
		}
		g.extending = true
	}
	if fresh {
		if !final {
			g.nextRow()
		}
	} else {
		g.costs[0] = merged[0]
		if rollback {
			g.costs[0] = merged[1]
		}
		for i := 0; i < g.contexts; i++ {
			g.view(&g.rows[g.recent[0]+i]).add(g.view(&g.rows[start+i]))
		}
		if !final {
			clear(g.rows[start:])
		}
	}
	g.size = 0
}

// BuildMetaBlockGreedy collects all three symbol streams in one pass.
func BuildMetaBlockGreedy(data []byte, pos, mask uint, prev, prev2 byte, lut common.ContextLUT, contexts uint, mapping []uint32, commands []Command, mb *MetaBlockSplit) {
	lit := newGreedy(literalModel.histogramOps, &mb.Literal_split, mb.Literal_histograms, int(contexts), common.NumLiteralSymbols, 512, 400)
	cmd := newGreedy(commandModel.histogramOps, &mb.Command_split, mb.Command_histograms, 1, common.NumCommandSymbols, 1024, 500)
	dist := newGreedy(distanceModel.histogramOps, &mb.Distance_split, mb.Distance_histograms, 1, 64, 512, 100)
	for i := range commands {
		c := &commands[i]
		common.HistogramAddCommand(&cmd.rows[len(cmd.rows)-1], uint(c.Cmd_prefix_))
		cmd.advance()
		if contexts == 1 {
			// With one context the active row is fixed until the next
			// sample boundary; add literals in whole segments.
			for remaining := c.Insert_len_; remaining != 0; {
				count := min(uint(remaining), lit.target-lit.size)
				row := &lit.rows[len(lit.rows)-1]
				for end := pos + count; pos < end; pos++ {
					common.HistogramAddLiteral(row, uint(data[pos&mask]))
				}
				remaining -= uint32(count)
				lit.size += count
				if lit.size == lit.target {
					lit.commit(false)
				}
			}
		} else {
			for j := c.Insert_len_; j != 0; j-- {
				b := data[pos&mask]
				pos++
				index := len(lit.rows) - lit.contexts + int(mapping[common.GetContext(prev, prev2, lut)])
				common.HistogramAddLiteral(&lit.rows[index], uint(b))
				lit.advance()
				prev2, prev = prev, b
			}
		}
		if n := CommandCopyLen(c); n != 0 {
			pos += uint(n)
			prev2, prev = data[(pos-2)&mask], data[(pos-1)&mask]
			if c.Cmd_prefix_ >= 128 {
				common.HistogramAddDistance(&dist.rows[len(dist.rows)-1], uint(c.Dist_prefix_)&0x3ff)
				dist.advance()
			}
		}
	}
	mb.Literal_histograms = lit.finish()
	mb.Literal_histograms_size = uint(len(mb.Literal_histograms))
	mb.Command_histograms = cmd.finish()
	mb.Command_histograms_size = uint(len(mb.Command_histograms))
	mb.Distance_histograms = dist.finish()
	mb.Distance_histograms_size = uint(len(mb.Distance_histograms))
	if contexts > 1 {
		mapStaticContexts(contexts, mapping, mb)
	}
}
