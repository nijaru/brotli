package encoder

import (
	"github.com/nijaru/brotli/internal/common"
)

/* Copyright 2013 Google Inc. All Rights Reserved.

   Distributed under MIT license.
   See file LICENSE for detail or copy at https://opensource.org/licenses/MIT
*/

/* Block split point selection utilities. */

type BlockSplit struct {
	Num_types          uint
	Num_blocks         uint
	Types              []byte
	Lengths            []uint32
	Types_alloc_size   uint
	Lengths_alloc_size uint
}

func countLiterals(cmds []Command) uint {
	var total_length uint = 0
	/* Count how many we have. */

	for i := range cmds {
		total_length += uint(cmds[i].Insert_len_)
	}

	return total_length
}

func copyLiteralsToByteArray(cmds []Command, data []byte, offset uint, mask uint, literals []byte) {
	var pos uint = 0
	var from_pos uint = offset & mask
	for i := range cmds {
		var insert_len uint = uint(cmds[i].Insert_len_)
		if from_pos+insert_len > mask {
			var head_size uint = mask + 1 - from_pos
			copy(literals[pos:], data[from_pos:][:head_size])
			from_pos = 0
			pos += head_size
			insert_len -= head_size
		}

		if insert_len > 0 {
			copy(literals[pos:], data[from_pos:][:insert_len])
			pos += insert_len
		}

		from_pos = uint((uint32(from_pos+insert_len) + CommandCopyLen(&cmds[i])) & uint32(mask))
	}
}

func myRand(seed *uint32) uint32 {
	/* Initial seed should be 7. In this case, loop length is (1 << 29). */
	*seed *= 16807

	return *seed
}

func bitCost(count uint) float64 {
	if count == 0 {
		return -2.0
	} else {
		return common.FastLog2(count)
	}
}

const histogramsPerBatch = 64

const clustersPerBatch = 16

func InitBlockSplit(self *BlockSplit) {
	self.Num_types = 0
	self.Num_blocks = 0
	self.Types = self.Types[:0]
	self.Lengths = self.Lengths[:0]
	self.Types_alloc_size = 0
	self.Lengths_alloc_size = 0
}

func SplitBlock(
	cmds []Command,
	data []byte,
	pos uint,
	mask uint,
	params *common.EncoderParams,
	mb *MetaBlockSplit,
) {
	w := &mb.split
	literals := scratch(&w.literals, int(countLiterals(cmds)))
	copyLiteralsToByteArray(cmds, data, pos, mask, literals)
	iterations := 3
	if params.Quality >= common.HqZopflificationQuality {
		iterations = 10
	}
	splitSymbols(w, literals, iterations, &mb.Literal_split, literalModel, &w.literalHist)

	// Commands and distances never need to be materialized together.
	codes := scratch(&w.codes, len(cmds))
	for i := range cmds {
		codes[i] = cmds[i].Cmd_prefix_
	}
	splitSymbols(w, codes, iterations, &mb.Command_split, commandModel, &w.commandHist)
	codes = codes[:0]
	for i := range cmds {
		cmd := &cmds[i]
		if CommandCopyLen(cmd) != 0 && cmd.Cmd_prefix_ >= 128 {
			codes = append(codes, cmd.Dist_prefix_&0x3ff)
		}
	}
	splitSymbols(w, codes, iterations, &mb.Distance_split, distanceModel, &w.distanceHist)
}
