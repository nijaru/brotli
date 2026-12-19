package encoder

import (
	"io"
	"sync"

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
	DistCache        [4]int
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
	work                   *workspace
}

// workspace keeps the large reusable buffers from one completed stream.
// Pools are keyed by Plan so reused buffers always match stream settings;
// sync.Pool lets the runtime reclaim them under memory pressure.
type workspace struct {
	hasher             Handle
	commands           []Command
	storage            []byte
	ringData           []byte
	commandBuf         []uint32
	literalBuf         []byte
	largeTable         []int
	largeTableSize     uint
	zopfliNodes        []zopfliNode
	zopfliMatches      []BackwardMatch
	zopfliNumMatches   []byte
	zopfliLiteralCosts []float32
	zopfliCostDist     []float32
}

// Bound retained buffers for unusually large streams while keeping normal
// high-quality workspaces reusable. Plan-owned matcher rows have fixed,
// already bounded footprints; these fields scale with input or window size.
const (
	maxPooledEncoderRing     = 9 << 20
	maxPooledEncoderStorage  = 4 << 20
	maxPooledEncoderCommands = 128 << 10
	maxPooledZopfliMatches   = 1 << 20
)

func trimRetainedSlice[T any](buf *[]T, maxCap int) {
	if cap(*buf) > maxCap {
		*buf = nil
	}
}

func (w *workspace) trim() {
	trimRetainedSlice(&w.ringData, maxPooledEncoderRing)
	trimRetainedSlice(&w.storage, maxPooledEncoderStorage)
	trimRetainedSlice(&w.commands, maxPooledEncoderCommands)
	trimRetainedSlice(&w.zopfliMatches, maxPooledZopfliMatches)
}

var workspacePools sync.Map // map[Plan]*sync.Pool of *workspace

func workspacePool(plan Plan) *sync.Pool {
	if v, ok := workspacePools.Load(plan); ok {
		return v.(*sync.Pool)
	}
	v, _ := workspacePools.LoadOrStore(plan, new(sync.Pool))
	return v.(*sync.Pool)
}

// ReleaseWorkspace detaches and retains the large buffers after a stream
// completes. Scalar state and stream ownership stay with the caller.
func (s *State) ReleaseWorkspace() {
	if s == nil {
		return
	}
	ws := s.work
	if ws == nil {
		ws = &workspace{}
	}
	*ws = workspace{
		hasher:             s.Hasher_,
		commands:           s.Commands,
		storage:            s.Storage,
		ringData:           s.Ringbuffer_.Data_,
		commandBuf:         s.CommandBuf,
		literalBuf:         s.LiteralBuf,
		largeTable:         s.LargeTable,
		largeTableSize:     s.LargeTableSize,
		zopfliNodes:        s.ZopfliNodes,
		zopfliMatches:      s.ZopfliMatches,
		zopfliNumMatches:   s.ZopfliNumMatches,
		zopfliLiteralCosts: s.ZopfliLiteralCosts,
		zopfliCostDist:     s.ZopfliCostDist,
	}
	s.Hasher_ = nil
	s.Commands = nil
	s.Storage = nil
	s.Ringbuffer_.Data_ = nil
	s.Ringbuffer_.Buffer_ = nil
	s.CommandBuf = nil
	s.LiteralBuf = nil
	s.LargeTable = nil
	s.LargeTableSize = 0
	s.ZopfliNodes = nil
	s.ZopfliMatches = nil
	s.ZopfliNumMatches = nil
	s.ZopfliLiteralCosts = nil
	s.ZopfliCostDist = nil
	s.blockDst = nil
	s.Dst = nil
	s.Err = nil
	s.work = nil
	ws.trim()
	workspacePool(s.Plan).Put(ws)
}

// AttachWorkspace restores retained buffers for a stream with the same Plan.
// Existing state, such as a Reset on an open Writer, is left untouched.
func (s *State) AttachWorkspace(plan Plan) {
	if s == nil {
		return
	}
	if s.Hasher_ != nil || s.Commands != nil || s.Storage != nil || s.Ringbuffer_.Data_ != nil || s.CommandBuf != nil || s.LiteralBuf != nil || s.LargeTable != nil || s.ZopfliNodes != nil || s.ZopfliMatches != nil {
		return
	}
	ws, _ := workspacePool(plan).Get().(*workspace)
	if ws == nil {
		return
	}
	s.work = ws
	s.Plan = plan
	s.Hasher_ = ws.hasher
	s.Commands = ws.commands
	s.Storage = ws.storage
	s.Ringbuffer_.Data_ = ws.ringData
	s.Ringbuffer_.Buffer_ = nil
	s.CommandBuf = ws.commandBuf
	s.LiteralBuf = ws.literalBuf
	s.LargeTable = ws.largeTable
	s.LargeTableSize = ws.largeTableSize
	s.ZopfliNodes = ws.zopfliNodes
	s.ZopfliMatches = ws.zopfliMatches
	s.ZopfliNumMatches = ws.zopfliNumMatches
	s.ZopfliLiteralCosts = ws.zopfliLiteralCosts
	s.ZopfliCostDist = ws.zopfliCostDist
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
