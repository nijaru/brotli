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

func RingBufferWriteTail(bytes []byte, n uint, rb *RingBuffer) {
	var masked_pos uint = uint(rb.Pos_ & rb.Mask_)
	if uint32(masked_pos) < rb.Tail_size_ {
		/* Just fill the tail buffer with the beginning data. */
		var p uint = uint(rb.Size_ + uint32(masked_pos))
		copy(rb.Buffer_[p:], bytes[:min(n, uint(rb.Tail_size_-uint32(masked_pos)))])
	}
}

/* Push bytes into the ring buffer. */
func RingBufferWrite(bytes []byte, n uint, rb *RingBuffer) {
	if rb.Pos_ == 0 && uint32(n) < rb.Tail_size_ {
		// Defer the full window allocation until a second write arrives.
		RingBufferInitBuffer(uint32(n), rb)
		copy(rb.Buffer_, bytes[:n])
		rb.Pos_ = uint32(n)
		return
	}

	if rb.Cur_size_ < rb.Total_size_ {
		/* Lazily allocate the full buffer. */
		RingBufferInitBuffer(rb.Total_size_, rb)

		/* Initialize the last two bytes to zero, so that we don't have to worry
		   later when we copy the last two bytes to the first two positions. */
		rb.Buffer_[rb.Size_-2] = 0

		rb.Buffer_[rb.Size_-1] = 0
	}
	{
		var masked_pos uint = uint(rb.Pos_ & rb.Mask_)

		/* The length of the writes is limited so that we do not need to worry
		   about a write */
		RingBufferWriteTail(bytes, n, rb)

		if uint32(masked_pos+n) <= rb.Size_ {
			/* A single write fits. */
			copy(rb.Buffer_[masked_pos:], bytes[:n])
		} else {
			/* Split into two writes.
			   Copy into the end of the buffer, including the tail buffer. */
			copy(rb.Buffer_[masked_pos:], bytes[:min(n, uint(rb.Total_size_-uint32(masked_pos)))])

			/* Copy into the beginning of the buffer */
			copy(rb.Buffer_, bytes[rb.Size_-uint32(masked_pos):][:uint32(n)-(rb.Size_-uint32(masked_pos))])
		}
	}
	{
		var not_first_lap bool = rb.Pos_&(1<<31) != 0
		var rb_pos_mask uint32 = (1 << 31) - 1
		rb.Data_[0] = rb.Buffer_[rb.Size_-2]
		rb.Data_[1] = rb.Buffer_[rb.Size_-1]
		rb.Pos_ = (rb.Pos_ & rb_pos_mask) + uint32(uint32(n)&rb_pos_mask)
		if not_first_lap {
			/* Wrap, but preserve not-a-first-lap feature. */
			rb.Pos_ |= 1 << 31
		}
	}
}
