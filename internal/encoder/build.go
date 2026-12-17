package encoder

import (
	"github.com/nijaru/brotli/internal/common"
)

const maxStaticContexts = 13

type blockSplitIterator struct {
	split_  *BlockSplit
	idx_    uint
	type_   uint
	length_ uint
}

func initBlockSplitIterator(self *blockSplitIterator, split *BlockSplit) {
	self.split_ = split
	self.idx_ = 0
	self.type_ = 0
	if len(split.Lengths) > 0 {
		self.length_ = uint(split.Lengths[0])
	} else {
		self.length_ = 0
	}
}

func blockSplitIteratorNext(self *blockSplitIterator) {
	if self.length_ == 0 {
		self.idx_++
		self.type_ = uint(self.split_.Types[self.idx_])
		self.length_ = uint(self.split_.Lengths[self.idx_])
	}
	self.length_--
}

func buildHistogramsWithContext(
	cmds []Command,
	literal_split *BlockSplit,
	insert_and_copy_split *BlockSplit,
	dist_split *BlockSplit,
	ringbuffer []byte,
	start_pos uint,
	mask uint,
	prev_byte byte,
	prev_byte2 byte,
	context_modes []int,
	literal_histograms []common.HistogramLiteral,
	insert_and_copy_histograms []common.HistogramCommand,
	copy_dist_histograms []common.HistogramDistance,
) {
	var pos uint = start_pos
	var literal_it blockSplitIterator
	var insert_and_copy_it blockSplitIterator
	var dist_it blockSplitIterator

	initBlockSplitIterator(&literal_it, literal_split)
	initBlockSplitIterator(&insert_and_copy_it, insert_and_copy_split)
	initBlockSplitIterator(&dist_it, dist_split)
	for i := range cmds {
		var cmd *Command = &cmds[i]
		var j uint
		blockSplitIteratorNext(&insert_and_copy_it)
		common.HistogramAddCommand(
			&insert_and_copy_histograms[insert_and_copy_it.type_],
			uint(cmd.Cmd_prefix_),
		)

		for j = uint(cmd.Insert_len_); j != 0; j-- {
			var ctx uint
			blockSplitIteratorNext(&literal_it)
			ctx = literal_it.type_
			if context_modes != nil {
				var lut common.ContextLUT = common.GetContextLUT(context_modes[ctx])
				ctx = (ctx << common.LiteralContextBits) + uint(
					common.GetContext(prev_byte, prev_byte2, lut),
				)
			}

			common.HistogramAddLiteral(&literal_histograms[ctx], uint(ringbuffer[pos&mask]))
			prev_byte2 = prev_byte
			prev_byte = ringbuffer[pos&mask]
			pos++
		}

		pos += uint(CommandCopyLen(cmd))
		if CommandCopyLen(cmd) != 0 {
			prev_byte2 = ringbuffer[(pos-2)&mask]
			prev_byte = ringbuffer[(pos-1)&mask]
			if cmd.Cmd_prefix_ >= 128 {
				var ctx uint
				blockSplitIteratorNext(&dist_it)
				ctx = uint(
					uint32(dist_it.type_<<common.DistanceContextBits) + CommandDistanceContext(cmd),
				)
				common.HistogramAddDistance(
					&copy_dist_histograms[ctx],
					uint(cmd.Dist_prefix_)&0x3FF,
				)
			}
		}
	}
}

func mapStaticContexts(num_contexts uint, static_context_map []uint32, mb *MetaBlockSplit) {
	var i uint
	mb.Literal_context_map_size = mb.Literal_split.Num_types << common.LiteralContextBits
	if cap(mb.Literal_context_map) < int(mb.Literal_context_map_size) {
		mb.Literal_context_map = make([]uint32, mb.Literal_context_map_size)
	} else {
		mb.Literal_context_map = mb.Literal_context_map[:mb.Literal_context_map_size]
	}
	for i = 0; i < mb.Literal_split.Num_types; i++ {
		var offset uint32 = uint32(i * num_contexts)
		var j uint
		for j = 0; j < 1<<common.LiteralContextBits; j++ {
			mb.Literal_context_map[(i<<common.LiteralContextBits)+j] = offset + static_context_map[j]
		}
	}
}

func BuildMetaBlock(
	ringbuffer []byte,
	pos uint,
	mask uint,
	params *common.EncoderParams,
	prev_byte byte,
	prev_byte2 byte,
	cmds []Command,
	literal_context_mode int,
	mb *MetaBlockSplit,
) {
	var distance_histograms []common.HistogramDistance
	var literal_histograms []common.HistogramLiteral
	var literal_context_modes []int = nil
	var literal_histograms_size uint
	var distance_histograms_size uint
	var i uint
	var literal_context_multiplier uint = 1
	var npostfix uint32
	var ndirect_msb uint32 = 0
	var check_orig bool = true
	var best_dist_cost float64 = 1e99
	var orig_params common.EncoderParams = *params
	var new_params common.EncoderParams = *params

	for npostfix = 0; npostfix <= common.MaxNpostfix; npostfix++ {
		for ; ndirect_msb < 16; ndirect_msb++ {
			var ndirect uint32 = ndirect_msb << npostfix
			var skip bool
			var dist_cost float64
			InitDistanceParams(&new_params, npostfix, ndirect)
			if npostfix == orig_params.Dist.Distance_postfix_bits &&
				ndirect == orig_params.Dist.Num_direct_distance_codes {
				check_orig = false
			}
			skip = !computeDistanceCost(cmds, &orig_params.Dist, &new_params.Dist, &dist_cost)
			if skip || (dist_cost > best_dist_cost) {
				break
			}
			best_dist_cost = dist_cost
			params.Dist = new_params.Dist
		}
		if ndirect_msb > 0 {
			ndirect_msb--
		}
		ndirect_msb /= 2
	}

	if check_orig {
		var dist_cost float64
		computeDistanceCost(cmds, &orig_params.Dist, &orig_params.Dist, &dist_cost)
		if dist_cost < best_dist_cost {
			params.Dist = orig_params.Dist
		}
	}

	RecomputeDistancePrefixes(cmds, &orig_params.Dist, &params.Dist)
	SplitBlock(
		cmds,
		ringbuffer,
		pos,
		mask,
		params,
		mb,
	)

	if !params.Disable_literal_context_modeling {
		literal_context_multiplier = 1 << common.LiteralContextBits
		if cap(mb.Literal_context_modes) < int(mb.Literal_split.Num_types) {
			mb.Literal_context_modes = make([]int, mb.Literal_split.Num_types)
		}
		literal_context_modes = mb.Literal_context_modes[:mb.Literal_split.Num_types]
		for i = 0; i < mb.Literal_split.Num_types; i++ {
			literal_context_modes[i] = literal_context_mode
		}
	}

	literal_histograms_size = mb.Literal_split.Num_types * literal_context_multiplier
	if cap(mb.Literal_histograms_temp) < int(literal_histograms_size) {
		mb.Literal_histograms_temp = make([]common.HistogramLiteral, literal_histograms_size)
	}
	literal_histograms = mb.Literal_histograms_temp[:literal_histograms_size]
	common.ClearHistogramsLiteral(literal_histograms, literal_histograms_size)

	distance_histograms_size = mb.Distance_split.Num_types << common.DistanceContextBits
	if cap(mb.Distance_histograms_temp) < int(distance_histograms_size) {
		mb.Distance_histograms_temp = make([]common.HistogramDistance, distance_histograms_size)
	}
	distance_histograms = mb.Distance_histograms_temp[:distance_histograms_size]
	common.ClearHistogramsDistance(distance_histograms, distance_histograms_size)

	mb.Command_histograms_size = mb.Command_split.Num_types
	if cap(mb.Command_histograms) < int(mb.Command_histograms_size) {
		mb.Command_histograms = make([]common.HistogramCommand, mb.Command_histograms_size)
	} else {
		mb.Command_histograms = mb.Command_histograms[:mb.Command_histograms_size]
	}
	common.ClearHistogramsCommand(mb.Command_histograms, mb.Command_histograms_size)

	buildHistogramsWithContext(
		cmds,
		&mb.Literal_split,
		&mb.Command_split,
		&mb.Distance_split,
		ringbuffer,
		pos,
		mask,
		prev_byte,
		prev_byte2,
		literal_context_modes,
		literal_histograms,
		mb.Command_histograms,
		distance_histograms,
	)
	literal_context_modes = nil

	mb.Literal_context_map_size = mb.Literal_split.Num_types << common.LiteralContextBits
	if cap(mb.Literal_context_map) < int(mb.Literal_context_map_size) {
		mb.Literal_context_map = make([]uint32, mb.Literal_context_map_size)
	} else {
		mb.Literal_context_map = mb.Literal_context_map[:mb.Literal_context_map_size]
	}

	mb.Literal_histograms_size = mb.Literal_context_map_size
	if cap(mb.Literal_histograms) < int(mb.Literal_histograms_size) {
		mb.Literal_histograms = make([]common.HistogramLiteral, mb.Literal_histograms_size)
	} else {
		mb.Literal_histograms = mb.Literal_histograms[:mb.Literal_histograms_size]
	}

	mb.Literal_histograms_size = literalModel.clusterContexts(&mb.split, literal_histograms, mb.Literal_histograms, mb.Literal_context_map)

	if params.Disable_literal_context_modeling {
		for i = mb.Literal_split.Num_types; i != 0; {
			var j uint = 0
			i--
			for ; j < 1<<common.LiteralContextBits; j++ {
				mb.Literal_context_map[(i<<common.LiteralContextBits)+j] = mb.Literal_context_map[i]
			}
		}
	}

	mb.Distance_context_map_size = mb.Distance_split.Num_types << common.DistanceContextBits
	if cap(mb.Distance_context_map) < int(mb.Distance_context_map_size) {
		mb.Distance_context_map = make([]uint32, mb.Distance_context_map_size)
	} else {
		mb.Distance_context_map = mb.Distance_context_map[:mb.Distance_context_map_size]
	}

	mb.Distance_histograms_size = mb.Distance_context_map_size
	if cap(mb.Distance_histograms) < int(mb.Distance_histograms_size) {
		mb.Distance_histograms = make([]common.HistogramDistance, mb.Distance_histograms_size)
	} else {
		mb.Distance_histograms = mb.Distance_histograms[:mb.Distance_histograms_size]
	}

	mb.Distance_histograms_size = distanceModel.clusterContexts(&mb.split, distance_histograms, mb.Distance_histograms, mb.Distance_context_map)
}

func computeDistanceCost(
	cmds []Command,
	orig_params *common.DistanceParams,
	new_params *common.DistanceParams,
	cost *float64,
) bool {
	var equal_params bool = false
	var dist_prefix uint16
	var dist_extra uint32
	var extra_bits float64 = 0.0
	var histo common.HistogramDistance
	common.HistogramClearDistance(&histo)

	if orig_params.Distance_postfix_bits == new_params.Distance_postfix_bits &&
		orig_params.Num_direct_distance_codes == new_params.Num_direct_distance_codes {
		equal_params = true
	}

	for i := range cmds {
		cmd := &cmds[i]
		if CommandCopyLen(cmd) != 0 && cmd.Cmd_prefix_ >= 128 {
			if equal_params {
				dist_prefix = cmd.Dist_prefix_
			} else {
				var distance uint32 = CommandRestoreDistanceCode(cmd, orig_params)
				if distance > uint32(new_params.Max_distance) {
					return false
				}
				common.PrefixEncodeCopyDistance(uint(distance), uint(new_params.Num_direct_distance_codes), uint(new_params.Distance_postfix_bits), &dist_prefix, &dist_extra)
			}
			common.HistogramAddDistance(&histo, uint(dist_prefix)&0x3FF)
			extra_bits += float64(dist_prefix >> 10)
		}
	}

	*cost = common.PopulationCost(histo.Data_[:], histo.Total_count_) + extra_bits
	return true
}
