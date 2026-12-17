package encoder

import (
	"io"

	"github.com/nijaru/brotli/internal/common"
)

/* Copyright 2016 Google Inc. All Rights Reserved.

   Distributed under MIT license.
   See file LICENSE for detail or copy at https://opensource.org/licenses/MIT
*/

// State holds the reusable Q1–11 encoder workspace and stream state.
type State struct {
	// Streaming writes to Dst; EncodeBlock appends to blockDst instead.
	Dst      io.Writer
	blockDst []byte
	Err      error
	Plan     Plan

	Params           common.EncoderParams
	Hasher_          Handle
	candidates       [2]SearchResult
	InputPos         uint64
	Ringbuffer_      common.RingBuffer
	Commands         []Command
	NumLiterals      uint
	LastInsertLen    uint
	LastFlushPos     uint64
	LastProcessedPos uint64
	DistCache        [common.NumDistanceShortCodes]int
	SavedDistCache   [4]int
	LastBytes        uint16
	LastBytesBits    byte
	PrevByte         byte
	PrevByte2        byte
	Storage          []byte
	LargeTable       []int
	LargeTableSize   uint
	CommandBuf       []uint32
	LiteralBuf       []byte
	// Zopfli reusable buffers (Q10-Q11)
	ZopfliNodes        []zopfliNode
	ZopfliMatches      []BackwardMatch
	ZopfliNumMatches   []byte
	ZopfliLiteralCosts []float32
	ZopfliCostDist     []float32
	TinyBuf            struct {
		U64 [2]uint64
		U8  [16]byte
	}
	RemainingMetadataBytes uint32
	StreamState            int
	IsLastBlockEmitted     bool
	IsMetadata             bool
	MetaBlockRemainingLen  int
	IsInitialized          bool
}

// InitState initializes or resets the encoder state.
func InitState(s *State, plan Plan) {
	// The binary tree indexes its forest by window size.
	if s.Plan.Lgwin != plan.Lgwin {
		s.Hasher_ = nil
	}
	s.Plan = plan
	s.Params = common.EncoderParams{
		Quality: plan.Quality, Lgwin: uint(plan.Lgwin),
		Lgblock: plan.Lgblock, Large_window: plan.LargeWindow,
	}
	s.InputPos = 0
	s.Commands = s.Commands[:0]
	s.NumLiterals = 0
	s.LastInsertLen = 0
	s.LastFlushPos = 0
	s.LastProcessedPos = 0
	s.PrevByte = 0
	s.PrevByte2 = 0
	if s.Hasher_ != nil {
		s.Hasher_.Common().Is_prepared_ = false
	}

	s.StreamState = streamProcessing
	s.IsLastBlockEmitted = false
	s.IsInitialized = false

	common.RingBufferInit(&s.Ringbuffer_)

	/* Initialize distance cache. */
	s.DistCache[0] = 4
	s.DistCache[1] = 11
	s.DistCache[2] = 15
	s.DistCache[3] = 16
	copy(s.SavedDistCache[:], s.DistCache[:])

	s.RemainingMetadataBytes = 0x7FFFFFFF // math.MaxUint32
}
