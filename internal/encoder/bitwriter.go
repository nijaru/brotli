package encoder

import "encoding/binary"

/* Copyright 2010 Google Inc. All Rights Reserved.

   Distributed under MIT license.
   See file LICENSE for detail or copy at https://opensource.org/licenses/MIT
*/

/*
WriteBits writes bits into bytes in increasing addresses, and within
a byte least-significant-bit first. Can write up to 56 bits in one go.
*/
func WriteBits(n_bits uint, bits uint64, pos *uint, array []byte) {
	p := array[*pos>>3:]
	v := uint64(p[0])
	v |= bits << (*pos & 7)
	binary.LittleEndian.PutUint64(p, v)
	*pos += n_bits
}

// writeCodeExtra emits a Huffman code and its extra bits in one store.
// The code is at most 15 bits and the combined width must not exceed 56.
func writeCodeExtra(depth byte, code uint16, n uint, extra uint64, pos *uint, dst []byte) {
	WriteBits(uint(depth)+n, uint64(code)|extra<<(depth&15), pos, dst)
}

func WriteSingleBit(bit bool, pos *uint, array []byte) {
	if bit {
		WriteBits(1, 1, pos, array)
	} else {
		WriteBits(1, 0, pos, array)
	}
}

func WriteBitsPrepareStorage(pos uint, array []byte) {
	array[pos>>3] = 0
}
