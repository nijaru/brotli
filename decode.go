package brotli

import "math"

// Decode decompresses all Brotli members in src, reusing dst from index zero.
// It grows dst only when the decoded output exceeds its capacity.
// If dst overlaps src, Decode copies the input before writing to dst.
func Decode(dst, src []byte) ([]byte, error) {
	return decodeWithLimits(dst, src, math.MaxInt, 0)
}

// DecodeLimit decompresses src and returns ErrOutputLimitExceeded if the
// decoded output would exceed limit bytes. A non-negative limit is required.
// The limit applies to decoded length, not slice capacity or total memory use.
func DecodeLimit(dst, src []byte, limit int) ([]byte, error) {
	return decodeWithLimits(dst, src, limit, 0)
}

// DecodeWithLimits decompresses src with both an output limit and a maximum
// window size. maxWindowBits must be between 10 and 30; 30 allows the standard
// and RFC 9841 large windows. A stream requesting a larger window fails with
// ErrWindowBitsLimitExceeded before the decoder allocates its ring buffer.
func DecodeWithLimits(dst, src []byte, outputLimit, maxWindowBits int) ([]byte, error) {
	if err := validateMaxWindowBits(maxWindowBits); err != nil {
		return nil, err
	}
	return decodeWithLimits(dst, src, outputLimit, maxWindowBits)
}

func decodeWithLimits(dst, src []byte, outputLimit, maxWindowBits int) ([]byte, error) {
	if outputLimit < 0 {
		return nil, ErrInvalidOutputLimit
	}

	r := GetReaderBytes(src)
	defer PutReader(r)
	r.dec.SetMaxWindowBits(maxWindowBits)
	return r.dec.DecodeBlock(dst, outputLimit)
}
