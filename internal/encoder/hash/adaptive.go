package hash

import "math/bits"

const (
	layoutDefault = 0
	layoutFast    = 1
	layoutWide    = 2
)

// chooseIndexLayout samples four 1 KiB chunks spread across the first
// input block. Near-uniform data keeps the default table so a larger key
// space only costs initialization. High-entropy structured data uses a
// wider key space with shorter rows; ordinary text and source keep the
// row depth and spend the extra keys on fewer collisions.
func chooseIndexLayout(data []byte, size uint) uint8 {

	const (
		chunk      = 1024
		chunks     = 4
		minAverage = 6195 // ~6.05 bits/byte
		maxChunk   = 7680 // 7.5 bits/byte
	)
	if size < 1<<16 {
		return layoutDefault
	}
	n := min(size, uint(len(data)))
	if n < chunk*chunks {
		return layoutDefault
	}
	var counts [256]uint16
	total, maxScore := 0, 0
	for i := range chunks {
		start := uint(i) * (n - chunk) / (chunks - 1)
		clear(counts[:])
		for _, b := range data[start : start+chunk] {
			counts[b]++
		}
		// Fixed-point approximation of Shannon entropy: log2(1024) minus
		// the average floor(log2(count)). No floating point is needed.
		sum := 0
		for _, count := range counts {
			if count > 0 {
				sum += int(count) * (bits.Len16(count) - 1)
			}
		}
		score := chunk*10 - sum
		total += score
		if score > maxScore {
			maxScore = score
		}
	}
	if maxScore >= maxChunk {
		return layoutDefault
	}
	if total > chunks*minAverage {
		return layoutFast
	}
	return layoutWide
}
