package decoder

import (
	"io"
	"sync"

	"github.com/nijaru/brotli/internal/common"
)

/* Copyright 2015 Google Inc. All Rights Reserved.

   Distributed under MIT license.
   See file LICENSE for detail or copy at https://opensource.org/licenses/MIT
*/

/* Brotli state for partial streaming decoding. */
const (
	stateUninited = iota
	stateLargeWindowBits
	stateInitialize
	stateMetablockBegin
	stateMetablockHeader
	stateMetablockHeader2
	stateContextModes
	stateCommandBegin
	stateCommandInner
	stateCommandPostDecodeLiterals
	stateCommandPostWrapCopy
	stateUncompressed
	stateMetadata
	stateCommandInnerWrite
	stateMetablockDone
	stateCommandPostWrite1
	stateCommandPostWrite2
	stateHuffmanCode0
	stateHuffmanCode1
	stateHuffmanCode2
	stateHuffmanCode3
	stateContextMap1
	stateContextMap2
	stateTreeGroup
	stateDone
)

const (
	stateMetablockHeaderNone = iota
	stateMetablockHeaderEmpty
	stateMetablockHeaderNibbles
	stateMetablockHeaderSize
	stateMetablockHeaderUncompressed
	stateMetablockHeaderReserved
	stateMetablockHeaderBytes
	stateMetablockHeaderMetadata
)

const (
	stateUncompressedNone = iota
	stateUncompressedWrite
)

const (
	stateTreeGroupNone = iota
	stateTreeGroupLoop
)

const (
	stateContextMapNone = iota
	stateContextMapReadPrefix
	stateContextMapHuffman
	stateContextMapDecode
	stateContextMapTransform
)

const (
	stateHuffmanNone = iota
	stateHuffmanSimpleSize
	stateHuffmanSimpleRead
	stateHuffmanSimpleBuild
	stateHuffmanComplex
	stateHuffmanLengthSymbols
)

const (
	stateDecodeUint8None = iota
	stateDecodeUint8Short
	stateDecodeUint8Long
)

const (
	stateReadBlockLengthNone = iota
	stateReadBlockLengthSuffix
)

const (
	fastCmdBits = huffmanTableBits + 2 // setCommandTree fills four quarters
	fastCmdSize = 1 << fastCmdBits
	fastCmdMask = fastCmdSize - 1
)

// Reader splits member state around fastCmd so Reset clears transient fields
// without touching the 16 KiB command cache. Keeping the cache inline at the
// same offset also lets the fast command loop address it without indirection.
type Reader struct {
	src io.Reader
	buf []byte // scratch space for reading from src
	in  []byte // current chunk to decode; usually aliases buf

	memberState
	fastCmd [fastCmdSize]commandEntry
	memberStateTail

	// Stream policy and reusable workspace survive member boundaries.
	pendingErr        error
	maxWindowBits     uint32
	ringbuffer        []byte
	contextMap        []byte
	contextModes      []byte
	distContextMap    []byte
	blockTypeTrees    []common.HuffmanCode
	blockTypeTreesBuf *huffmanCodeBuf
	blockLenTrees     []common.HuffmanCode
	ringBufferPooled  *pooledRingBuffer
	readBufBox        *readBufBox
	fastDistBuf       *fastDistBuf
	fastDist          []fastDistEntry
	fastDistByContext [4]*fastDistEntryTable
	literalHGroup     huffmanGroup
	insertCopyHGroup  huffmanGroup
	distanceHGroup    huffmanGroup
}

// memberState owns all progress and borrowed slices for a single member.
type memberState struct {
	state       int
	loopCounter int
	br          common.BitReader
	buffer      struct {
		u64 uint64
		u8  [8]byte
	}
	bufferLength        uint32
	pos                 int
	maxBackwardDistance int
	maxDistance         int
	ringbufferSize      int
	ringbufferMask      int
	distRbIdx           int
	distRb              [4]int
	errorCode           int
	sub_loopCounter     uint32
	ringbufferEnd       []byte
	htreeCommand        []common.HuffmanCode
}

// headerScratch holds cold header-decoding arrays outside the hot Reader body.
// It is pooled separately so fresh readers allocate less and Reset clears less.
type headerScratch struct {
	table                 [32]common.HuffmanCode
	symbolsListsArray     [common.HuffmanMaxCodeLength + 1 + common.NumCommandSymbols]uint16
	nextSymbol            [32]int
	codeLengthCodeLengths [common.CodeLengthCodes]byte
	codeLengthHisto       [16]uint16
	contextMapTable       [common.HuffmanMaxSize272]common.HuffmanCode
}

// memberStateTail holds the remaining per-member state after the command cache.
type memberStateTail struct {
	contextLookup          *[512]byte
	contextMapSlice        []byte
	distHtreeByContext     [4]byte
	trivialLiteralContext  int
	distanceContext        int
	metaBlockRemainingLen  int
	blockLengthIndex       uint32
	blockLength            [3]uint32
	numBlockTypes          [3]uint32
	blockTypeRb            [6]uint32
	distancePostfixBits    uint32
	numDirectDistanceCodes uint32
	distancePostfixMask    int
	numDistHtrees          uint32
	literalHtree           *literalTree
	literalContextTables   [64]*literalTree
	distHtreeIndex         byte
	repeatCodeLen          uint32
	prevCodeLen            uint32
	copyLength             int
	distanceCode           int
	rbRoundtrips           uint
	partialPosOut          uint
	symbol                 uint32
	repeat                 uint32
	space                  uint32
	*headerScratch
	symbolLists               common.SymbolList
	htreeIndex                int
	next                      []common.HuffmanCode
	contextIndex              uint32
	maxRunLengthPrefix        uint32
	code                      uint32
	substateMetablockHeader   int
	substateTreeGroup         int
	substateContextMap        int
	substateUncompressed      int
	substateHuffman           int
	substateDecodeUint8       int
	substate_read_blockLength int
	isLastMetablock           uint
	isUncompressed            uint
	isMetadata                uint
	shouldWrapRingbuffer      uint
	cannyRingbufferAllocation uint
	largeWindow               bool
	sizeNibbles               uint
	windowBits                uint32
	new_ringbufferSize        int
	num_literalHtrees         uint32
	dictionary                *common.Dictionary
	transforms                *common.Transforms
	trivialLiteralContexts    [8]uint32
}

// huffmanGroup tracks the pooled backing store alongside its common group view.
type huffmanGroup struct {
	common.HuffmanTreeGroup
	codesBuf *huffmanCodeBuf
}

type huffmanCodeBuf struct {
	codes []common.HuffmanCode
}

func decoderStateInit(s *Reader) bool {
	s.errorCode = 0 /* BROTLI_DECODER_NO_ERROR */

	s.br.Init()
	s.state = stateUninited
	s.largeWindow = true
	s.substateMetablockHeader = stateMetablockHeaderNone
	s.substateTreeGroup = stateTreeGroupNone
	s.substateContextMap = stateContextMapNone
	s.substateUncompressed = stateUncompressedNone
	s.substateHuffman = stateHuffmanNone
	s.substateDecodeUint8 = stateDecodeUint8None
	s.substate_read_blockLength = stateReadBlockLengthNone

	s.bufferLength = 0
	s.loopCounter = 0
	s.pos = 0
	s.rbRoundtrips = 0
	s.partialPosOut = 0

	s.ringbufferSize = 0
	s.new_ringbufferSize = 0
	s.ringbufferMask = 0

	s.sub_loopCounter = 0

	s.isLastMetablock = 0
	s.isUncompressed = 0
	s.isMetadata = 0
	s.shouldWrapRingbuffer = 0
	s.cannyRingbufferAllocation = 1

	s.windowBits = 0
	if s.maxWindowBits == 0 {
		s.maxWindowBits = common.LargeMaxWbits
	}
	s.maxDistance = 0
	s.distRb[0] = 16
	s.distRb[1] = 15
	s.distRb[2] = 11
	s.distRb[3] = 4
	s.distRbIdx = 0

	s.headerScratch = acquireHeaderScratch()
	s.symbolLists.Storage = s.symbolsListsArray[:]
	s.symbolLists.Offset = common.HuffmanMaxCodeLength + 1

	s.dictionary = common.GetDictionary()
	s.transforms = common.GetTransforms()

	return true
}

func decoderStateMetablockBegin(s *Reader) {
	s.metaBlockRemainingLen = 0
	s.blockLength[0] = 1 << 24
	s.blockLength[1] = 1 << 24
	s.blockLength[2] = 1 << 24
	s.numBlockTypes[0] = 1
	s.numBlockTypes[1] = 1
	s.numBlockTypes[2] = 1
	s.blockTypeRb[0] = 1
	s.blockTypeRb[1] = 0
	s.blockTypeRb[2] = 1
	s.blockTypeRb[3] = 0
	s.blockTypeRb[4] = 1
	s.blockTypeRb[5] = 0
	s.contextMapSlice = nil
	s.literalHtree = nil
	s.distHtreeByContext = [4]byte{}
	s.fastDistByContext = [4]*fastDistEntryTable{}
	s.distHtreeIndex = 0
	s.contextLookup = nil
}

func decoderStateCleanupAfterMetablock(s *Reader) {
}

func decoderHuffmanTreeGroupInit(
	s *Reader,
	group *huffmanGroup,
	alphabetSize uint32,
	maxSymbol uint32,
	nTrees uint32,
	codesPool *sync.Pool,
) bool {
	var max_table_size uint = uint(common.KMaxHuffmanTableSize[(alphabetSize+31)>>5])
	group.AlphabetSize = uint16(alphabetSize)
	group.MaxSymbol = uint16(maxSymbol)
	group.NumHTrees = uint16(nTrees)

	neededCodes := uint(nTrees) * max_table_size
	if cap(group.Codes) >= int(neededCodes) {
		group.Codes = group.Codes[:neededCodes]
	} else {
		buf := acquireHuffmanCodes(codesPool, int(neededCodes))
		group.codesBuf = buf
		group.Codes = buf.codes
	}

	if len(group.HTrees) > int(nTrees) {
		clear(group.HTrees[nTrees:])
	}
	if cap(group.HTrees) >= int(nTrees) {
		group.HTrees = group.HTrees[:nTrees]
	} else {
		group.HTrees = make([][]common.HuffmanCode, nTrees)
	}
	return true
}
