package hash

import (
	"encoding/binary"
	"fmt"

	"github.com/nijaru/brotli/internal/common"
)

type hasherCommon struct {
	params           common.HasherParams
	Is_prepared_     bool
	dict_num_lookups uint
	dict_num_matches uint
}

func (h *hasherCommon) Common() *hasherCommon {
	return h
}

type Handle interface {
	Common() *hasherCommon
	Initialize(params *common.EncoderParams)
	Prepare(one_shot bool, input_size uint, data []byte)
	StitchToPreviousBlock(num_bytes uint, position uint, ringbuffer []byte, ringbuffer_mask uint)
	HashTypeLength() uint
	StoreLookahead() uint
	PrepareDistanceCache(distance_cache []int)
	FindLongestMatch(
		dictionary *common.EncoderDictionary,
		data []byte,
		ring_buffer_mask uint,
		distance_cache []int,
		cur_ix uint,
		max_length uint,
		max_backward uint,
		gap uint,
		max_distance uint,
		out *SearchResult,
	)
	StoreRange(data []byte, mask uint, ix_start uint, ix_end uint)
	Store(data []byte, mask uint, ix uint)
}

const KCutoffTransformsCount uint32 = 10

/*   0,  12,   27,    23,    42,    63,    56,    48,    59,    64 */
/* 0+0, 4+8, 8+19, 12+11, 16+26, 20+43, 24+32, 28+20, 32+27, 36+28 */
const KCutoffTransforms uint64 = 0x071B520ADA2D3200

type SearchResult struct {
	Len            uint
	Distance       uint
	Score          uint
	Len_code_delta int
}

const (
	KHashMul32     uint32 = 0x1E35A7BD
	kHashMul64     uint64 = 0x1E35A7BD1E35A7BD
	kHashMul64Long uint64 = 0x1FE35A7BD3579BD3
)

func hash14(data []byte) uint32 {
	var h uint32 = binary.LittleEndian.Uint32(data) * KHashMul32
	return h >> (32 - 14)
}

func prepareDistanceCache(distance_cache []int, num_distances int) {
	if num_distances > 4 {
		var last_distance int = distance_cache[0]
		distance_cache[4] = last_distance - 1
		distance_cache[5] = last_distance + 1
		distance_cache[6] = last_distance - 2
		distance_cache[7] = last_distance + 2
		distance_cache[8] = last_distance - 3
		distance_cache[9] = last_distance + 3
		if num_distances > 10 {
			var next_last_distance int = distance_cache[1]
			distance_cache[10] = next_last_distance - 1
			distance_cache[11] = next_last_distance + 1
			distance_cache[12] = next_last_distance - 2
			distance_cache[13] = next_last_distance + 2
			distance_cache[14] = next_last_distance - 3
			distance_cache[15] = next_last_distance + 3
		}
	}
}

const (
	literalByteScore = 135
	ScorePerBit      = 30
	ScoreBase        = ScorePerBit * 8 * 8
)

func backwardReferenceScore(copy_length uint, backward_reference_offset uint) uint {
	return ScoreBase + literalByteScore*uint(
		copy_length,
	) - ScorePerBit*uint(
		common.Log2FloorNonZero(backward_reference_offset),
	)
}

func backwardReferenceScoreUsingLastDistance(copy_length uint) uint {
	return literalByteScore*uint(copy_length) + ScoreBase + 15
}

func backwardReferencePenaltyUsingLastDistance(distance_short_code uint) uint {
	return uint(39) + ((0x1CA10 >> (distance_short_code & 0xE)) & 0xE)
}

// The shallow plan checks just the first entry. Stop probing after
// fewer than one successful lookup per 128 entries.
func (h *hasherCommon) searchDictionary(dict *common.EncoderDictionary, data []byte, limit, back, maxDistance uint, out *SearchResult, shallow bool) {
	if h.dict_num_matches < h.dict_num_lookups>>7 {
		return
	}
	key := hash14(data) << 1
	count := uint32(2)
	if shallow {
		count = 1
	}
	h.dict_num_lookups += uint(count)
	for _, item := range dict.Hash_table[key : key+count] {
		if item == 0 {
			continue
		}
		length, id := uint(item&31), uint(item>>5)
		if length > limit {
			continue
		}
		words := dict.Words
		word := words.Data[uint(words.Offsets_by_length[length])+length*id:]
		if data[0] != word[0] {
			continue
		}
		matched := common.FindMatchLengthWithLimit(data, word, length)
		cut := length - matched
		if cut >= uint(dict.CutoffTransformsCount) {
			continue
		}
		transform := cut<<2 + uint(dict.CutoffTransforms>>(cut*6)&63)
		distance := back + 1 + id + (transform << words.Size_bits_by_length[length])
		if distance > maxDistance {
			continue
		}
		if score := backwardReferenceScore(matched, distance); score >= out.Score {
			*out = SearchResult{Len: matched, Len_code_delta: int(cut), Distance: distance, Score: score}
			h.dict_num_matches++
		}
	}
}

type BackwardMatch struct {
	Distance      uint32
	LengthAndCode uint32
}

func initBackwardMatch(self *BackwardMatch, dist uint, len uint) {
	self.Distance = uint32(dist)
	self.LengthAndCode = uint32(len << 5)
}

func initDictionaryBackwardMatch(self *BackwardMatch, dist uint, len uint, len_code uint) {
	self.Distance = uint32(dist)
	var tmp uint
	if len == len_code {
		tmp = 0
	} else {
		tmp = len_code
	}
	self.LengthAndCode = uint32(len<<5 | tmp)
}

func BackwardMatchLength(m BackwardMatch) uint {
	return uint(m.LengthAndCode >> 5)
}

func BackwardMatchLengthCode(m BackwardMatch) uint {
	var code uint = uint(m.LengthAndCode) & 31
	if code != 0 {
		return code
	} else {
		return BackwardMatchLength(m)
	}
}

func HasherReset(handle Handle) {
	if handle == nil {
		return
	}
	handle.Common().Is_prepared_ = false
}

func HasherSetup(
	handle *Handle,
	params *common.EncoderParams,
	data []byte,
	position uint,
	input_size uint,
	is_last bool,
) {
	if *handle == nil || (*handle).Common().params != params.Hasher {
		h := newHasher(params.Hasher)
		h.Common().params = params.Hasher
		h.Initialize(params)
		*handle = h
	}
	h := *handle
	c := h.Common()
	if c.Is_prepared_ {
		return
	}
	h.Prepare(position == 0 && is_last, input_size, data)
	if position == 0 {
		c.dict_num_lookups, c.dict_num_matches = 0, 0
	}
	c.Is_prepared_ = true
}

func InitOrStitchToPreviousBlock(
	handle *Handle,
	data []byte,
	mask uint,
	params *common.EncoderParams,
	position uint,
	input_size uint,
	is_last bool,
) {
	HasherSetup(handle, params, data, position, input_size, is_last)
	self := *handle
	self.StitchToPreviousBlock(input_size, position, data, mask)
}

func newHasher(p common.HasherParams) Handle {
	switch p.Type_ {
	case 2:
		return newQuick(16, 1, 5, true)
	case 3:
		return newQuick(16, 2, 5, false)
	case 4:
		return newQuick(17, 4, 5, true)
	case 5:
		return &h5{}
	case 6:
		return &h6{}
	case PhraseIndex:
		switch p.Block_bits {
		case 3:
			return &phraseIndex[[8]uint32]{}
		case 4:
			return &phraseIndex[[16]uint32]{}
		default:
			panic("invalid phrase index depth")
		}
	case DualIndex:
		switch p.Block_bits {
		case 3:
			return &dualIndex[[8]uint32, [8]uint32]{}
		case 4:
			return &dualIndex[[16]uint32, [16]uint32]{}
		case 5:
			return &dualIndex[[16]uint32, [32]uint32]{}
		default:
			panic("invalid dual index depth")
		}
	case 10:
		return &H10{}
	case 35:
		return &hashComposite{
			ha: newHasher(common.HasherParams{Type_: 3}),
			hb: &hashRolling{jump: 4},
		}
	case 40:
		return &hashForgetfulChain{
			bucketBits:              15,
			numBanks:                1,
			bankBits:                16,
			numLastDistancesToCheck: 4,
		}
	case 41:
		return &hashForgetfulChain{
			bucketBits:              15,
			numBanks:                1,
			bankBits:                16,
			numLastDistancesToCheck: 10,
		}
	case 42:
		return &hashForgetfulChain{
			bucketBits:              15,
			numBanks:                512,
			bankBits:                9,
			numLastDistancesToCheck: 16,
		}
	case 54:
		return newQuick(20, 4, 7, false)
	case 55:
		return &hashComposite{
			ha: newHasher(common.HasherParams{Type_: 54}),
			hb: &hashRolling{jump: 4},
		}
	case 65:
		return &hashComposite{
			ha: newHasher(common.HasherParams{Type_: 6}),
			hb: &hashRolling{jump: 1},
		}
	}

	panic(fmt.Sprintf("unknown hasher type: %d", p.Type_))
}
