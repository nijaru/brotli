package hash

import "math/bits"

const (
	layoutDefault    = 0
	layoutPhraseFast = 1
)

// preferFastPhrase samples four 1 KiB chunks spread across the first
// input block. Text, source and structured records stay below the
// threshold; machine code and high-entropy payloads benefit from a
// larger key space. Exclude near-uniform data, where a bigger table
// only increases initialization cost.
func preferFastPhrase(data []byte, size uint) bool {
	const (
		chunk      = 1024
		chunks     = 4
		minAverage = 6195 // ~6.05 bits/byte
		maxChunk   = 7680 // 7.5 bits/byte
	)
	if size < 1<<16 {
		return false
	}
	n := min(size, uint(len(data)))
	if n < chunk*chunks {
		return false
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
	return total > chunks*minAverage && maxScore < maxChunk
}
