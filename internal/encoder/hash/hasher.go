package hash

import (
	"encoding/binary"
	"fmt"

	"github.com/nijaru/brotli/internal/common"
)

type hasherCommon struct {
	params           common.HasherParams
	Is_prepared_     bool
	compact          bool
	layout           uint8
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
	HashTypeLength() uint
	StoreLookahead() uint
	StoreRange(data []byte, mask uint, ix_start uint, ix_end uint)
	Store(data []byte, mask uint, ix uint)
}

// Matcher searches for one best match. H10 instead enumerates candidates for Zopfli.
type Matcher interface {
	Handle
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
}

type SearchResult struct {
	Len            uint
	Distance       uint
	Score          uint
	Len_code_delta int
	// Lookahead marks the parser's one-byte delay probe, which spends
	// fewer long-row candidates than the main match search.
	Lookahead bool
}

const (
	KHashMul32     uint32 = 0x1E35A7BD
	kHashMul64Long uint64 = 0x1FE35A7BD3579BD3
)

func hash14(data []byte) uint32 {
	var h uint32 = binary.LittleEndian.Uint32(data) * KHashMul32
	return h >> (32 - 14)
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

// The shallow plan checks just the first entry. Keep the cutoff in this
// inline wrapper so literal runs stop paying for calls after poor results.
func (h *hasherCommon) searchDictionary(dict *common.EncoderDictionary, data []byte, limit, back, maxDistance uint, out *SearchResult, shallow bool) {
	if h.dict_num_matches >= h.dict_num_lookups>>7 {
		h.lookupDictionary(dict, data, limit, back, maxDistance, out, shallow)
	}
}

func (h *hasherCommon) lookupDictionary(dict *common.EncoderDictionary, data []byte, limit, back, maxDistance uint, out *SearchResult, shallow bool) {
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
		if cut >= uint(len(common.CutoffTransforms)) {
			continue
		}
		transform := uint(common.CutoffTransforms[cut])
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

// SparseStride progressively thins history stores in long literal runs.
func SparseStride(pos, sparseAt, spree, maxStride uint) uint {
	if pos > sparseAt+16*spree {
		return maxStride
	}
	if pos > sparseAt+4*spree {
		return 4
	}
	return 2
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
	oneShot := position == 0 && is_last
	// Only a complete first block bounds every position in the stream.
	// Phrase keys need five bytes of lookahead, so even position+1 fits
	// in uint16. Reuse a wider index across resets, but never the reverse.
	bounded := oneShot && input_size <= 1<<16
	adaptive := false
	switch params.Hasher.Type_ {
	case PhraseIndex:
		adaptive = params.Hasher.Block_bits >= 3 && params.Hasher.Block_bits <= 5
	case DualIndex:
		adaptive = params.Hasher.Block_bits >= 3 && params.Hasher.Block_bits <= 6
	}
	layout := uint8(layoutDefault)
	if adaptive && !bounded {
		if position == 0 {
			layout = chooseIndexLayout(data, input_size)
			if layout == layoutWide && params.Hasher.Type_ != PhraseIndex {
				layout = layoutDefault
			}
		} else if handle != nil && *handle != nil {
			// Keep the layout chosen from the first block for this stream.
			layout = (*handle).Common().layout
		}
	}
	h := *handle
	// Default and wide layouts differ only in key count, which Prepare
	// adjusts in place. Only the fast layout changes the row type.
	if h == nil || h.Common().params != params.Hasher || (h.Common().compact && !bounded) ||
		(h.Common().layout == layoutFast) != (layout == layoutFast) {
		p := params.Hasher
		if layout == layoutFast {
			// More keys and shorter rows trade a small amount of density on
			// high-entropy data for substantially fewer probes.
			p.Block_bits--
		}
		if p.Type_ == 10 {
			h = &H10{}
		} else if bounded && (p.Type_ == PhraseIndex || p.Type_ == DualIndex) {
			h = newIndex[uint16](p)
			h.Common().compact = true
		} else {
			h = newHasher(p)
		}
		h.Common().params = params.Hasher
		h.Initialize(params)
		*handle = h
	}
	c := h.Common()
	if c.Is_prepared_ {
		return
	}
	c.layout = layout
	h.Prepare(oneShot, input_size, data)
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
	stitch(*handle, input_size, position, data, mask)
}

// Insert just the old positions that gained a complete hash key. Flush
// can split one prefix across several blocks shorter than the lookahead.
func stitch(h Handle, size, pos uint, data []byte, mask uint) {
	switch index := h.(type) {
	case *H10:
		// Tree insertion also grows the forest and limits backward distances.
		index.StitchToPreviousBlock(size, pos, data, mask)
		return
	case *hashComposite:
		index.rolling.seed(size, pos, data, mask)
		h = index.primary
	}
	tail := h.StoreLookahead() - 1
	if pos != 0 && pos+size > tail {
		h.StoreRange(data, mask, pos-min(pos, tail), min(pos, pos+size-tail))
	}
}

func newIndex[P position](p common.HasherParams) Matcher {
	switch p.Type_ {
	case PhraseIndex:
		switch p.Block_bits {
		case 2:
			return &phraseIndex[P, [4]P]{}
		case 3:
			return &phraseIndex[P, [8]P]{}
		case 4:
			return &phraseIndex[P, [16]P]{}
		case 5:
			return &phraseIndex[P, [32]P]{}
		default:
			panic("invalid phrase index depth")
		}
	case DualIndex:
		switch p.Block_bits {
		case 2:
			return &dualIndex[P, [4]P, [4]P]{}
		case 3:
			return &dualIndex[P, [8]P, [8]P]{}
		case 4:
			return &dualIndex[P, [16]P, [16]P]{}
		case 5:
			return &dualIndex[P, [16]P, [32]P]{}
		case 6:
			return &dualIndex[P, [32]P, [64]P]{}
		default:
			panic("invalid dual index depth")
		}
	default:
		panic("invalid matcher index")
	}
}

func newHasher(p common.HasherParams) Matcher {
	switch p.Type_ {
	case 2:
		return newQuick[[6]byte](16)
	case 3:
		return newQuick[[7]byte](16)
	case 4:
		return newQuick[[8]byte](17)
	case 5:
		return &h5{}
	case 6:
		return &h6{}
	case PhraseIndex, DualIndex:
		return newIndex[uint32](p)
	case 35:
		return &hashComposite{
			primary: newHasher(common.HasherParams{Type_: 3}),
			rolling: hashRolling{jump: 4},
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
		return newQuick[[8]byte](19)
	case 55:
		return &hashComposite{
			primary: newHasher(common.HasherParams{Type_: 54}),
			rolling: hashRolling{jump: 4},
		}
	case 65:
		return &hashComposite{
			primary: newHasher(common.HasherParams{Type_: 6}),
			rolling: hashRolling{jump: 1},
		}
	}

	panic(fmt.Sprintf("unknown hasher type: %d", p.Type_))
}
