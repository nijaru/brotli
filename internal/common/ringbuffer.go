package common

/* Copyright 2013 Google Inc. All Rights Reserved.

   Distributed under MIT license.
   See file LICENSE for detail or copy at https://opensource.org/licenses/MIT
*/

type RingBuffer struct {
	Size_       uint32
	Mask_       uint32
	Tail_size_  uint32
	Total_size_ uint32
	Cur_size_   uint32
	Pos_        uint32
	Data_       []byte
	Buffer_     []byte
}

func RingBufferInit(rb *RingBuffer) {
	rb.Pos_ = 0
	rb.Cur_size_ = 0
}

func RingBufferSetup(params *EncoderParams, rb *RingBuffer) {
	window_bits := ComputeRbBits(params)
	tail_bits := params.Lgblock
	rb.Size_ = 1 << uint(window_bits)
	rb.Mask_ = (1 << uint(window_bits)) - 1
	rb.Tail_size_ = 1 << uint(tail_bits)
	rb.Total_size_ = rb.Size_ + rb.Tail_size_
}

// Eight-byte hash loads can start at the final input byte.
const HashLookahead = 7

// RingBufferInitBuffer sizes the backing storage, preserving history only
// when a stream grows from a short first write to a full ring.
func RingBufferInitBuffer(size uint32, rb *RingBuffer) {
	n := 2 + int(size) + HashLookahead
	if cap(rb.Data_) < n {
		data := make([]byte, n)
		if rb.Pos_ != 0 {
			copy(data, rb.Data_)
		}
		rb.Data_ = data
	} else {
		rb.Data_ = rb.Data_[:n]
	}
	rb.Cur_size_ = size
	rb.Buffer_ = rb.Data_[2:]
	clear(rb.Data_[:2])
	clear(rb.Buffer_[size:])
}

// RingBufferWrite appends at most one input block. Keep the logical mask
// stable, but allocate only the prefix reached before the first wrap.
func RingBufferWrite(src []byte, n uint, rb *RingBuffer) {
	pos := rb.Pos_ & rb.Mask_
	end := pos + uint32(n)
	if end > rb.Cur_size_ {
		size := max(end, 2*rb.Cur_size_)
		if size >= rb.Size_ {
			size = rb.Total_size_
		}
		RingBufferInitBuffer(size, rb)
	}
	copy(rb.Buffer_[pos:end], src[:n])
	if rb.Cur_size_ == rb.Total_size_ {
		// The tail mirrors the prefix so match extension can cross a wrap
		// without splitting its hot loop into two comparisons.
		if end > rb.Size_ {
			copy(rb.Buffer_[:end-rb.Size_], src[rb.Size_-pos:n])
		}
		if pos < rb.Tail_size_ {
			copy(rb.Buffer_[rb.Size_+pos:], src[:min(uint32(n), rb.Tail_size_-pos)])
		}
		if end >= rb.Size_-1 {
			copy(rb.Data_[:2], rb.Buffer_[rb.Size_-2:rb.Size_])
		}
	}
	// Preserve the high bit once the position exceeds 2 GiB.
	rb.Pos_ = (rb.Pos_ + uint32(n)) | (rb.Pos_ & (1 << 31))
}
