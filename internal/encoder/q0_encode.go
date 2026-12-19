package encoder

import (
	"encoding/binary"
	"sync"

	"github.com/nijaru/brotli/internal/common"
)

/* Copyright 2015 Google Inc. All Rights Reserved.

   Distributed under MIT license.
   See file LICENSE for detail or copy at https://opensource.org/licenses/MIT
*/

func assert(b bool) {
	if !b {
		panic("assertion failed")
	}
}

const (
	maxDistance    = 262128
	firstBlockSize = 3 << 15
	mergeBlockSize = 1 << 16
)

var kCmdHistoSeed = [128]uint32{
	0, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1,
	0, 0, 0, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1,
	1, 1, 1, 1, 1, 1, 1, 1, 0, 1, 1, 1, 1, 1, 1, 1,
	1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1,
	1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1,
	1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1,
	1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 0, 0, 0, 0,
}

var kCmdCodeDefault = [57]byte{
	0xff, 0x77, 0xd5, 0xbf, 0xe7, 0xde, 0xea, 0x9e, 0x51, 0x5d, 0xde, 0xc6,
	0x70, 0x57, 0xbc, 0x58, 0x58, 0x58, 0xd8, 0xd8, 0x58, 0xd5, 0xcb, 0x8c,
	0xea, 0xe0, 0xc3, 0x87, 0x1f, 0x83, 0xc1, 0x60, 0x1c, 0x67, 0xb2, 0xaa,
	0x06, 0x83, 0xc1, 0x60, 0x30, 0x18, 0xcc, 0xa1, 0xce, 0x88, 0x54, 0x94,
	0x46, 0xe1, 0xb0, 0xd0, 0x4e, 0xb2, 0xf7, 0x04, 0x00,
}

type Encoder struct {
	Lgwin          uint
	CmdDepths      [128]byte
	CmdBits        [128]uint16
	CmdCode        [512]byte
	CmdCodeNumbits uint
	table          []uint32
	storage        []byte

	lastBytes     uint16
	lastBytesBits byte
	wroteHeader   bool
}

var q0Pool sync.Pool

// AcquireQ0 returns an exclusively owned encoder. Call Reset before use.
func AcquireQ0() *Encoder {
	if e, ok := q0Pool.Get().(*Encoder); ok {
		return e
	}
	return new(Encoder)
}

// Release returns the encoder and its scratch after output has been consumed.
func (e *Encoder) Release() {
	trimRetainedSlice(&e.storage, maxPooledEncoderStorage)
	q0Pool.Put(e)
}

func (e *Encoder) Reset(lgwin uint) {
	e.Lgwin = lgwin
	e.CmdDepths = [128]byte{
		0, 4, 4, 5, 6, 6, 7, 7, 7, 7, 7, 8, 8, 8, 8, 8, 0, 0, 0, 4, 4, 4, 4, 4, 5, 5, 6, 6, 6, 6, 7, 7, 7, 7, 10, 10, 10, 10, 10, 10, 0, 4, 4, 5, 5, 5, 6, 6, 7, 8, 8, 9, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 5, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 6, 6, 6, 6, 6, 6, 5, 5, 5, 5, 5, 5, 4, 4, 4, 4, 4, 4, 4, 5, 5, 5, 5, 5, 5, 6, 6, 7, 7, 7, 8, 10, 12, 12, 12, 12, 12, 12, 12, 12, 12, 12, 12, 12,
	}
	e.CmdBits = [128]uint16{
		0, 0, 8, 9, 3, 35, 7, 71, 39, 103, 23, 47, 175, 111, 239, 31, 0, 0, 0, 4, 12, 2, 10, 6, 13, 29, 11, 43, 27, 59, 87, 55, 15, 79, 319, 831, 191, 703, 447, 959, 0, 14, 1, 25, 5, 21, 19, 51, 119, 159, 95, 223, 479, 991, 63, 575, 127, 639, 383, 895, 255, 767, 511, 1023, 14, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 27, 59, 7, 39, 23, 55, 30, 1, 17, 9, 25, 5, 0, 8, 4, 12, 2, 10, 6, 21, 13, 29, 3, 19, 11, 15, 47, 31, 95, 63, 127, 255, 767, 2815, 1791, 3839, 511, 2559, 1535, 3583, 1023, 3071, 2047, 4095,
	}
	copy(e.CmdCode[:], kCmdCodeDefault[:])
	e.CmdCodeNumbits = 448
	e.lastBytes = 0
	e.lastBytesBits = 0
	e.wroteHeader = false
}

func (e *Encoder) getStorage(size uint) []byte {
	if uint(len(e.storage)) < size {
		e.storage = make([]byte, size)
	}
	return e.storage[:size]
}

func (e *Encoder) Encode(dst []byte, src []byte, lastBlock bool) []byte {
	inputSize := uint(len(src))
	if !e.wroteHeader && e.CmdCodeNumbits == 0 {
		e.Reset(22)
	}

	maxOutSize := uint(len(dst)) + 2*inputSize + 1024
	storage := e.getStorage(maxOutSize)
	if len(dst) > 0 {
		copy(storage, dst)
	}
	// Only the partial byte survives between fragments. WriteBits
	// overwrites a full word, so the rest of the scratch need not be zero.
	storageIx := uint(len(dst))*8 + uint(e.lastBytesBits)
	storage[len(dst)] = byte(e.lastBytes) & ((1 << e.lastBytesBits) - 1)

	if !e.wroteHeader {
		var header uint16
		var width byte
		encodeWindowBits(int(e.Lgwin), false, &header, &width)
		WriteBits(uint(width), uint64(header), &storageIx, storage)
		e.wroteHeader = true
	}

	if inputSize > 0 {
		// The uncompressed fallback represents a fragment with one
		// metablock, so it must fit the 24-bit length field.
		for len(src) > 0 {
			n := min(len(src), 1<<24)
			table := fragmentTable(&e.table, 1<<15, uint(n))
			e.compressFragmentFast(
				src[:n],
				uint(n),
				lastBlock && n == len(src),
				table,
				e.CmdDepths[:],
				e.CmdBits[:],
				&e.CmdCodeNumbits,
				e.CmdCode[:],
				&storageIx,
				storage,
			)
			src = src[n:]
		}
	} else if lastBlock {
		WriteBits(1, 1, &storageIx, storage) // islast
		WriteBits(1, 1, &storageIx, storage) // isempty
		storageIx = (storageIx + 7) &^ 7
	}

	if lastBlock {
		e.lastBytes = 0
		e.lastBytesBits = 0
		return storage[:(storageIx+7)>>3]
	} else {
		e.lastBytesBits = byte(storageIx & 7)
		if e.lastBytesBits > 0 {
			e.lastBytes = uint16(storage[storageIx>>3])
			e.lastBytes &= (1 << e.lastBytesBits) - 1
		}
		return storage[:storageIx>>3]
	}
}

func hash5(p []byte, shift uint) uint32 {
	var h uint64 = (binary.LittleEndian.Uint64(p) << 24) * uint64(KHashMul32)
	return uint32(h >> shift)
}

func hashAtOffset(v uint64, offset int, shift uint) uint32 {
	assert(offset >= 0)
	assert(offset <= 3)
	{
		var h uint64 = ((v >> uint(offset<<3)) << 24) * uint64(KHashMul32)
		return uint32(h >> shift)
	}
}

func isMatch5(p1 []byte, p2 []byte) bool {
	return ((binary.LittleEndian.Uint64(p1) ^ binary.LittleEndian.Uint64(p2)) & 0xFFFFFFFFFF) == 0
}

func q0BuildAndStoreHuffmanTreeFast(
	histogram []uint32,
	histogram_total uint,
	max_bits uint,
	depths []byte,
	bits []uint16,
	storage_ix *uint,
	storage []byte,
) uint {
	var i uint
	if histogram_total == 0 {
		WriteBits(1, 0, storage_ix, storage) /* ISLAST */
		WriteBits(1, 1, storage_ix, storage) /* ISEMPTY */
		*storage_ix = (*storage_ix + 7) &^ 7
		return 0
	}
	for i = 0; i < 256; i++ {
		if histogram[i] != 0 {
			var adjust uint32 = 1 + 2*min(histogram[i], 11)
			histogram[i] += adjust
			histogram_total += uint(adjust)
		}
	}

	BuildAndStoreHuffmanTreeFast(
		histogram,
		histogram_total,
		max_bits,
		depths,
		bits,
		storage_ix,
		storage,
	)
	{
		var literal_ratio uint = 0
		for i = 0; i < 256; i++ {
			if histogram[i] != 0 {
				literal_ratio += uint(histogram[i] * uint32(depths[i]))
			}
		}

		/* Estimated encoding ratio, millibytes per symbol. */
		return (literal_ratio * 125) / histogram_total
	}
}

func (e *Encoder) buildAndStoreLiteralPrefixCode(
	input []byte,
	input_size uint,
	depths []byte,
	bits []uint16,
	storage_ix *uint,
	storage []byte,
) uint {
	histogram := [256]uint32{0}
	var histogram_total uint
	var i uint
	if input_size < 1<<15 {
		for i = 0; i < input_size; i++ {
			histogram[input[i]]++
		}

		histogram_total = input_size
		for i = 0; i < 256; i++ {
			var adjust uint32 = 2 * min(histogram[i], 11)
			histogram[i] += adjust
			histogram_total += uint(adjust)
		}
	} else {
		const kSampleRate uint = 29
		for i = 0; i < input_size; i += kSampleRate {
			histogram[input[i]]++
		}

		histogram_total = (input_size + kSampleRate - 1) / kSampleRate
		for i = 0; i < 256; i++ {
			var adjust uint32 = 1 + 2*min(histogram[i], 11)
			histogram[i] += adjust
			histogram_total += uint(adjust)
		}
	}

	q0BuildAndStoreHuffmanTreeFast(
		histogram[:],
		histogram_total,
		8,
		depths,
		bits,
		storage_ix,
		storage,
	)
	{
		var literal_ratio uint = 0
		for i = 0; i < 256; i++ {
			if histogram[i] != 0 {
				literal_ratio += uint(histogram[i] * uint32(depths[i]))
			}
		}

		return (literal_ratio * 125) / histogram_total
	}
}

func (e *Encoder) buildAndStoreCommandPrefixCode(
	histogram []uint32,
	depth []byte,
	bits []uint16,
	storage_ix *uint,
	storage []byte,
) {
	var tree [129]HuffmanTree
	var cmd_depth [common.NumCommandSymbols]byte
	var i int

	CreateHuffmanTree(histogram, 64, 15, tree[:], depth)
	CreateHuffmanTree(histogram[64:], 64, 14, tree[:], depth[64:])

	copy(cmd_depth[:], depth[:24])
	copy(cmd_depth[24:], depth[40:48])
	copy(cmd_depth[32:], depth[24:32])
	copy(cmd_depth[40:], depth[48:56])
	copy(cmd_depth[48:], depth[32:40])
	copy(cmd_depth[56:], depth[56:64])

	var cmd_bits [64]uint16
	ConvertBitDepthsToSymbols(cmd_depth[:], 64, cmd_bits[:])
	copy(bits, cmd_bits[:24])
	copy(bits[24:], cmd_bits[32:40])
	copy(bits[32:], cmd_bits[48:56])
	copy(bits[40:], cmd_bits[24:32])
	copy(bits[48:], cmd_bits[40:48])
	copy(bits[56:], cmd_bits[56:64])
	ConvertBitDepthsToSymbols(depth[64:], 64, bits[64:])

	clear(cmd_depth[:64])
	copy(cmd_depth[:], depth[:8])
	copy(cmd_depth[64:], depth[8:16])
	copy(cmd_depth[128:], depth[16:24])
	copy(cmd_depth[192:], depth[24:32])
	copy(cmd_depth[384:], depth[32:40])
	for i = 0; i < 8; i++ {
		cmd_depth[128+8*i] = depth[40+i]
		cmd_depth[256+8*i] = depth[48+i]
		cmd_depth[448+8*i] = depth[56+i]
	}

	StoreHuffmanTree(cmd_depth[:], common.NumCommandSymbols, tree[:], storage_ix, storage)
	StoreHuffmanTree(depth[64:], 64, tree[:], storage_ix, storage)
}

func (e *Encoder) buildAndStoreCommandPrefixCodeToBuffer(
	histogram []uint32,
	depth []byte,
	bits []uint16,
	storage_ix *uint,
	storage []byte,
) {
	var tree [129]HuffmanTree
	var cmd_depth [common.NumCommandSymbols]byte
	var i int

	CreateHuffmanTree(histogram, 64, 15, tree[:], depth)
	CreateHuffmanTree(histogram[64:], 64, 14, tree[:], depth[64:])

	copy(cmd_depth[:], depth[:24])
	copy(cmd_depth[24:], depth[40:48])
	copy(cmd_depth[32:], depth[24:32])
	copy(cmd_depth[40:], depth[48:56])
	copy(cmd_depth[48:], depth[32:40])
	copy(cmd_depth[56:], depth[56:64])

	var cmd_bits [64]uint16
	ConvertBitDepthsToSymbols(cmd_depth[:], 64, cmd_bits[:])
	copy(bits, cmd_bits[:24])
	copy(bits[24:], cmd_bits[32:40])
	copy(bits[32:], cmd_bits[48:56])
	copy(bits[40:], cmd_bits[24:32])
	copy(bits[48:], cmd_bits[40:48])
	copy(bits[56:], cmd_bits[56:64])
	ConvertBitDepthsToSymbols(depth[64:], 64, bits[64:])

	clear(cmd_depth[:64])
	copy(cmd_depth[:], depth[:8])
	copy(cmd_depth[64:], depth[8:16])
	copy(cmd_depth[128:], depth[16:24])
	copy(cmd_depth[192:], depth[24:32])
	copy(cmd_depth[384:], depth[32:40])
	for i = 0; i < 8; i++ {
		cmd_depth[128+8*i] = depth[40+i]
		cmd_depth[256+8*i] = depth[48+i]
		cmd_depth[448+8*i] = depth[56+i]
	}

	StoreHuffmanTree(cmd_depth[:], common.NumCommandSymbols, tree[:], storage_ix, storage)
	StoreHuffmanTree(depth[64:], 64, tree[:], storage_ix, storage)
}

func q0EmitInsertLen(
	insertlen uint,
	depth []byte,
	bits []uint16,
	histo []uint32,
	storage_ix *uint,
	storage []byte,
) {
	if insertlen < 6 {
		var code uint = insertlen + 40
		WriteBits(uint(depth[code]), uint64(bits[code]), storage_ix, storage)
		histo[code]++
	} else if insertlen < 130 {
		var tail uint = insertlen - 2
		var nbits uint32 = common.Log2FloorNonZero(tail) - 1
		var prefix uint = tail >> nbits
		var inscode uint = uint(nbits<<1) + prefix + 42
		writeCodeExtra(depth[inscode], bits[inscode], uint(nbits), uint64(tail)-(uint64(prefix)<<nbits), storage_ix, storage)
		histo[inscode]++
	} else if insertlen < 2114 {
		var tail uint = insertlen - 66
		var nbits uint32 = common.Log2FloorNonZero(tail)
		var code uint = uint(nbits + 50)
		writeCodeExtra(depth[code], bits[code], uint(nbits), uint64(tail)-(1<<nbits), storage_ix, storage)
		histo[code]++
	} else {
		writeCodeExtra(depth[61], bits[61], 12, uint64(insertlen)-2114, storage_ix, storage)
		histo[61]++
	}
}

func emitLongInsertLen(
	insertlen uint,
	depth []byte,
	bits []uint16,
	histo []uint32,
	storage_ix *uint,
	storage []byte,
) {
	if insertlen < 22594 {
		writeCodeExtra(depth[62], bits[62], 14, uint64(insertlen)-6210, storage_ix, storage)
		histo[62]++
	} else {
		writeCodeExtra(depth[63], bits[63], 24, uint64(insertlen)-22594, storage_ix, storage)
		histo[63]++
	}
}

func q0EmitCopyLen(
	copylen uint,
	depth []byte,
	bits []uint16,
	histo []uint32,
	storage_ix *uint,
	storage []byte,
) {
	if copylen < 10 {
		var code uint = copylen + 14
		WriteBits(uint(depth[code]), uint64(bits[code]), storage_ix, storage)
		histo[code]++
	} else if copylen < 134 {
		var tail uint = copylen - 6
		var nbits uint32 = common.Log2FloorNonZero(tail) - 1
		var prefix uint = tail >> nbits
		var code uint = uint(nbits<<1) + prefix + 20
		writeCodeExtra(depth[code], bits[code], uint(nbits), uint64(tail)-(uint64(prefix)<<nbits), storage_ix, storage)
		histo[code]++
	} else if copylen < 2118 {
		var tail uint = copylen - 70
		var nbits uint32 = common.Log2FloorNonZero(tail)
		var code uint = uint(nbits + 28)
		writeCodeExtra(depth[code], bits[code], uint(nbits), uint64(tail)-(1<<nbits), storage_ix, storage)
		histo[code]++
	} else {
		writeCodeExtra(depth[39], bits[39], 24, uint64(copylen)-2118, storage_ix, storage)
		histo[39]++
	}
}

func q0EmitCopyLenLastDistance(
	copylen uint,
	depth []byte,
	bits []uint16,
	histo []uint32,
	storage_ix *uint,
	storage []byte,
) {
	if copylen < 12 {
		var code uint = copylen - 4
		WriteBits(uint(depth[code]), uint64(bits[code]), storage_ix, storage)
		histo[code]++
	} else if copylen < 72 {
		var tail uint = copylen - 8
		var nbits uint32 = common.Log2FloorNonZero(tail) - 1
		var prefix uint = tail >> nbits
		var code uint = uint(nbits<<1) + prefix + 4
		writeCodeExtra(depth[code], bits[code], uint(nbits), uint64(tail)-(uint64(prefix)<<nbits), storage_ix, storage)
		histo[code]++
	} else if copylen < 136 {
		var tail uint = copylen - 8
		var code uint = uint((tail >> 5) + 30)
		writeCodeExtra(depth[code], bits[code], 5, uint64(tail)&31, storage_ix, storage)
		WriteBits(uint(depth[64]), uint64(bits[64]), storage_ix, storage)
		histo[code]++
		histo[64]++
	} else if copylen < 2120 {
		var tail uint = copylen - 72
		var nbits uint32 = common.Log2FloorNonZero(tail)
		var code uint = uint(nbits + 28)
		writeCodeExtra(depth[code], bits[code], uint(nbits), uint64(tail)-(1<<nbits), storage_ix, storage)
		WriteBits(uint(depth[64]), uint64(bits[64]), storage_ix, storage)
		histo[code]++
		histo[64]++
	} else {
		writeCodeExtra(depth[39], bits[39], 24, uint64(copylen)-2120, storage_ix, storage)
		WriteBits(uint(depth[64]), uint64(bits[64]), storage_ix, storage)
		histo[39]++
		histo[64]++
	}
}

func q0EmitDistance(
	distance uint,
	depth []byte,
	bits []uint16,
	histo []uint32,
	storage_ix *uint,
	storage []byte,
) {
	var d uint = distance + 3
	var nbits uint32 = common.Log2FloorNonZero(d) - 1
	var prefix uint = (d >> nbits) & 1
	var offset uint = (2 + prefix) << nbits
	var distcode uint = uint(2*(nbits-1) + uint32(prefix) + 80)
	writeCodeExtra(depth[distcode], bits[distcode], uint(nbits), uint64(d-offset), storage_ix, storage)
	histo[distcode]++
}

func emitLiterals(
	input []byte,
	count uint,
	depth []byte,
	bits []uint16,
	storage_ix *uint,
	storage []byte,
) {
	for count >= 2 {
		a, b := input[0], input[1]
		writeCodeExtra(depth[a], bits[a], uint(depth[b]), uint64(bits[b]), storage_ix, storage)
		input = input[2:]
		count -= 2
	}
	if count != 0 {
		lit := input[0]
		WriteBits(uint(depth[lit]), uint64(bits[lit]), storage_ix, storage)
	}
}

func storeMetaBlockHeader1(len uint, is_uncompressed bool, storage_ix *uint, storage []byte) {
	WriteBits(1, 0, storage_ix, storage) /* ISLAST */
	var lenbits uint64
	var nlenbits uint
	var nibblesbits uint64
	encodeMlen1(len, &lenbits, &nlenbits, &nibblesbits)
	WriteBits(2, nibblesbits, storage_ix, storage)
	WriteBits(nlenbits, lenbits, storage_ix, storage)
	if is_uncompressed {
		WriteBits(1, 1, storage_ix, storage) /* ISUNCOMPRESSED */
	} else {
		WriteBits(1, 0, storage_ix, storage) /* ISUNCOMPRESSED */
	}
}

func encodeMlen1(length uint, bits *uint64, nbits *uint, nibblesbits *uint64) {
	assert(length > 0)
	assert(length <= 1<<24)
	length--
	if length < 1<<16 {
		*nibblesbits = 0
		*nbits = 16
	} else if length < 1<<20 {
		*nibblesbits = 1
		*nbits = 20
	} else {
		*nibblesbits = 2
		*nbits = 24
	}
	*bits = uint64(length)
}

func updateBits(n_bits uint, bits uint32, pos uint, array []byte) {
	for n_bits > 0 {
		var byte_pos uint = pos >> 3
		var n_unchanged_bits uint = pos & 7
		var n_changed_bits uint = min(n_bits, 8-n_unchanged_bits)
		var total_bits uint = n_unchanged_bits + n_changed_bits
		var mask uint32 = (^((1 << total_bits) - 1)) | ((1 << n_unchanged_bits) - 1)
		var unchanged_bits uint32 = uint32(array[byte_pos]) & mask
		var changed_bits uint32 = bits & ((1 << n_changed_bits) - 1)
		array[byte_pos] = byte(changed_bits<<n_unchanged_bits | unchanged_bits)
		n_bits -= n_changed_bits
		bits >>= n_changed_bits
		pos += n_changed_bits
	}
}

func (e *Encoder) shouldMergeBlock(data []byte, len uint, depths []byte) bool {
	histo := [256]uint{0}
	const kSampleRate uint = 43
	var i uint
	for i = 0; i < len; i += kSampleRate {
		histo[data[i]]++
	}
	{
		var total uint = (len + kSampleRate - 1) / kSampleRate
		var r float64 = (common.FastLog2(total)+0.5)*float64(total) + 200
		for i = 0; i < 256; i++ {
			r -= float64(histo[i]) * (float64(depths[i]) + common.FastLog2(histo[i]))
		}

		return r >= 0.0
	}
}

func rewindBitPosition1(new_storage_ix uint, storage_ix *uint, storage []byte) {
	var bitpos uint = new_storage_ix & 7
	var mask uint = (1 << bitpos) - 1
	storage[new_storage_ix>>3] &= byte(mask)

	startByte := (new_storage_ix + 7) >> 3
	endByte := (*storage_ix + 7) >> 3
	if endByte > uint(len(storage)) {
		endByte = uint(len(storage))
	}
	if endByte > startByte {
		clear(storage[startByte:endByte])
	}

	*storage_ix = new_storage_ix
}

func shouldUseUncompressedMode(compressed uint, insertlen uint, literal_ratio uint) bool {
	if compressed*50 > insertlen {
		return false
	} else {
		return literal_ratio > 980
	}
}

func emitUncompressedMetaBlock1(
	begin []byte,
	end []byte,
	storage_ix_start uint,
	storage_ix *uint,
	storage []byte,
) {
	var length uint = uint(len(begin) - len(end))
	rewindBitPosition1(storage_ix_start, storage_ix, storage)
	storeMetaBlockHeader1(length, true, storage_ix, storage)
	*storage_ix = (*storage_ix + 7) &^ 7
	copy(storage[*storage_ix>>3:], begin[:length])
	*storage_ix += length << 3
	storage[*storage_ix>>3] = 0
}

func (e *Encoder) compressFragmentFastImpl(
	in []byte,
	input_size uint,
	is_last bool,
	table []uint32,
	table_bits uint,
	cmd_depth []byte,
	cmd_bits []uint16,
	cmd_code_numbits *uint,
	cmd_code []byte,
	storage_ix *uint,
	storage []byte,
) {
	var shift uint = 64 - table_bits
	var cmd_histo [128]uint32
	var ip_end int
	var next_emit int = 0

	var input int = 0
	var lit_depth [256]byte
	var lit_bits [256]uint16
	var literal_ratio uint
	var ip int
	var last_distance int

	maxBack := min(maxDistance, 1<<e.Lgwin-common.WindowGap)

	var metablockStart int = input
	var block_size uint = min(input_size, firstBlockSize)
	var total_block_size uint = block_size
	var mlen_storage_ix uint = *storage_ix + 3

	storeMetaBlockHeader1(block_size, false, storage_ix, storage)

	/* No block splits, no contexts. */
	WriteBits(13, 0, storage_ix, storage)

	literal_ratio = e.buildAndStoreLiteralPrefixCode(
		in[input:],
		block_size,
		lit_depth[:],
		lit_bits[:],
		storage_ix,
		storage,
	)
	{
		var i uint
		for i = 0; i+7 < *cmd_code_numbits; i += 8 {
			WriteBits(8, uint64(cmd_code[i>>3]), storage_ix, storage)
		}
		WriteBits(
			*cmd_code_numbits&7,
			uint64(cmd_code[*cmd_code_numbits>>3]),
			storage_ix,
			storage,
		)
	}

emit_commands:
	copy(cmd_histo[:], kCmdHistoSeed[:])
	ip = input
	last_distance = -1
	ip_end = int(uint(input) + block_size)

	if block_size >= 16 {
		var ip_limit int = input + int(min(block_size-5, input_size-16))
		var next_hash uint32
		ip++
		for next_hash = hash5(in[ip:], shift); ; {
			var skip uint32 = 32
			var next_ip int = ip
			var candidate int

		trawl:
			for {
				var hash_val uint32 = next_hash
				var bytes_between uint32 = skip >> 5
				skip++
				ip = next_ip
				next_ip = ip + int(bytes_between)
				if next_ip > ip_limit {
					goto emit_remainder
				}
				next_hash = hash5(in[next_ip:], shift)
				slot := table[hash_val]
				table[hash_val] = uint32(ip)
				candidate = ip - last_distance
				if candidate < ip && isMatch5(in[ip:], in[candidate:]) {
					break
				}
				candidate = int(slot)
				if isMatch5(in[ip:], in[candidate:]) {
					break
				}
			}

			if ip-candidate > maxBack {
				goto trawl
			}

			{
				distance := ip - candidate
				matched := 5 + common.FindMatchLengthWithLimit(in[candidate+5:], in[ip+5:], uint(ip_end-ip)-5)
				insertlen := uint(ip - next_emit)
				if insertlen < 6210 {
					q0EmitInsertLen(
						insertlen,
						cmd_depth,
						cmd_bits,
						cmd_histo[:],
						storage_ix,
						storage,
					)
				} else if shouldUseUncompressedMode(uint(next_emit-metablockStart), insertlen, literal_ratio) {
					emitUncompressedMetaBlock1(in[metablockStart:], in[ip:], mlen_storage_ix-3, storage_ix, storage)
					input_size -= uint(ip - input)
					input = ip
					next_emit = input
					goto next_block
				} else {
					emitLongInsertLen(insertlen, cmd_depth, cmd_bits, cmd_histo[:], storage_ix, storage)
				}
				emitLiterals(
					in[next_emit:],
					insertlen,
					lit_depth[:],
					lit_bits[:],
					storage_ix,
					storage,
				)

				if distance == last_distance {
					WriteBits(
						uint(cmd_depth[64]),
						uint64(cmd_bits[64]),
						storage_ix,
						storage,
					)
					cmd_histo[64]++
				} else {
					q0EmitDistance(uint(distance), cmd_depth, cmd_bits, cmd_histo[:], storage_ix, storage)
					last_distance = distance
				}
				q0EmitCopyLenLastDistance(
					matched,
					cmd_depth,
					cmd_bits,
					cmd_histo[:],
					storage_ix,
					storage,
				)
				ip += int(matched)
			}
			for {
				next_emit = ip
				if ip >= ip_limit {
					goto emit_remainder
				}
				word := binary.LittleEndian.Uint64(in[ip-3:])
				table[hashAtOffset(word, 0, shift)] = uint32(ip - 3)
				table[hashAtOffset(word, 1, shift)] = uint32(ip - 2)
				table[hashAtOffset(word, 2, shift)] = uint32(ip - 1)
				key := hashAtOffset(word, 3, shift)
				candidate = int(table[key])
				table[key] = uint32(ip)
				if ip-candidate > maxBack || !isMatch5(in[ip:], in[candidate:]) {
					break
				}
				last_distance = ip - candidate
				matched := 5 + common.FindMatchLengthWithLimit(in[candidate+5:], in[ip+5:], uint(ip_end-ip)-5)
				q0EmitCopyLen(matched, cmd_depth, cmd_bits, cmd_histo[:], storage_ix, storage)
				q0EmitDistance(uint(last_distance), cmd_depth, cmd_bits, cmd_histo[:], storage_ix, storage)
				ip += int(matched)
			}
			ip++
			next_hash = hash5(in[ip:], shift)
		}
	}

emit_remainder:
	input += int(block_size)
	input_size -= block_size
	block_size = min(input_size, mergeBlockSize)

	if input_size > 0 && total_block_size+block_size <= 1<<20 &&
		e.shouldMergeBlock(in[input:], block_size, lit_depth[:]) {
		total_block_size += block_size
		updateBits(20, uint32(total_block_size-1), mlen_storage_ix, storage)
		goto emit_commands
	}

	if next_emit < ip_end {
		var insertlen uint = uint(ip_end - next_emit)
		if insertlen < 6210 {
			q0EmitInsertLen(insertlen, cmd_depth, cmd_bits, cmd_histo[:], storage_ix, storage)
			emitLiterals(in[next_emit:], insertlen, lit_depth[:], lit_bits[:], storage_ix, storage)
		} else if shouldUseUncompressedMode(uint(next_emit-metablockStart), insertlen, literal_ratio) {
			emitUncompressedMetaBlock1(in[metablockStart:], in[ip_end:], mlen_storage_ix-3, storage_ix, storage)
		} else {
			emitLongInsertLen(insertlen, cmd_depth, cmd_bits, cmd_histo[:], storage_ix, storage)
			emitLiterals(in[next_emit:], insertlen, lit_depth[:], lit_bits[:], storage_ix, storage)
		}
	}
	next_emit = ip_end

next_block:
	if input_size > 0 {
		metablockStart = input
		block_size = min(input_size, firstBlockSize)
		total_block_size = block_size
		mlen_storage_ix = *storage_ix + 3
		storeMetaBlockHeader1(block_size, false, storage_ix, storage)
		WriteBits(13, 0, storage_ix, storage)
		literal_ratio = e.buildAndStoreLiteralPrefixCode(in[input:], block_size, lit_depth[:], lit_bits[:], storage_ix, storage)
		e.buildAndStoreCommandPrefixCode(cmd_histo[:], cmd_depth, cmd_bits, storage_ix, storage)
		goto emit_commands
	}

	if !is_last {
		cmd_code[0] = 0
		*cmd_code_numbits = 0
		var startBits uint = 0
		e.buildAndStoreCommandPrefixCodeToBuffer(
			cmd_histo[:],
			cmd_depth,
			cmd_bits,
			&startBits,
			cmd_code,
		)
		*cmd_code_numbits = startBits
	}
}

func (e *Encoder) compressFragmentFast(
	input []byte,
	input_size uint,
	is_last bool,
	table []uint32,
	cmd_depth []byte,
	cmd_bits []uint16,
	cmd_code_numbits *uint,
	cmd_code []byte,
	storage_ix *uint,
	storage []byte,
) {
	if input_size == 0 {
		assert(is_last)
		WriteBits(1, 1, storage_ix, storage)
		WriteBits(1, 1, storage_ix, storage)
		*storage_ix = (*storage_ix + 7) &^ 7
		return
	}

	initial_storage_ix := *storage_ix
	e.compressFragmentFastImpl(
		input,
		input_size,
		is_last,
		table,
		uint(common.Log2FloorNonZero(uint(len(table)))),
		cmd_depth,
		cmd_bits,
		cmd_code_numbits,
		cmd_code,
		storage_ix,
		storage,
	)

	if *storage_ix-initial_storage_ix > 31+(input_size<<3) {
		emitUncompressedMetaBlock1(
			input,
			input[input_size:],
			initial_storage_ix,
			storage_ix,
			storage,
		)
	}

	if is_last {
		WriteBits(1, 1, storage_ix, storage) /* islast */
		WriteBits(1, 1, storage_ix, storage) /* isempty */
		*storage_ix = (*storage_ix + 7) &^ 7
	}
}

// Flush writes an empty metadata block to align the stream to a byte boundary
// and returns the flushed bytes.
func (e *Encoder) Flush() []byte {
	if e.lastBytesBits == 0 {
		return nil
	}
	seal := uint32(e.lastBytes)
	sealBits := uint(e.lastBytesBits)
	e.lastBytes = 0
	e.lastBytesBits = 0

	/* is_last = 0, data_nibbles = 11, reserved = 0, meta_nibbles = 00 */
	seal |= 0x6 << sealBits
	sealBits += 6

	storage := e.getStorage(8)
	storage[0] = byte(seal)
	if sealBits > 8 {
		storage[1] = byte(seal >> 8)
	}
	if sealBits > 16 {
		storage[2] = byte(seal >> 16)
	}
	return storage[:(sealBits+7)>>3]
}
