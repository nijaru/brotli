package brotli

import (
	"github.com/nijaru/brotli/internal/common"
	"github.com/nijaru/brotli/internal/encoder"
)

// Encode compresses src, reusing dst from index zero. If the compressed
// output exceeds cap(dst), Encode grows the destination. Overlap is allowed.
func Encode(dst, src []byte, quality int) []byte {
	pool := getWriterPool(quality)
	w := pool.Get(nil)
	defer pool.Put(w)
	if w.plan.Tier == encoder.TierQ0 {
		// The encoder owns its scratch; return only caller-owned bytes.
		return append(dst[:0], w.q0State.Encode(nil, src, true)...)
	}
	return w.genericState.EncodeBlock(dst[:0], common.PreserveInput(dst[:cap(dst)], src))
}
