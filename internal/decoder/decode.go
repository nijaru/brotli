package decoder

import (
	"encoding/binary"
	"unsafe"

	"github.com/nijaru/brotli/internal/common"
)

/* Copyright 2013 Google Inc. All Rights Reserved.

   Distributed under MIT license.
   See file LICENSE for detail or copy at https://opensource.org/licenses/MIT
*/

const (
	decoderResultError           = 0
	decoderResultSuccess         = 1
	decoderResultNeedsMoreInput  = 2
	decoderResultNeedsMoreOutput = 3
)

/**
 * Error code for detailed logging / production debugging.
 *
 * See ::BrotliDecoderGetErrorCode and ::BROTLI_LAST_ERROR_CODE.
 */
const (
	decoderNoError                          = 0
	decoderSuccess                          = 1
	decoderNeedsMoreInput                   = 2
	decoderNeedsMoreOutput                  = 3
	decoderErrorFormatExuberantNibble       = -1
	decoderErrorFormatReserved              = -2
	decoderErrorFormatExuberantMetaNibble   = -3
	decoderErrorFormatSimpleHuffmanAlphabet = -4
	decoderErrorFormatSimpleHuffmanSame     = -5
	decoderErrorFormatClSpace               = -6
	decoderErrorFormatHuffmanSpace          = -7
	decoderErrorFormatContextMapRepeat      = -8
	decoderErrorFormatBlockLength1          = -9
	decoderErrorFormatBlockLength2          = -10
	decoderErrorFormatTransform             = -11
	decoderErrorFormatDictionary            = -12
	decoderErrorFormatWindowBits            = -13
	decoderErrorFormatPadding1              = -14
	decoderErrorFormatPadding2              = -15
	decoderErrorFormatDistance              = -16
	decoderErrorFormatBlockSwitch           = -17
	decoderErrorWindowBitsLimit             = -18
	decoderErrorDictionaryNotSet            = -19
	decoderErrorInvalidArguments            = -20
	decoderErrorAllocContextModes           = -21
	decoderErrorAllocTreeGroups             = -22
	decoderErrorAllocContextMap             = -25
	decoderErrorAllocBlockTypeTrees         = -30
	decoderErrorUnreachable                 = -31
)

const huffmanTableBits = 8

const huffmanTableMask = 0xFF

/*
We need the slack region for the following reasons:
  - doing up to two 16-byte copies for fast backward copying
  - inserting transformed dictionary word (5 prefix + 24 base + 8 suffix)
*/
const kRingBufferWriteAheadSlack uint32 = 42

var kCodeLengthCodeOrder = [common.CodeLengthCodes]byte{
	1,
	2,
	3,
	4,
	0,
	5,
	17,
	6,
	16,
	7,
	8,
	9,
	10,
	11,
	12,
	13,
	14,
	15,
}

/* Static prefix code for the complex code length code lengths. */
var kCodeLengthPrefixLength = [16]byte{2, 2, 2, 3, 2, 2, 2, 4, 2, 2, 2, 3, 2, 2, 2, 4}

var kCodeLengthPrefixValue = [16]byte{0, 4, 3, 2, 0, 4, 3, 1, 0, 4, 3, 2, 0, 4, 3, 5}

/* Saves error code and converts it to BrotliDecoderResult. */
func saveErrorCode(s *Reader, e int) int {
	s.errorCode = int(e)
	switch e {
	case decoderSuccess:
		return decoderResultSuccess

	case decoderNeedsMoreInput:
		return decoderResultNeedsMoreInput

	case decoderNeedsMoreOutput:
		return decoderResultNeedsMoreOutput

	default:
		return decoderResultError
	}
}

/*
Decodes WBITS by reading 1 - 7 bits, or 0x11 for "Large Window Brotli".

	Precondition: bit-reader accumulator has at least 8 bits.
*/
func decodeWindowBits(s *Reader, br *common.BitReader) int {
	var n uint32
	var largeWindow bool = s.largeWindow
	s.largeWindow = false
	br.TakeBits(1, &n)
	if n == 0 {
		s.windowBits = 16
		return decoderSuccess
	}

	br.TakeBits(3, &n)
	if n != 0 {
		s.windowBits = 17 + n
		return decoderSuccess
	}

	br.TakeBits(3, &n)
	if n == 1 {
		if largeWindow {
			br.TakeBits(1, &n)
			if n == 1 {
				return decoderErrorFormatWindowBits
			}

			s.largeWindow = true
			return decoderSuccess
		} else {
			return decoderErrorFormatWindowBits
		}
	}

	if n != 0 {
		s.windowBits = 8 + n
		return decoderSuccess
	}

	s.windowBits = 17
	return decoderSuccess
}

/* Decodes a number in the range [0..255], by reading 1 - 11 bits. */
func decodeVarLenUint8(s *Reader, br *common.BitReader, value *uint32) int {
	var bits uint32
	switch s.substateDecodeUint8 {
	case stateDecodeUint8None:
		if !br.SafeReadBits(1, &bits) {
			return decoderNeedsMoreInput
		}

		if bits == 0 {
			*value = 0
			return decoderSuccess
		}
		fallthrough

		/* Fall through. */
	case stateDecodeUint8Short:
		if !br.SafeReadBits(3, &bits) {
			s.substateDecodeUint8 = stateDecodeUint8Short
			return decoderNeedsMoreInput
		}

		if bits == 0 {
			*value = 1
			s.substateDecodeUint8 = stateDecodeUint8None
			return decoderSuccess
		}

		/* Use output value as a temporary storage. It MUST be persisted. */
		*value = bits
		fallthrough

		/* Fall through. */
	case stateDecodeUint8Long:
		if !br.SafeReadBits(*value, &bits) {
			s.substateDecodeUint8 = stateDecodeUint8Long
			return decoderNeedsMoreInput
		}

		*value = (1 << *value) + bits
		s.substateDecodeUint8 = stateDecodeUint8None
		return decoderSuccess

	default:
		return decoderErrorUnreachable
	}
}

/* Decodes a metablock length and flags by reading 2 - 31 bits. */
func decodeMetaBlockLength(s *Reader, br *common.BitReader) int {
	var bits uint32
	var i int
	for {
		switch s.substateMetablockHeader {
		case stateMetablockHeaderNone:
			if !br.SafeReadBits(1, &bits) {
				return decoderNeedsMoreInput
			}

			if bits != 0 {
				s.isLastMetablock = 1
			} else {
				s.isLastMetablock = 0
			}
			s.metaBlockRemainingLen = 0
			s.isUncompressed = 0
			s.isMetadata = 0
			if s.isLastMetablock == 0 {
				s.substateMetablockHeader = stateMetablockHeaderNibbles
				break
			}

			s.substateMetablockHeader = stateMetablockHeaderEmpty
			fallthrough

			/* Fall through. */
		case stateMetablockHeaderEmpty:
			if !br.SafeReadBits(1, &bits) {
				return decoderNeedsMoreInput
			}

			if bits != 0 {
				s.substateMetablockHeader = stateMetablockHeaderNone
				return decoderSuccess
			}

			s.substateMetablockHeader = stateMetablockHeaderNibbles
			fallthrough

			/* Fall through. */
		case stateMetablockHeaderNibbles:
			if !br.SafeReadBits(2, &bits) {
				return decoderNeedsMoreInput
			}

			s.sizeNibbles = uint(byte(bits + 4))
			s.loopCounter = 0
			if bits == 3 {
				s.isMetadata = 1
				s.substateMetablockHeader = stateMetablockHeaderReserved
				break
			}

			s.substateMetablockHeader = stateMetablockHeaderSize
			fallthrough

			/* Fall through. */
		case stateMetablockHeaderSize:
			i = s.loopCounter

			for ; i < int(s.sizeNibbles); i++ {
				if !br.SafeReadBits(4, &bits) {
					s.loopCounter = i
					return decoderNeedsMoreInput
				}

				if uint(i+1) == s.sizeNibbles && s.sizeNibbles > 4 && bits == 0 {
					return decoderErrorFormatExuberantNibble
				}

				s.metaBlockRemainingLen |= int(bits << uint(i*4))
			}

			s.substateMetablockHeader = stateMetablockHeaderUncompressed
			fallthrough

			/* Fall through. */
		case stateMetablockHeaderUncompressed:
			if s.isLastMetablock == 0 {
				if !br.SafeReadBits(1, &bits) {
					return decoderNeedsMoreInput
				}

				if bits != 0 {
					s.isUncompressed = 1
				} else {
					s.isUncompressed = 0
				}
			}

			s.metaBlockRemainingLen++
			s.substateMetablockHeader = stateMetablockHeaderNone
			return decoderSuccess

		case stateMetablockHeaderReserved:
			if !br.SafeReadBits(1, &bits) {
				return decoderNeedsMoreInput
			}

			if bits != 0 {
				return decoderErrorFormatReserved
			}

			s.substateMetablockHeader = stateMetablockHeaderBytes
			fallthrough

			/* Fall through. */
		case stateMetablockHeaderBytes:
			if !br.SafeReadBits(2, &bits) {
				return decoderNeedsMoreInput
			}

			if bits == 0 {
				s.substateMetablockHeader = stateMetablockHeaderNone
				return decoderSuccess
			}

			s.sizeNibbles = uint(byte(bits))
			s.substateMetablockHeader = stateMetablockHeaderMetadata
			fallthrough

			/* Fall through. */
		case stateMetablockHeaderMetadata:
			i = s.loopCounter

			for ; i < int(s.sizeNibbles); i++ {
				if !br.SafeReadBits(8, &bits) {
					s.loopCounter = i
					return decoderNeedsMoreInput
				}

				if uint(i+1) == s.sizeNibbles && s.sizeNibbles > 1 && bits == 0 {
					return decoderErrorFormatExuberantMetaNibble
				}

				s.metaBlockRemainingLen |= int(bits << uint(i*8))
			}

			s.metaBlockRemainingLen++
			s.substateMetablockHeader = stateMetablockHeaderNone
			return decoderSuccess

		default:
			return decoderErrorUnreachable
		}
	}
}

// lookupSymbol needs 15 valid bits. A secondary table's entry stores
// only the suffix length, so include the consumed root index.
func lookupSymbol(bits uint32, table []common.HuffmanCode) (uint16, uint32) {
	index := bits & huffmanTableMask
	entry := table[index]
	n := uint32(entry.Bits)
	if n > huffmanTableBits {
		entry = table[index+uint32(entry.Value)+((bits&((uint32(1)<<n)-1))>>huffmanTableBits)]
		n = huffmanTableBits + uint32(entry.Bits)
	}
	return entry.Value, n
}

func decodeSymbol(bits uint32, table []common.HuffmanCode, br *common.BitReader) uint32 {
	value, n := lookupSymbol(bits, table)
	br.DropBits(n)
	return uint32(value)
}

/*
Reads and decodes the next Huffman code from bit-stream.

	This method peeks 16 bits of input and drops 0 - 15 of them.
*/
func readSymbol(table []common.HuffmanCode, br *common.BitReader) uint32 {
	return decodeSymbol(br.Get16BitsUnmasked(), table, br)
}

/*
Same as DecodeSymbol, but it is known that there is less than 15 bits of

	input are currently available.
*/
func safeDecodeSymbol(table []common.HuffmanCode, br *common.BitReader, result *uint32) bool {
	var val uint32
	var available_bits uint32 = br.GetAvailableBits()
	if available_bits == 0 {
		if table[0].Bits == 0 {
			*result = uint32(table[0].Value)
			return true
		}

		return false /* No valid bits at all. */
	}

	val = uint32(br.GetBitsUnmasked())
	table = table[val&huffmanTableMask:]
	if table[0].Bits <= huffmanTableBits {
		if uint32(table[0].Bits) <= available_bits {
			br.DropBits(uint32(table[0].Bits))
			*result = uint32(table[0].Value)
			return true
		} else {
			return false /* Not enough bits for the first level. */
		}
	}

	if available_bits <= huffmanTableBits {
		return false /* Not enough bits to move to the second level. */
	}

	/* Speculatively drop HUFFMAN_TABLE_BITS. */
	val = (val & ((uint32(1) << table[0].Bits) - 1)) >> huffmanTableBits

	available_bits -= huffmanTableBits
	table = table[uint32(table[0].Value)+val:]
	if available_bits < uint32(table[0].Bits) {
		return false /* Not enough bits for the second level. */
	}

	br.DropBits(huffmanTableBits + uint32(table[0].Bits))
	*result = uint32(table[0].Value)
	return true
}

func safeReadSymbol(table []common.HuffmanCode, br *common.BitReader, result *uint32) bool {
	var val uint32
	if br.SafeGetBits(15, &val) {
		*result = decodeSymbol(val, table, br)
		return true
	}

	return safeDecodeSymbol(table, br, result)
}

func log2Floor(x uint32) uint32 {
	var result uint32 = 0
	for x != 0 {
		x >>= 1
		result++
	}

	return result
}

/*
Reads (s->symbol + 1) symbols.

	Totally 1..4 symbols are read, 1..11 bits each.
	The list of symbols MUST NOT contain duplicates.
*/
func readSimpleHuffmanSymbols(alphabet_size uint32, max_symbol uint32, s *Reader) int {
	var br *common.BitReader = &s.br
	var max_bits uint32 = log2Floor(alphabet_size - 1)
	var i uint32 = s.sub_loopCounter
	/* max_bits == 1..11; symbol == 0..3; 1..44 bits will be read. */

	var num_symbols uint32 = s.symbol
	for i <= num_symbols {
		var v uint32
		if !br.SafeReadBits(max_bits, &v) {
			s.sub_loopCounter = i
			s.substateHuffman = stateHuffmanSimpleRead
			return decoderNeedsMoreInput
		}

		if v >= max_symbol {
			return decoderErrorFormatSimpleHuffmanAlphabet
		}

		s.symbolsListsArray[i] = uint16(v)
		i++
	}

	for i = 0; i < num_symbols; i++ {
		var k uint32 = i + 1
		for ; k <= num_symbols; k++ {
			if s.symbolsListsArray[i] == s.symbolsListsArray[k] {
				return decoderErrorFormatSimpleHuffmanSame
			}
		}
	}

	return decoderSuccess
}

/*
Process single decoded symbol code length:

	A) reset the repeat variable
	B) remember code length (if it is not 0)
	C) extend corresponding index-chain
	D) reduce the Huffman space
	E) update the histogram
*/
func processSingleCodeLength(
	code_len uint32,
	symbol *uint32,
	repeat *uint32,
	space *uint32,
	prevCodeLen *uint32,
	symbolLists common.SymbolList,
	codeLengthHisto []uint16,
	nextSymbol []int,
) {
	*repeat = 0
	if code_len != 0 { /* code_len == 1..15 */
		symbolLists.Put(nextSymbol[code_len], uint16(*symbol))
		nextSymbol[code_len] = int(*symbol)
		*prevCodeLen = code_len
		*space -= 32768 >> code_len
		codeLengthHisto[code_len]++
	}

	(*symbol)++
}

/*
Process repeated symbol code length.

	 A) Check if it is the extension of previous repeat sequence; if the decoded
	    value is not BROTLI_REPEAT_PREVIOUS_CODE_LENGTH, then it is a new
	    symbol-skip
	 B) Update repeat variable
	 C) Check if operation is feasible (fits alphabet)
	 D) For each symbol do the same operations as in ProcessSingleCodeLength

	PRECONDITION: code_len == BROTLI_REPEAT_PREVIOUS_CODE_LENGTH or
	              code_len == BROTLI_REPEAT_ZERO_CODE_LENGTH
*/
func processRepeatedCodeLength(
	code_len uint32,
	repeat_delta uint32,
	alphabet_size uint32,
	symbol *uint32,
	repeat *uint32,
	space *uint32,
	prevCodeLen *uint32,
	repeatCodeLen *uint32,
	symbolLists common.SymbolList,
	codeLengthHisto []uint16,
	nextSymbol []int,
) {
	var old_repeat uint32 /* for BROTLI_REPEAT_ZERO_CODE_LENGTH */ /* for BROTLI_REPEAT_ZERO_CODE_LENGTH */
	var extra_bits uint32 = 3
	var new_len uint32 = 0
	if code_len == common.RepeatPreviousCodeLength {
		new_len = *prevCodeLen
		extra_bits = 2
	}

	if *repeatCodeLen != new_len {
		*repeat = 0
		*repeatCodeLen = new_len
	}

	old_repeat = *repeat
	if *repeat > 0 {
		*repeat -= 2
		*repeat <<= extra_bits
	}

	*repeat += repeat_delta + 3
	repeat_delta = *repeat - old_repeat
	if *symbol+repeat_delta > alphabet_size {
		*symbol = alphabet_size
		*space = 0xFFFFF
		return
	}

	if *repeatCodeLen != 0 {
		var last uint = uint(*symbol + repeat_delta)
		var next int = nextSymbol[*repeatCodeLen]
		for {
			symbolLists.Put(next, uint16(*symbol))
			next = int(*symbol)
			(*symbol)++
			if (*symbol) == uint32(last) {
				break
			}
		}

		nextSymbol[*repeatCodeLen] = next
		*space -= repeat_delta << (15 - *repeatCodeLen)
		codeLengthHisto[*repeatCodeLen] = uint16(
			uint32(codeLengthHisto[*repeatCodeLen]) + repeat_delta,
		)
	} else {
		*symbol += repeat_delta
	}
}

/* Reads and decodes symbol codelengths. */
func readSymbolCodeLengths(alphabet_size uint32, s *Reader) int {
	var br *common.BitReader = &s.br
	var symbol uint32 = s.symbol
	var repeat uint32 = s.repeat
	var space uint32 = s.space
	var prevCodeLen uint32 = s.prevCodeLen
	var repeatCodeLen uint32 = s.repeatCodeLen
	var symbolLists common.SymbolList = s.symbolLists
	var codeLengthHisto []uint16 = s.codeLengthHisto[:]
	var nextSymbol []int = s.nextSymbol[:]
	if !br.Warmup() {
		return decoderNeedsMoreInput
	}
	var p []common.HuffmanCode
	for symbol < alphabet_size && space > 0 {
		p = s.table[:]
		var code_len uint32
		if !br.CheckInputAmount(common.ShortFillBitWindowRead) {
			s.symbol = symbol
			s.repeat = repeat
			s.prevCodeLen = prevCodeLen
			s.repeatCodeLen = repeatCodeLen
			s.space = space
			return decoderResultNeedsMoreInput
		}

		br.FillBitWindow16()
		p = p[br.GetBitsUnmasked()&uint64(common.BitMask(common.HuffmanMaxCodeLengthCodeLength)):]
		br.DropBits(uint32(p[0].Bits)) /* Use 1..5 bits. */
		code_len = uint32(p[0].Value)  /* code_len == 0..17 */
		if code_len < common.RepeatPreviousCodeLength {
			processSingleCodeLength(
				code_len,
				&symbol,
				&repeat,
				&space,
				&prevCodeLen,
				symbolLists,
				codeLengthHisto,
				nextSymbol,
			) /* code_len == 16..17, extra_bits == 2..3 */
		} else {
			var extra_bits uint32
			if code_len == common.RepeatPreviousCodeLength {
				extra_bits = 2
			} else {
				extra_bits = 3
			}
			var repeat_delta uint32 = uint32(br.GetBitsUnmasked()) & common.BitMask(extra_bits)
			br.DropBits(extra_bits)
			processRepeatedCodeLength(code_len, repeat_delta, alphabet_size, &symbol, &repeat, &space, &prevCodeLen, &repeatCodeLen, symbolLists, codeLengthHisto, nextSymbol)
		}
	}

	s.space = space
	return decoderSuccess
}

func safeReadSymbolCodeLengths(alphabet_size uint32, s *Reader) int {
	var br *common.BitReader = &s.br
	var get_byte bool = false
	var p []common.HuffmanCode
	for s.symbol < alphabet_size && s.space > 0 {
		p = s.table[:]
		var code_len uint32
		var available_bits uint32
		var bits uint32 = 0
		if get_byte && !br.PullByte() {
			return decoderNeedsMoreInput
		}
		get_byte = false
		available_bits = br.GetAvailableBits()
		if available_bits != 0 {
			bits = uint32(br.GetBitsUnmasked())
		}

		p = p[bits&common.BitMask(common.HuffmanMaxCodeLengthCodeLength):]
		if uint32(p[0].Bits) > available_bits {
			get_byte = true
			continue
		}

		code_len = uint32(p[0].Value) /* code_len == 0..17 */
		if code_len < common.RepeatPreviousCodeLength {
			br.DropBits(uint32(p[0].Bits))
			processSingleCodeLength(
				code_len,
				&s.symbol,
				&s.repeat,
				&s.space,
				&s.prevCodeLen,
				s.symbolLists,
				s.codeLengthHisto[:],
				s.nextSymbol[:],
			) /* code_len == 16..17, extra_bits == 2..3 */
		} else {
			var extra_bits uint32 = code_len - 14
			var repeat_delta uint32 = (bits >> p[0].Bits) & common.BitMask(extra_bits)
			if available_bits < uint32(p[0].Bits)+extra_bits {
				get_byte = true
				continue
			}

			br.DropBits(uint32(p[0].Bits) + extra_bits)
			processRepeatedCodeLength(code_len, repeat_delta, alphabet_size, &s.symbol, &s.repeat, &s.space, &s.prevCodeLen, &s.repeatCodeLen, s.symbolLists, s.codeLengthHisto[:], s.nextSymbol[:])
		}
	}

	return decoderSuccess
}

/*
Reads and decodes 15..18 codes using static prefix code.

	Each code is 2..4 bits long. In total 30..72 bits are used.
*/
func readCodeLengthCodeLengths(s *Reader) int {
	var br *common.BitReader = &s.br
	var num_codes uint32 = s.repeat
	var space uint32 = s.space
	var i uint32 = s.sub_loopCounter
	for ; i < common.CodeLengthCodes; i++ {
		var code_len_idx byte = kCodeLengthCodeOrder[i]
		var ix uint32
		var v uint32
		if !br.SafeGetBits(4, &ix) {
			var available_bits uint32 = br.GetAvailableBits()
			if available_bits != 0 {
				ix = uint32(br.GetBitsUnmasked() & 0xF)
			} else {
				ix = 0
			}

			if uint32(kCodeLengthPrefixLength[ix]) > available_bits {
				s.sub_loopCounter = i
				s.repeat = num_codes
				s.space = space
				s.substateHuffman = stateHuffmanComplex
				return decoderNeedsMoreInput
			}
		}

		v = uint32(kCodeLengthPrefixValue[ix])
		br.DropBits(uint32(kCodeLengthPrefixLength[ix]))
		s.codeLengthCodeLengths[code_len_idx] = byte(v)
		if v != 0 {
			space = space - (32 >> v)
			num_codes++
			s.codeLengthHisto[v]++
			if space-1 >= 32 {
				/* space is 0 or wrapped around. */
				break
			}
		}
	}

	if num_codes != 1 && space != 0 {
		return decoderErrorFormatClSpace
	}

	return decoderSuccess
}

/*
Decodes the Huffman tables.

	There are 2 scenarios:
	 A) Huffman code contains only few symbols (1..4). Those symbols are read
	    directly; their code lengths are defined by the number of symbols.
	    For this scenario 4 - 49 bits will be read.

	 B) 2-phase decoding:
	 B.1) Small Huffman table is decoded; it is specified with code lengths
	      encoded with predefined entropy code. 32 - 74 bits are used.
	 B.2) Decoded table is used to decode code lengths of symbols in resulting
	      Huffman table. In worst case 3520 bits are read.
*/
func readHuffmanCode(
	alphabet_size uint32,
	max_symbol uint32,
	table []common.HuffmanCode,
	opt_table_size *uint32,
	s *Reader,
) int {
	var br *common.BitReader = &s.br

	/* Unnecessary masking, but might be good for safety. */
	alphabet_size &= 0x7FF

	/* State machine. */
	for {
		switch s.substateHuffman {
		case stateHuffmanNone:
			if !br.SafeReadBits(2, &s.sub_loopCounter) {
				return decoderNeedsMoreInput
			}

			/* The value is used as follows:
			   1 for simple code;
			   0 for no skipping, 2 skips 2 code lengths, 3 skips 3 code lengths */
			if s.sub_loopCounter != 1 {
				s.space = 32
				s.repeat = 0 /* num_codes */
				clear(s.codeLengthHisto[:])
				clear(s.codeLengthCodeLengths[:])

				s.substateHuffman = stateHuffmanComplex
				continue
			}
			fallthrough

			/* Read symbols, codes & code lengths directly. */
		case stateHuffmanSimpleSize:
			if !br.SafeReadBits(2, &s.symbol) { /* num_symbols */
				s.substateHuffman = stateHuffmanSimpleSize
				return decoderNeedsMoreInput
			}

			s.sub_loopCounter = 0
			fallthrough

		case stateHuffmanSimpleRead:
			{
				var result int = readSimpleHuffmanSymbols(alphabet_size, max_symbol, s)
				if result != decoderSuccess {
					return result
				}
			}
			fallthrough

		case stateHuffmanSimpleBuild:
			var table_size uint32
			if s.symbol == 3 {
				var bits uint32
				if !br.SafeReadBits(1, &bits) {
					s.substateHuffman = stateHuffmanSimpleBuild
					return decoderNeedsMoreInput
				}

				s.symbol += bits
			}

			table_size = common.BuildSimpleHuffmanTable(
				table,
				huffmanTableBits,
				s.symbolsListsArray[:],
				s.symbol,
			)
			if opt_table_size != nil {
				*opt_table_size = table_size
			}

			s.substateHuffman = stateHuffmanNone
			return decoderSuccess

			/* Decode Huffman-coded code lengths. */
		case stateHuffmanComplex:
			{
				var i uint32
				var result int = readCodeLengthCodeLengths(s)
				if result != decoderSuccess {
					return result
				}

				common.BuildCodeLengthsHuffmanTable(
					s.table[:],
					s.codeLengthCodeLengths[:],
					s.codeLengthHisto[:],
				)
				clear(s.codeLengthHisto[:])

				for i = 0; i <= common.HuffmanMaxCodeLength; i++ {
					s.nextSymbol[i] = int(i) - (common.HuffmanMaxCodeLength + 1)
					s.symbolLists.Put(s.nextSymbol[i], 0xFFFF)
				}

				s.symbol = 0
				s.prevCodeLen = common.InitialRepeatedCodeLength
				s.repeat = 0
				s.repeatCodeLen = 0
				s.space = 32768
				s.substateHuffman = stateHuffmanLengthSymbols
			}
			fallthrough

		case stateHuffmanLengthSymbols:
			var table_size uint32
			var result int = readSymbolCodeLengths(max_symbol, s)
			if result == decoderNeedsMoreInput {
				result = safeReadSymbolCodeLengths(max_symbol, s)
			}

			if result != decoderSuccess {
				return result
			}

			if s.space != 0 {
				return decoderErrorFormatHuffmanSpace
			}

			table_size = common.BuildHuffmanTable(
				table,
				huffmanTableBits,
				s.symbolLists,
				s.codeLengthHisto[:],
			)
			if opt_table_size != nil {
				*opt_table_size = table_size
			}

			s.substateHuffman = stateHuffmanNone
			return decoderSuccess

		default:
			return decoderErrorUnreachable
		}
	}
}

/* Decodes a block length by reading 3..39 bits. */
func readBlockLength(table []common.HuffmanCode, br *common.BitReader) uint32 {
	var code uint32
	var nbits uint32
	code = readSymbol(table, br)
	nbits = common.BlockLengthPrefixCode[code].Nbits /* nbits == 2..24 */
	return common.BlockLengthPrefixCode[code].Offset + br.ReadBits(nbits)
}

/*
WARNING: if state is not BROTLI_STATE_READ_BLOCK_LENGTH_NONE, then

	reading can't be continued with ReadBlockLength.
*/
func safeReadBlockLength(
	s *Reader,
	result *uint32,
	table []common.HuffmanCode,
	br *common.BitReader,
) bool {
	var index uint32
	if s.substate_read_blockLength == stateReadBlockLengthNone {
		if !safeReadSymbol(table, br, &index) {
			return false
		}
	} else {
		index = s.blockLengthIndex
	}
	{
		var bits uint32 /* nbits == 2..24 */
		var nbits uint32 = common.BlockLengthPrefixCode[index].Nbits
		if !br.SafeReadBits(nbits, &bits) {
			s.blockLengthIndex = index
			s.substate_read_blockLength = stateReadBlockLengthSuffix
			return false
		}

		*result = common.BlockLengthPrefixCode[index].Offset + bits
		s.substate_read_blockLength = stateReadBlockLengthNone
		return true
	}
}

/*
Transform:

 1. initialize list L with values 0, 1,... 255

 2. For each input element X:
    2.1) let Y = L[X]
    2.2) remove X-th element from L
    2.3) prepend Y to L
    2.4) append Y to output

    In most cases max(Y) <= 7, so most of L remains intact.
    To reduce the cost of initialization, we reuse L, remember the upper bound
    of Y values, and reinitialize only first elements in L.

    Most of input values are 0 and 1. To reduce number of branches, we replace
    inner for loop with do-while.
*/
func inverseMoveToFrontTransform(v []byte, v_len uint32, state *Reader) {
	var mtf [256]byte
	var i int
	for i = 1; i < 256; i++ {
		mtf[i] = byte(i)
	}
	var mtf_1 byte

	/* Transform the input. */
	for i = 0; uint32(i) < v_len; i++ {
		var index int = int(v[i])
		var value byte = mtf[index]
		v[i] = value
		mtf_1 = value
		for index >= 1 {
			index--
			mtf[index+1] = mtf[index]
		}

		mtf[0] = mtf_1
	}
}

/* Decodes a series of Huffman table using Readbitstream.HuffmanCode function. */
func HuffmanTreeGroupDecode(group *common.HuffmanTreeGroup, s *Reader) int {
	if s.substateTreeGroup != stateTreeGroupLoop {
		s.next = group.Codes
		s.htreeIndex = 0
		s.substateTreeGroup = stateTreeGroupLoop
	}

	for s.htreeIndex < int(group.NumHTrees) {
		var table_size uint32
		var result int = readHuffmanCode(uint32(group.AlphabetSize), uint32(group.MaxSymbol), s.next, &table_size, s)
		if result != decoderSuccess {
			return result
		}
		group.HTrees[s.htreeIndex] = s.next
		s.next = s.next[table_size:]
		s.htreeIndex++
	}

	s.substateTreeGroup = stateTreeGroupNone
	return decoderSuccess
}

/*
Decodes a context map.

	Decoding is done in 4 phases:
	 1) Read auxiliary information (6..16 bits) and allocate memory.
	    In case of trivial context map, decoding is finished at this phase.
	 2) Decode Huffman table using Readbitstream.HuffmanCode function.
	    This table will be used for reading context map items.
	 3) Read context map items; "0" values could be run-length encoded.
	 4) Optionally, apply InverseMoveToFront transform to the resulting map.
*/
func decodeContextMap(
	contextMap_size uint32,
	num_htrees *uint32,
	contextMap_arg *[]byte,
	s *Reader,
) int {
	var br *common.BitReader = &s.br
	var result int = decoderSuccess

	switch int(s.substateContextMap) {
	case stateContextMapNone:
		result = decodeVarLenUint8(s, br, num_htrees)
		if result != decoderSuccess {
			return result
		}

		(*num_htrees)++
		s.contextIndex = 0
		neededSize := uint(contextMap_size)
		if cap(*contextMap_arg) >= int(neededSize) {
			*contextMap_arg = (*contextMap_arg)[:neededSize]
		} else {
			*contextMap_arg = make([]byte, neededSize)
		}

		if *num_htrees <= 1 {
			clear((*contextMap_arg)[:contextMap_size])
			return decoderSuccess
		}

		s.substateContextMap = stateContextMapReadPrefix
		fallthrough
	/* Fall through. */
	case stateContextMapReadPrefix:
		{
			var bits uint32

			/* In next stage Readbitstream.HuffmanCode uses at least 4 bits, so it is safe
			   to peek 4 bits ahead. */
			if !br.SafeGetBits(5, &bits) {
				return decoderNeedsMoreInput
			}

			if bits&1 != 0 { /* Use RLE for zeros. */
				s.maxRunLengthPrefix = (bits >> 1) + 1
				br.DropBits(5)
			} else {
				s.maxRunLengthPrefix = 0
				br.DropBits(1)
			}

			s.substateContextMap = stateContextMapHuffman
		}
		fallthrough

		/* Fall through. */
	case stateContextMapHuffman:
		{
			var alphabet_size uint32 = *num_htrees + s.maxRunLengthPrefix
			result = readHuffmanCode(alphabet_size, alphabet_size, s.contextMapTable[:], nil, s)
			if result != decoderSuccess {
				return result
			}
			s.code = 0xFFFF
			s.substateContextMap = stateContextMapDecode
		}
		fallthrough

		/* Fall through. */
	case stateContextMapDecode:
		{
			var contextIndex uint32 = s.contextIndex
			var maxRunLengthPrefix uint32 = s.maxRunLengthPrefix
			var contextMap []byte = *contextMap_arg
			var code uint32 = s.code
			var skip_preamble bool = (code != 0xFFFF)
			for contextIndex < contextMap_size || skip_preamble {
				if !skip_preamble {
					if !safeReadSymbol(s.contextMapTable[:], br, &code) {
						s.code = 0xFFFF
						s.contextIndex = contextIndex
						return decoderNeedsMoreInput
					}

					if code == 0 {
						contextMap[contextIndex] = 0
						contextIndex++
						continue
					}

					if code > maxRunLengthPrefix {
						contextMap[contextIndex] = byte(code - maxRunLengthPrefix)
						contextIndex++
						continue
					}
				} else {
					skip_preamble = false
				}

				/* RLE sub-stage. */
				{
					var reps uint32
					if !br.SafeReadBits(code, &reps) {
						s.code = code
						s.contextIndex = contextIndex
						return decoderNeedsMoreInput
					}

					reps += 1 << code
					if contextIndex+reps > contextMap_size {
						return decoderErrorFormatContextMapRepeat
					}

					for {
						contextMap[contextIndex] = 0
						contextIndex++
						reps--
						if reps == 0 {
							break
						}
					}
				}
			}
		}
		fallthrough

	case stateContextMapTransform:
		var bits uint32
		if !br.SafeReadBits(1, &bits) {
			s.substateContextMap = stateContextMapTransform
			return decoderNeedsMoreInput
		}

		if bits != 0 {
			inverseMoveToFrontTransform(*contextMap_arg, contextMap_size, s)
		}

		s.substateContextMap = stateContextMapNone
		return decoderSuccess

	default:
		return decoderErrorUnreachable
	}
}

/*
Decodes a command or literal and updates block type ring-buffer.

	Reads 3..54 bits.
*/
func decodeBlockTypeAndLength(safe int, s *Reader, tree_type int) int {
	var max_block_type uint32 = s.numBlockTypes[tree_type]
	if max_block_type <= 1 {
		/* A block switch is impossible when the stream declares one type.
		   Report a format error instead of the ambiguous "needs more input". */
		return decoderErrorFormatBlockSwitch
	}

	type_tree := s.blockTypeTrees[tree_type*common.HuffmanMaxSize258:]
	len_tree := s.blockLenTrees[tree_type*common.HuffmanMaxSize26:]
	var br *common.BitReader = &s.br
	var ringbuffer []uint32 = s.blockTypeRb[tree_type*2:]
	var block_type uint32

	/* Read 0..15 + 3..39 bits. */
	if safe == 0 {
		block_type = readSymbol(type_tree, br)
		s.blockLength[tree_type] = readBlockLength(len_tree, br)
	} else {
		var memento common.BitReaderState
		br.SaveState(&memento)
		if !safeReadSymbol(type_tree, br, &block_type) {
			return decoderNeedsMoreInput
		}
		if !safeReadBlockLength(s, &s.blockLength[tree_type], len_tree, br) {
			s.substate_read_blockLength = stateReadBlockLengthNone
			br.RestoreState(&memento)
			return decoderNeedsMoreInput
		}
	}

	if block_type == 1 {
		block_type = ringbuffer[1] + 1
	} else if block_type == 0 {
		block_type = ringbuffer[0]
	} else {
		block_type -= 2
	}

	if block_type >= max_block_type {
		block_type -= max_block_type
	}

	ringbuffer[0] = ringbuffer[1]
	ringbuffer[1] = block_type
	return decoderSuccess
}

func detectTrivialLiteralBlockTypes(s *Reader) {
	clear(s.trivialLiteralContexts[:])
	var i uint
	for i = 0; uint32(i) < s.numBlockTypes[0]; i++ {
		var offset uint = i << common.LiteralContextBits
		var error uint = 0
		var sample uint = uint(s.contextMap[offset])
		var j uint
		for j = 0; j < 1<<common.LiteralContextBits; {
			var k int
			for k = 0; k < 4; k++ {
				error |= uint(s.contextMap[offset+j]) ^ sample
				j++
			}
		}

		if error == 0 {
			s.trivialLiteralContexts[i>>5] |= 1 << (i & 31)
		}
	}
}

func (s *Reader) setDistanceContextMap(m []byte) {
	for i := range s.distHtreeByContext {
		if i < len(m) {
			s.distHtreeByContext[i] = m[i]
		} else {
			s.distHtreeByContext[i] = 0
		}
	}
	s.updateFastDistContexts()
}

// Each tree starts in the unused tail of its group's allocation. The
// group reserves the maximum size per tree, including the final one.
type literalTree [common.MaxLiteralTableSize]common.HuffmanCode

func prepareLiteralDecoding(s *Reader) {
	var context_mode byte
	var trivial uint
	var block_type uint32 = s.blockTypeRb[1]
	var context_offset uint32 = block_type << common.LiteralContextBits
	s.contextMapSlice = s.contextMap[context_offset:]
	trivial = uint(s.trivialLiteralContexts[block_type>>5])
	s.trivialLiteralContext = int((trivial >> (block_type & 31)) & 1)
	s.literalHtree = (*literalTree)(s.literalHGroup.HTrees[s.contextMapSlice[0]])
	if s.trivialLiteralContext == 0 {
		htrees := s.literalHGroup.HTrees
		for i := range s.literalContextTables {
			s.literalContextTables[i] = (*literalTree)(htrees[s.contextMapSlice[i]])
		}
	}
	context_mode = s.contextModes[block_type] & 3
	s.contextLookup = (*[512]byte)(common.GetContextLUT(int(context_mode)))
}

// A block switch replaces the active table for just one alphabet.
func (s *Reader) switchBlock(safe, alphabet int) int {
	if result := decodeBlockTypeAndLength(safe, s, alphabet); result != decoderSuccess {
		return result
	}
	switch alphabet {
	case 0:
		prepareLiteralDecoding(s)
	case 1:
		s.setCommandTree(s.insertCopyHGroup.HTrees[s.blockTypeRb[3]])
	case 2:
		s.setDistanceContextMap(s.distContextMap[s.blockTypeRb[5]<<common.DistanceContextBits:])
		s.distHtreeIndex = s.distHtreeByContext[s.distanceContext&3]
	}
	return decoderSuccess
}

func unwrittenBytes(s *Reader, wrap bool) uint {
	var pos uint
	if wrap && s.pos > s.ringbufferSize {
		pos = uint(s.ringbufferSize)
	} else {
		pos = uint(s.pos)
	}
	var partial_pos_rb uint = (s.rbRoundtrips * uint(s.ringbufferSize)) + pos
	return partial_pos_rb - s.partialPosOut
}

/*
Dumps output.

	Returns BROTLI_DECODER_NEEDS_MORE_OUTPUT only if there is more output to push
	and either ring-buffer is as big as window size, or |force| is true.
*/
// A streaming call starts with p[:0] and limit len(p), so append can
// never allocate. Block decoding keeps one output across all members.
type output struct {
	dst    []byte
	limit  int
	block  bool
	direct bool
}

// Overlapping input must be consumed before the destination is written.
// Compare addresses only; no pointer is reconstructed from an integer.
func overlaps(a, b []byte) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	x := uintptr(unsafe.Pointer(unsafe.SliceData(a)))
	y := uintptr(unsafe.Pointer(unsafe.SliceData(b)))
	return x-y < uintptr(len(b)) || y-x < uintptr(len(a))
}

// A single final compressed block that fits its window needs no ring.
// Limit history to the declared output, even if dst has spare capacity.
func (out *output) prepareHistory(s *Reader) {
	n := s.metaBlockRemainingLen
	if !out.block || s.isLastMetablock == 0 || s.ringbufferSize != 0 || len(out.dst) != 0 ||
		n > out.limit || n >= 1<<s.windowBits || (n < 32<<10 && n > cap(out.dst)) {
		ensureRingBuffer(s)
		return
	}
	if n > cap(out.dst) {
		out.dst = make([]byte, 0, n)
	} else if overlaps(out.dst[:n], s.in) {
		ensureRingBuffer(s)
		return
	}
	s.ringbuffer = out.dst[:n:n]
	s.ringbufferSize = n
	out.direct = true
}

func writeRingBuffer(s *Reader, out *output, force bool) int {
	if s.metaBlockRemainingLen < 0 {
		return decoderErrorFormatBlockLength1
	}
	if out.direct {
		out.dst = out.dst[:s.pos]
		return decoderSuccess
	}
	start := s.ringbuffer[s.partialPosOut&uint(s.ringbufferMask):]
	pending := unwrittenBytes(s, true)
	n := min(pending, uint(out.limit-len(out.dst)))
	out.dst = append(out.dst, start[:n]...)
	s.partialPosOut += n

	if n < pending {
		if s.ringbufferSize == 1<<s.windowBits || force {
			return decoderNeedsMoreOutput
		} else {
			return decoderSuccess
		}
	}

	/* Wrap ring buffer only if it has reached its maximal size. */
	if s.ringbufferSize == 1<<s.windowBits && s.pos >= s.ringbufferSize {
		s.pos -= s.ringbufferSize
		s.rbRoundtrips++
		if uint(s.pos) != 0 {
			s.shouldWrapRingbuffer = 1
		} else {
			s.shouldWrapRingbuffer = 0
		}
	}

	return decoderSuccess
}

func wrapRingBuffer(s *Reader) {
	if s.shouldWrapRingbuffer != 0 {
		copy(s.ringbuffer, s.ringbufferEnd[:uint(s.pos)])
		s.shouldWrapRingbuffer = 0
	}
}

// Grow the reusable ring, preserving the history of this member.
func ensureRingBuffer(s *Reader) {
	if s.ringbufferSize == s.new_ringbufferSize {
		return
	}
	spaceNeeded := int(s.new_ringbufferSize) + int(kRingBufferWriteAheadSlack)
	if cap(s.ringbuffer) >= spaceNeeded {
		s.ringbuffer = s.ringbuffer[:spaceNeeded]
	} else {
		var next []byte
		var pooled *pooledRingBuffer
		if v := ringBufferPool.Get(); v != nil {
			p := v.(*pooledRingBuffer)
			if cap(p.buf) >= spaceNeeded {
				next = p.buf[:spaceNeeded]
				pooled = p
			}
		}
		if next == nil {
			next = make([]byte, spaceNeeded)
			pooled = &pooledRingBuffer{buf: next}
		}
		copy(next, s.ringbuffer[:s.pos])
		if old := s.ringBufferPooled; old != nil && poolableRingBuffer(cap(s.ringbuffer)) {
			old.buf = s.ringbuffer[:cap(s.ringbuffer)]
			ringBufferPool.Put(old)
		}
		s.ringbuffer = next
		s.ringBufferPooled = pooled
	}

	s.ringbufferSize = s.new_ringbufferSize
	s.ringbufferMask = s.new_ringbufferSize - 1
	s.ringbufferEnd = s.ringbuffer[s.ringbufferSize:]
}

func copyUncompressedBlockToOutput(out *output, s *Reader) int {
	// A byte-aligned uncompressed block immediately followed by ISLAST,
	// ISLASTEMPTY and zero padding needs no history. Leave the marker for
	// the normal header parser, which also handles concatenated members.
	br := &s.br
	n := s.metaBlockRemainingLen
	if s.ringbufferSize == 0 && br.GetAvailableBits() == 0 &&
		n <= out.limit-len(out.dst) && br.CheckInputAmount(uint(n+1)) {
		payload := br.Input[br.BytePos:]
		if payload[n] == 0x03 {
			out.dst = append(out.dst, payload[:n]...)
			br.BytePos += uint(n)
			s.metaBlockRemainingLen = 0
			return decoderSuccess
		}
	}
	ensureRingBuffer(s)

	/* State machine */
	for {
		switch s.substateUncompressed {
		case stateUncompressedNone:
			{
				var nbytes int = int(s.br.GetRemainingBytes())
				if nbytes > s.metaBlockRemainingLen {
					nbytes = s.metaBlockRemainingLen
				}

				if s.pos+nbytes > s.ringbufferSize {
					nbytes = s.ringbufferSize - s.pos
				}

				/* Copy remaining bytes from s->br.buf_ to ring-buffer. */
				s.br.CopyBytes(s.ringbuffer[s.pos:], uint(nbytes))

				s.pos += nbytes
				s.metaBlockRemainingLen -= nbytes
				if s.pos < 1<<s.windowBits {
					if s.metaBlockRemainingLen == 0 {
						return decoderSuccess
					}

					return decoderNeedsMoreInput
				}

				s.substateUncompressed = stateUncompressedWrite
			}
			fallthrough

		case stateUncompressedWrite:
			{
				result := writeRingBuffer(s, out, false)
				if result != decoderSuccess {
					return result
				}

				if s.ringbufferSize == 1<<s.windowBits {
					s.maxDistance = s.maxBackwardDistance
				}

				s.substateUncompressed = stateUncompressedNone
				break
			}
		}
	}
}

/*
Calculates the smallest feasible ring buffer.

	If we know the data size is small, do not allocate more ring buffer
	size than needed to reduce memory usage.

	When this method is called, metablock size and flags MUST be decoded.
*/
func calculateRingBufferSize(s *Reader) {
	var window_size int = 1 << s.windowBits
	var new_ringbufferSize int = window_size
	var min_size int
	/* We need at least 2 bytes of ring buffer size to get the last two
	   bytes for context from there */
	if s.ringbufferSize != 0 {
		min_size = s.ringbufferSize
	} else {
		min_size = 1024
	}
	var output_size int

	/* If maximum is already reached, no further extension is retired. */
	if s.ringbufferSize == window_size {
		return
	}

	/* Metadata blocks does not touch ring buffer. */
	if s.isMetadata != 0 {
		return
	}

	if s.ringbuffer == nil {
		output_size = 0
	} else {
		output_size = s.pos
	}

	output_size += s.metaBlockRemainingLen
	if min_size < output_size {
		min_size = output_size
	}

	if !(s.cannyRingbufferAllocation == 0) {
		/* Reduce ring buffer size to save memory when server is unscrupulous.
		   In worst case memory usage might be 1.5x bigger for a short period of
		   ring buffer reallocation. */
		for new_ringbufferSize>>1 >= min_size {
			new_ringbufferSize >>= 1
		}
	}

	s.new_ringbufferSize = new_ringbufferSize
}

/* Reads 1..256 2-bit context modes. */
func readContextModes(s *Reader) int {
	var br *common.BitReader = &s.br
	var i int = s.loopCounter

	for i < int(s.numBlockTypes[0]) {
		var bits uint32
		if !br.SafeReadBits(2, &bits) {
			s.loopCounter = i
			return decoderNeedsMoreInput
		}

		s.contextModes[i] = byte(bits)
		i++
	}

	return decoderSuccess
}

func takeDistanceFromRingBuffer(s *Reader) {
	if s.distanceCode == 0 {
		s.distRbIdx--
		s.distanceCode = s.distRb[s.distRbIdx&3]

		/* Compensate double distance-ring-buffer roll for dictionary items. */
		s.distanceContext = 1
	} else {
		var distanceCode int = s.distanceCode << 1
		const kDistanceShortCodeIndexOffset uint32 = 0xAAAFFF1B
		const kDistanceShortCodeValueOffset uint32 = 0xFA5FA500
		var v int = (s.distRbIdx + int(kDistanceShortCodeIndexOffset>>uint(distanceCode))) & 0x3
		/* kDistanceShortCodeIndexOffset has 2-bit values from LSB:
		   3, 2, 1, 0, 3, 3, 3, 3, 3, 3, 2, 2, 2, 2, 2, 2 */

		/* kDistanceShortCodeValueOffset has 2-bit values from LSB:
		   -0, 0,-0, 0,-1, 1,-2, 2,-3, 3,-1, 1,-2, 2,-3, 3 */
		s.distanceCode = s.distRb[v]

		v = int(kDistanceShortCodeValueOffset>>uint(distanceCode)) & 0x3
		if distanceCode&0x3 != 0 {
			s.distanceCode += v
		} else {
			s.distanceCode -= v
			if s.distanceCode <= 0 {
				/* A huge distance will cause a () soon.
				   This is a little faster than failing here. */
				s.distanceCode = 0x7FFFFFFF
			}
		}
	}
}

func safeReadBitsMaybeZero(br *common.BitReader, n_bits uint32, val *uint32) bool {
	if n_bits != 0 {
		return br.SafeReadBits(n_bits, val)
	} else {
		*val = 0
		return true
	}
}

// Direct and short distances need no extra bits. All other codes
// represent a base plus a variable-width offset with fixed low bits.
func (s *Reader) distancePrefix(code int) (int, uint32) {
	direct := int(s.numDirectDistanceCodes)
	if code < direct {
		return code - common.NumDistanceShortCodes + 1, 0
	}
	delta := code - direct
	group := delta >> s.distancePostfixBits
	n := uint32(group>>1) + 1
	base := ((2 + (group & 1)) << n) - 4
	return direct - common.NumDistanceShortCodes + 1 + (base << s.distancePostfixBits) + (delta & s.distancePostfixMask), n
}

func readDistance(s *Reader, br *common.BitReader) {
	bits := br.Get16BitsUnmasked()
	symbol, depth := lookupSymbol(bits, s.distanceHGroup.HTrees[s.distHtreeIndex])
	br.DropBits(uint32(depth))
	s.blockLength[2]--
	s.distanceContext = 0
	if symbol < common.NumDistanceShortCodes {
		s.distanceCode = int(symbol)
		takeDistanceFromRingBuffer(s)
		return
	}
	base, n := s.distancePrefix(int(symbol))
	rest := bits >> depth
	if n <= 17 {
		br.DropBits(n)
		rest &= common.BitMask(n)
	} else {
		rest = br.ReadBits(n)
	}
	s.distanceCode = base + (int(rest) << s.distancePostfixBits)
}

func safeReadDistance(s *Reader, br *common.BitReader) bool {
	var saved common.BitReaderState
	br.SaveState(&saved)
	var code, bits uint32
	if !safeReadSymbol(s.distanceHGroup.HTrees[s.distHtreeIndex], br, &code) {
		return false
	}
	if code < common.NumDistanceShortCodes {
		s.distanceContext = 0
		s.distanceCode = int(code)
		takeDistanceFromRingBuffer(s)
	} else {
		base, n := s.distancePrefix(int(code))
		if !safeReadBitsMaybeZero(br, n, &bits) {
			br.RestoreState(&saved)
			return false
		}
		s.distanceContext = 0
		s.distanceCode = base + (int(bits) << s.distancePostfixBits)
	}
	s.blockLength[2]--
	return true
}

// flags packs the distance context in bits 0-1 and explicit distance in bit 2.
type commandEntry struct {
	insertMask, copyMask uint32
	insertOffset         uint16
	copyOffset           uint16
	depth, copyShift     byte
	total, flags         byte
}

type fastDistEntry struct {
	value                  uint32
	depth, extraBits, kind byte
}

type fastDistEntryTable [256]fastDistEntry

// updateFastDistContexts points the four context slots at their prepared
// tables. prepareDistanceFast owns fastDist for the whole command loop, so
// the pointers remain valid until the next table build or metablock begin.
func (s *Reader) updateFastDistContexts() {
	if len(s.fastDist) == 0 {
		s.fastDistByContext = [4]*fastDistEntryTable{}
		return
	}
	for i := range s.fastDistByContext {
		off := int(s.distHtreeByContext[i]) << 8
		if off+256 <= len(s.fastDist) {
			s.fastDistByContext[i] = (*fastDistEntryTable)(unsafe.Pointer(&s.fastDist[off]))
		} else {
			s.fastDistByContext[i] = nil
		}
	}
}

func (s *Reader) setCommandTree(table []common.HuffmanCode) {
	s.htreeCommand = table
	const stride = 1 << huffmanTableBits
	// A short code repeats in all four quarters of the 10-bit table.
	// Expand it once, especially when command blocks switch frequently.
	for root := range stride {
		var e common.HuffmanCode
		if root < len(table) {
			e = table[root]
		}
		depth := uint32(e.Bits)
		if depth <= huffmanTableBits || depth > fastCmdBits {
			var cmd commandEntry
			if depth != 0 && depth <= huffmanTableBits {
				cmd = makeCommandEntry(e.Value, depth)
			}
			s.fastCmd[root] = cmd
			s.fastCmd[root+stride] = cmd
			s.fastCmd[root+2*stride] = cmd
			s.fastCmd[root+3*stride] = cmd
			continue
		}
		for i := root; i < fastCmdSize; i += stride {
			index := root + int(e.Value) + int((uint32(i)&common.BitMask(depth))>>huffmanTableBits)
			if index >= len(table) {
				s.fastCmd[i] = commandEntry{}
				continue
			}
			sub := table[index]
			s.fastCmd[i] = makeCommandEntry(sub.Value, huffmanTableBits+uint32(sub.Bits))
		}
	}
}

func makeCommandEntry(symbol uint16, depth uint32) commandEntry {
	cmd := common.CommandPrefixes[symbol]
	copyShift := depth + uint32(cmd.InsertLenExtraBits)
	flags := cmd.Context
	if cmd.DistanceCode < 0 {
		flags |= 4
	}
	return commandEntry{
		insertMask:   (1 << cmd.InsertLenExtraBits) - 1,
		copyMask:     (1 << cmd.CopyLenExtraBits) - 1,
		insertOffset: cmd.InsertLenOffset,
		copyOffset:   cmd.CopyLenOffset,
		depth:        byte(depth),
		copyShift:    byte(copyShift),
		total:        byte(copyShift + uint32(cmd.CopyLenExtraBits)),
		flags:        flags,
	}
}

// Prepare root-table entries for distance decoding. Fall back to the
// general lookup for long codes, huge extra-bit fields, or tiny metablocks.
func prepareDistanceFast(s *Reader) {
	trees := int(s.numDistHtrees)
	needed := trees << 8
	remainingInput := int(s.br.InputLen - s.br.BytePos)
	if trees == 0 || needed*4 > remainingInput {
		s.fastDist = s.fastDist[:0]
		s.fastDistByContext = [4]*fastDistEntryTable{}
		return
	}
	if cap(s.fastDist) >= needed {
		s.fastDist = s.fastDist[:needed]
	} else {
		buf := acquireFastDist(needed)
		s.fastDistBuf = buf
		s.fastDist = buf.entries[:needed]
	}
	for t := 0; t < trees; t++ {
		tree := s.distanceHGroup.HTrees[t]
		entries := s.fastDist[t<<8 : (t+1)<<8]
		for i := range entries {
			var e fastDistEntry
			if i < len(tree) {
				code := tree[i]
				depth := code.Bits
				if depth != 0 && depth <= huffmanTableBits {
					symbol := int(code.Value)
					if symbol < common.NumDistanceShortCodes {
						e = fastDistEntry{value: uint32(symbol), depth: depth, kind: 1}
					} else {
						base, extra := s.distancePrefix(symbol)
						if extra <= 17 {
							e = fastDistEntry{value: uint32(base), depth: depth, extraBits: byte(extra), kind: 2}
						}
					}
				}
			}
			entries[i] = e
		}
	}
	s.updateFastDistContexts()
}

func readCommand(s *Reader, br *common.BitReader, insert *int) {
	bits := br.Get16BitsUnmasked()
	if e := &s.fastCmd[bits&fastCmdMask]; e.total != 0 && e.total <= 32 {
		br.DropBits(uint32(e.total))
		s.distanceCode = -int(e.flags >> 2)
		s.distanceContext = int(e.flags & 3)
		s.distHtreeIndex = s.distHtreeByContext[e.flags&3]
		*insert = int(e.insertOffset) + int((bits>>(e.depth&31))&e.insertMask)
		s.copyLength = int(e.copyOffset) + int((bits>>(e.copyShift&31))&e.copyMask)
		s.blockLength[1]--
		return
	}
	code, depth := lookupSymbol(bits, s.htreeCommand)
	br.DropBits(uint32(depth))
	cmd := common.CommandPrefixes[code]
	ni, nc := uint32(cmd.InsertLenExtraBits), uint32(cmd.CopyLenExtraBits)
	n := ni + nc
	if n <= 17 {
		br.DropBits(n)
		rest := bits >> depth
		s.applyCommand(cmd, rest&common.BitMask(ni), (rest>>ni)&common.BitMask(nc), insert)
		return
	}
	s.applyCommand(cmd, br.ReadBits(ni), br.ReadBits(nc), insert)
}

func safeReadCommand(s *Reader, br *common.BitReader, insert *int) bool {
	var saved common.BitReaderState
	br.SaveState(&saved)
	var code, ins, copyExtra uint32
	if !safeReadSymbol(s.htreeCommand, br, &code) {
		return false
	}
	cmd := common.CommandPrefixes[code]
	if !safeReadBitsMaybeZero(br, uint32(cmd.InsertLenExtraBits), &ins) ||
		!safeReadBitsMaybeZero(br, uint32(cmd.CopyLenExtraBits), &copyExtra) {
		br.RestoreState(&saved)
		return false
	}
	s.applyCommand(cmd, ins, copyExtra, insert)
	return true
}

func (s *Reader) applyCommand(cmd common.CommandPrefix, ins, copyExtra uint32, insert *int) {
	s.distanceCode = int(cmd.DistanceCode)
	s.distanceContext = int(cmd.Context)
	s.distHtreeIndex = s.distHtreeByContext[s.distanceContext&3]
	*insert = int(cmd.InsertLenOffset) + int(ins)
	s.copyLength = int(cmd.CopyLenOffset) + int(copyExtra)
	s.blockLength[1]--
}

func checkInputAmountMaybeSafe(safe int, br *common.BitReader, num uint) bool {
	if safe != 0 {
		return true
	}

	return br.CheckInputAmount(num)
}

// Only nontrivial blocks use the two-byte context. The LUT produces
// six-bit indices into the preselected literal trees.
func (s *Reader) literalTable(p1, p2 byte) []common.HuffmanCode {
	ctx := common.GetContext(p1, p2, s.contextLookup[:])
	return s.literalContextTables[ctx&63][:]
}

func processCommandsInternal(safe int, s *Reader) int {
	var pos int = s.pos
	var i int = s.loopCounter
	var result int = decoderSuccess
	var br *common.BitReader = &s.br

	ringbuffer := s.ringbuffer
	rSize := s.ringbufferSize
	mask := s.ringbufferMask
	remaining := s.metaBlockRemainingLen

	if rSize > 0 {
		if len(ringbuffer) < rSize || mask >= rSize || pos < 0 || pos > rSize ||
			uint(mask) >= uint(len(ringbuffer)) {
			return decoderErrorUnreachable
		}
	} else {
		if pos != 0 {
			return decoderErrorUnreachable
		}
	}

	if !checkInputAmountMaybeSafe(safe, br, 28) {
		result = decoderNeedsMoreInput
		goto saveStateAndReturn
	}

	if safe == 0 {
		br.Warmup()
	}

	/* Jump into state machine. */
	if s.state == stateCommandBegin {
		goto CommandBegin
	} else if s.state == stateCommandInner {
		goto CommandInner
	} else if s.state == stateCommandPostDecodeLiterals {
		goto CommandPostDecodeLiterals
	} else if s.state == stateCommandPostWrapCopy {
		goto CommandPostWrapCopy
	} else {
		return decoderErrorUnreachable
	}

CommandBegin:
	if safe != 0 {
		s.state = stateCommandBegin
	}

	if !checkInputAmountMaybeSafe(safe, br, 28) { /* 156 bits + 7 bytes */
		s.state = stateCommandBegin
		result = decoderNeedsMoreInput
		goto saveStateAndReturn
	}

	if s.blockLength[1] == 0 {
		result = s.switchBlock(safe, 1)
		if result != decoderSuccess {
			goto saveStateAndReturn
		}

		goto CommandBegin
	}

	/* Read the insert/copy length in the command. */
	if safe != 0 {
		if !safeReadCommand(s, br, &i) {
			result = decoderNeedsMoreInput
			goto saveStateAndReturn
		}
	} else {
		// Keep the dominant short-command path local to the command loop;
		// long codes fall back to the out-of-line parser.
		bits := br.Get16BitsUnmasked()
		e := &s.fastCmd[bits&fastCmdMask]
		if uint32(e.total)-1 >= 32 {
			readCommand(s, br, &i)
		} else {
			br.DropBits(uint32(e.total))
			s.distanceCode = -int(e.flags >> 2)
			s.distanceContext = int(e.flags & 3)
			i = int(e.insertOffset) + int((bits>>(e.depth&31))&e.insertMask)
			s.copyLength = int(e.copyOffset) + int((bits>>(e.copyShift&31))&e.copyMask)
			s.blockLength[1]--
		}
	}

	if i == 0 {
		goto CommandPostDecodeLiterals
	}

	remaining -= i

CommandInner:
	{
		// Rebuild context on resume or a block switch: the new table may
		// need the last two bytes even if the previous one didn't.
		var p1, p2 byte
		if s.trivialLiteralContext == 0 {
			if pos >= 2 {
				p1, p2 = ringbuffer[pos-1], ringbuffer[pos-2]
			} else if s.rbRoundtrips != 0 {
				p1, p2 = ringbuffer[(pos-1)&mask], ringbuffer[(pos-2)&mask]
			} else if pos == 1 {
				p1 = ringbuffer[0]
			}
		}
		// One refill exposes at least 32 bits. Decode the mandatory pair,
		// then any additional literal whose 15-bit worst case still fits;
		// stop at block and output boundaries for the scalar loop.
		if safe == 0 && i >= 2 {
			end := pos + min(i, int(s.blockLength[0]), rSize-pos)
			start := pos
			if s.trivialLiteralContext != 0 {
				table := s.literalHtree[:]
				for pos+1 < end && br.CheckInputAmount(28) {
					bits := br.Get16BitsUnmasked()
					v1, n1 := lookupSymbol(bits, table)
					v2, n2 := lookupSymbol(bits>>n1, table)
					used := n1 + n2
					ringbuffer[pos], ringbuffer[pos+1] = byte(v1), byte(v2)
					pos += 2
					for pos < end && used <= 32-15 {
						value, n := lookupSymbol(bits>>used, table)
						used += n
						ringbuffer[pos] = byte(value)
						pos++
					}
					if used == 18 && pos < end {
						entry := table[uint32(bits>>18)&huffmanTableMask]
						if entry.Bits <= huffmanTableBits {
							used += uint32(entry.Bits)
							ringbuffer[pos] = byte(entry.Value)
							pos++
						}
					}
					br.DropBits(used)
				}
			} else {
				for pos+1 < end && br.CheckInputAmount(28) {
					bits := br.Get16BitsUnmasked()
					v1, n1 := lookupSymbol(bits, s.literalTable(p1, p2))
					v2, n2 := lookupSymbol(bits>>n1, s.literalTable(byte(v1), p1))
					used := n1 + n2
					p2, p1 = byte(v1), byte(v2)
					ringbuffer[pos], ringbuffer[pos+1] = p2, p1
					pos += 2
					for pos < end && used <= 32-15 {
						value, n := lookupSymbol(bits>>used, s.literalTable(p1, p2))
						used += n
						p2, p1 = p1, byte(value)
						ringbuffer[pos] = p1
						pos++
					}
					if used == 18 && pos < end {
						entry := s.literalTable(p1, p2)[uint32(bits>>18)&huffmanTableMask]
						if entry.Bits <= huffmanTableBits {
							used += uint32(entry.Bits)
							p2, p1 = p1, byte(entry.Value)
							ringbuffer[pos] = p1
							pos++
						}
					}
					br.DropBits(used)
				}
			}
			i -= pos - start
			s.blockLength[0] -= uint32(pos - start)
			if pos == rSize {
				s.state = stateCommandInnerWrite
				goto saveStateAndReturn
			}
		}
		for i > 0 {
			if !checkInputAmountMaybeSafe(safe, br, 28) {
				s.state = stateCommandInner
				result = decoderNeedsMoreInput
				goto saveStateAndReturn
			}
			if s.blockLength[0] == 0 {
				s.state = stateCommandInner
				result = s.switchBlock(safe, 0)
				if result != decoderSuccess {
					goto saveStateAndReturn
				}
				goto CommandInner
			}
			if s.trivialLiteralContext != 0 {
				table := s.literalHtree[:]
				if safe == 0 {
					value, n := lookupSymbol(br.Get16BitsUnmasked(), table)
					br.DropBits(n)
					ringbuffer[pos] = byte(value)
				} else {
					var literal uint32
					if !safeReadSymbol(table, br, &literal) {
						s.state = stateCommandInner
						result = decoderNeedsMoreInput
						goto saveStateAndReturn
					}
					ringbuffer[pos] = byte(literal)
				}
			} else {
				table := s.literalTable(p1, p2)
				if safe == 0 {
					value, n := lookupSymbol(br.Get16BitsUnmasked(), table)
					br.DropBits(n)
					p2, p1 = p1, byte(value)
				} else {
					var literal uint32
					if !safeReadSymbol(table, br, &literal) {
						s.state = stateCommandInner
						result = decoderNeedsMoreInput
						goto saveStateAndReturn
					}
					p2, p1 = p1, byte(literal)
				}
				ringbuffer[pos] = p1
			}
			s.blockLength[0]--
			i--
			pos++
			if pos == rSize {
				s.state = stateCommandInnerWrite
				goto saveStateAndReturn
			}
		}
	}
	if remaining <= 0 {
		s.state = stateMetablockDone
		goto saveStateAndReturn
	}

CommandPostDecodeLiterals:
	if safe != 0 {
		s.state = stateCommandPostDecodeLiterals
	}

	if s.distanceCode >= 0 {
		/* Implicit distance case. */
		if s.distanceCode != 0 {
			s.distanceContext = 0
		} else {
			s.distanceContext = 1
		}

		s.distRbIdx--
		s.distanceCode = s.distRb[s.distRbIdx&3]
	} else {
		/* Read distance code in the command, unless it was implicitly zero. */
		if s.blockLength[2] == 0 {
			result = s.switchBlock(safe, 2)
			if result != decoderSuccess {
				goto saveStateAndReturn
			}
		}

		if safe != 0 {
			s.distHtreeIndex = s.distHtreeByContext[s.distanceContext&3]
			if !safeReadDistance(s, br) {
				result = decoderNeedsMoreInput
				goto saveStateAndReturn
			}
		} else {
			bits := br.Get16BitsUnmasked()
			if table := s.fastDistByContext[s.distanceContext&3]; table != nil {
				e := &table[bits&huffmanTableMask]
				if e.kind != 0 {
					br.DropBits(uint32(e.depth))
					s.blockLength[2]--
					s.distanceContext = 0
					if e.kind == 1 {
						s.distanceCode = int(e.value)
						takeDistanceFromRingBuffer(s)
					} else {
						n := uint32(e.extraBits)
						br.DropBits(n)
						rest := (bits >> e.depth) & ((uint32(1) << n) - 1)
						s.distanceCode = int(e.value) + (int(rest) << s.distancePostfixBits)
					}
					goto DistanceDecoded
				}
			}
			{
				symbol, depth := lookupSymbol(bits, s.distanceHGroup.HTrees[s.distHtreeByContext[s.distanceContext&3]])
				br.DropBits(uint32(depth))
				s.blockLength[2]--
				s.distanceContext = 0
				if symbol < common.NumDistanceShortCodes {
					s.distanceCode = int(symbol)
					takeDistanceFromRingBuffer(s)
				} else {
					base, n := s.distancePrefix(int(symbol))
					rest := bits >> depth
					if n <= 17 {
						br.DropBits(n)
						rest &= (uint32(1) << n) - 1
					} else {
						rest = br.ReadBits(n)
					}
					s.distanceCode = base + (int(rest) << s.distancePostfixBits)
				}
			}
		DistanceDecoded:
		}
	}

	if s.maxDistance != s.maxBackwardDistance {
		if pos < s.maxBackwardDistance {
			s.maxDistance = pos
		} else {
			s.maxDistance = s.maxBackwardDistance
		}
	}

	i = s.copyLength

	/* Apply copy of LZ77 back-reference, or static dictionary reference if
	   the distance is larger than the max LZ77 distance */
	if s.distanceCode > s.maxDistance {
		/* The maximum allowed distance is BROTLI_MAX_ALLOWED_DISTANCE = 0x7FFFFFFC.
		   With this choice, no signed overflow can occur after decoding
		   a special distance code (e.g., after adding 3 to the last distance). */
		if s.distanceCode > common.MaxAllowedDistance {
			return decoderErrorFormatDistance
		}

		if i >= common.MinDictionaryWordLength && i <= common.MaxDictionaryWordLength {
			var address int = s.distanceCode - s.maxDistance - 1
			var words *common.Dictionary = s.dictionary
			var trans *common.Transforms = s.transforms
			var offset int = int(s.dictionary.Offsets_by_length[i])
			var shift uint32 = uint32(s.dictionary.Size_bits_by_length[i])
			var mask_val int = int(common.BitMask(shift))
			var word_idx int = address & mask_val
			var transform_idx int = address >> shift

			/* Compensate double distance-ring-buffer roll. */
			s.distRbIdx += s.distanceContext

			offset += word_idx * i
			if words.Data == nil {
				return decoderErrorDictionaryNotSet
			}

			if transform_idx < int(trans.Num_transforms) {
				word := words.Data[offset:]
				var len int = i
				if transform_idx == int(trans.CutOffTransforms[0]) {
					copy(ringbuffer[pos:], word[:uint(len)])
				} else {
					len = transformWord(ringbuffer[pos:], word, len, trans, transform_idx)
				}

				pos += int(len)
				remaining -= int(len)
				if pos >= rSize {
					s.state = stateCommandPostWrite1
					goto saveStateAndReturn
				}
			} else {
				return decoderErrorFormatTransform
			}
		} else {
			return decoderErrorFormatDictionary
		}
	} else {
		distance := s.distanceCode
		if distance <= 0 {
			return decoderErrorFormatDistance
		}
		s.distRb[s.distRbIdx&3] = distance
		s.distRbIdx++
		remaining -= i

		// Linear history has no write-ahead space. Use exact copies near
		// its end, and fixed-width loads and stores everywhere else.
		if i > distance || distance > pos || pos+i >= rSize || pos+32 > len(ringbuffer) {
			goto CommandPostWrapCopy
		}
		// The guard above guarantees non-overlap for the copied prefix
		// and 32 writable bytes in the ring buffer.
		src := pos - distance
		dst := ringbuffer[pos : pos+16]
		from := ringbuffer[src : src+16]
		binary.LittleEndian.PutUint64(dst, binary.LittleEndian.Uint64(from))
		binary.LittleEndian.PutUint64(dst[8:], binary.LittleEndian.Uint64(from[8:]))
		if i > 16 {
			copy(ringbuffer[pos+16:], ringbuffer[src+16:src+max(i, 32)])
		}
		pos += i
	}

CommandDone:
	if remaining <= 0 {
		s.state = stateMetablockDone
		goto saveStateAndReturn
	}
	goto CommandBegin

CommandPostWrapCopy:
	{
		n := min(i, rSize-pos)
		copyHistory(ringbuffer[:rSize], pos, s.distanceCode, n)
		pos += n
		i -= n
		if pos == rSize && n != 0 {
			s.state = stateCommandPostWrite2
			goto saveStateAndReturn
		}
		goto CommandDone
	}

saveStateAndReturn:
	s.metaBlockRemainingLen = remaining
	s.pos = pos
	s.loopCounter = i
	return result
}

// A dictionary transform can expand before the decoder knows its length.
// Stage only the tail of linear output, which has no write-ahead space.
func transformWord(dst, word []byte, n int, trans *common.Transforms, index int) int {
	if len(dst) >= int(kRingBufferWriteAheadSlack) {
		return common.TransformDictionaryWord(dst, word, n, trans, index)
	}
	var tmp [kRingBufferWriteAheadSlack]byte
	size := common.TransformDictionaryWord(tmp[:], word, n, trans, index)
	copy(dst, tmp[:size])
	return size
}

// copyHistory expands one contiguous destination span. The first period
// comes from history and can straddle the ring boundary. Each subsequent
// copy doubles the initialized prefix, including for distance-one runs.
func copyHistory(ring []byte, pos, distance, n int) {
	dst := ring[pos : pos+n]
	// Linear block history need not have a power-of-two length.
	src := pos - distance
	if src < 0 {
		src += len(ring)
	}
	seed := min(distance, n)
	if first := copy(dst[:seed], ring[src:]); first < seed {
		copy(dst[first:seed], ring[:seed-first])
	}
	for filled := seed; filled < n; {
		filled += copy(dst[filled:], dst[:filled])
	}
}

func processCommands(s *Reader) int {
	return processCommandsInternal(0, s)
}

func safeProcessCommands(s *Reader) int {
	return processCommandsInternal(1, s)
}

/* Returns the maximum number of distance symbols which can only represent
   distances not exceeding BROTLI_MAX_ALLOWED_DISTANCE. */

var (
	maxDistanceSymbolBound = [common.MaxNpostfix + 1]uint32{0, 4, 12, 28}
	maxDistanceSymbolDiff  = [common.MaxNpostfix + 1]uint32{73, 126, 228, 424}
)

func maxDistanceSymbol(ndirect uint32, npostfix uint32) uint32 {
	var postfix uint32 = 1 << npostfix
	if ndirect < maxDistanceSymbolBound[npostfix] {
		return ndirect + maxDistanceSymbolDiff[npostfix] + postfix
	} else if ndirect > maxDistanceSymbolBound[npostfix]+postfix {
		return ndirect + maxDistanceSymbolDiff[npostfix]
	} else {
		return maxDistanceSymbolBound[npostfix] + maxDistanceSymbolDiff[npostfix] + postfix
	}
}

/*
Invariant: input stream is never overconsumed:
  - invalid input implies that the whole stream is invalid -> any amount of
    input could be read and discarded
  - when result is "needs more input", then at least one more byte is REQUIRED
    to complete decoding; all input data MUST be consumed by decoder, so
    client could swap the input buffer
  - when result is "needs more output" decoder MUST ensure that it doesn't
    hold more than 7 bits in bit reader; this saves client from swapping input
    buffer ahead of time
  - when result is "success" decoder MUST return all unused data back to input
    buffer; this is possible because the invariant is held on enter
*/
func (s *Reader) decodeMember(out *output) int {
	var result int = decoderSuccess
	var br *common.BitReader = &s.br

	/* Do not try to process further in a case of unrecoverable error. */
	if int(s.errorCode) < 0 {
		return decoderResultError
	}

	if s.bufferLength == 0 { /* Just connect bit reader to input stream. */
		br.InputLen = uint(len(s.in))
		br.Input = s.in
		br.BytePos = 0
	} else {
		/* At least one byte of input is required. More than one byte of input may
		   be required to complete the transaction -> reading more data must be
		   done in a loop -> do it in a main loop. */
		result = decoderNeedsMoreInput

		br.Input = s.buffer.u8[:]
		br.BytePos = 0
	}

	/* State machine */
	for {
		if result != decoderSuccess {
			/* Error, needs more input/output. */
			if result == decoderNeedsMoreInput {
				if s.ringbuffer != nil { /* Pro-actively push output. */
					var intermediate_result int = writeRingBuffer(s, out, true)

					/* WriteRingBuffer checks s->metaBlockRemainingLen validity. */
					if int(intermediate_result) < 0 {
						result = intermediate_result
						break
					}
				}

				if s.bufferLength != 0 { /* Used with internal buffer. */
					if br.BytePos == br.InputLen {
						/* Successfully finished read transaction.
						   Accumulator contains less than 8 bits, because internal buffer
						   is expanded byte-by-byte until it is enough to complete read. */
						s.bufferLength = 0

						/* Switch to input stream and restart. */
						result = decoderSuccess

						br.InputLen = uint(len(s.in))
						br.Input = s.in
						br.BytePos = 0
						continue
					} else if len(s.in) != 0 {
						/* Not enough data in buffer, but can take one more byte from
						   input stream. */
						result = decoderSuccess

						if s.bufferLength >= uint32(len(s.buffer.u8)) {
							/* A read that keeps requesting bytes without completing
							   must fail instead of overrunning this staging buffer. */
							return saveErrorCode(s, decoderErrorUnreachable)
						}
						s.buffer.u8[s.bufferLength] = s.in[0]
						s.bufferLength++
						br.InputLen = uint(s.bufferLength)
						s.in = s.in[1:]

						/* Retry with more data in buffer. */
						continue
					}

					/* Can't finish reading and no more input. */
					break
					/* Input stream doesn't contain enough input. */
				} else {
					// A partial read transaction must fit in the staging buffer.
					tail := br.Input[br.BytePos:br.InputLen]
					if len(tail) > len(s.buffer.u8) {
						return saveErrorCode(s, decoderErrorUnreachable)
					}
					s.bufferLength = uint32(copy(s.buffer.u8[:], tail))
					s.in = nil
					break
				}
			}

			/* Unreachable. */

			/* Fail or needs more output. */
			if s.bufferLength != 0 {
				/* Just consumed the buffered input and produced some output. Otherwise
				   it would result in "needs more input". Reset internal buffer. */
				s.bufferLength = 0
			} else {
				/* Using input stream in last iteration. When decoder switches to input
				   stream it has less than 8 bits in accumulator, so it is safe to
				   return unused accumulator bits there. */
				br.Unload()
				s.in = br.Input[br.BytePos:]
			}

			break
		}

		switch s.state {
		/* Prepare to the first read. */
		case stateUninited:
			if !br.Warmup() {
				result = decoderNeedsMoreInput
				break
			}

			/* Decode window size. */
			result = decodeWindowBits(s, br) /* Reads 1..8 bits. */
			if result != decoderSuccess {
				break
			}

			if s.largeWindow {
				s.state = stateLargeWindowBits
				break
			}

			s.state = stateInitialize

		case stateLargeWindowBits:
			if !br.SafeReadBits(6, &s.windowBits) {
				result = decoderNeedsMoreInput
				break
			}

			if s.windowBits < common.LargeMinWbits || s.windowBits > common.LargeMaxWbits {
				result = decoderErrorFormatWindowBits
				break
			}

			s.state = stateInitialize
			fallthrough

			/* Maximum distance, see section 9.1. of the spec. */
		/* Fall through. */
		case stateInitialize:
			if s.windowBits > s.maxWindowBits {
				result = decoderErrorWindowBitsLimit
				break
			}
			s.maxBackwardDistance = (1 << s.windowBits) - common.WindowGap

			neededTrees := 3 * (common.HuffmanMaxSize258 + common.HuffmanMaxSize26)
			if cap(s.blockTypeTrees) >= neededTrees {
				s.blockTypeTrees = s.blockTypeTrees[:neededTrees]
			} else {
				buf := acquireHuffmanCodes(&blockTypeTreesPool, neededTrees)
				s.blockTypeTreesBuf = buf
				s.blockTypeTrees = buf.codes
			}

			s.blockLenTrees = s.blockTypeTrees[3*common.HuffmanMaxSize258:]

			s.state = stateMetablockBegin
			fallthrough

			/* Fall through. */
		case stateMetablockBegin:
			decoderStateMetablockBegin(s)

			s.state = stateMetablockHeader
			fallthrough

			/* Fall through. */
		case stateMetablockHeader:
			result = decodeMetaBlockLength(s, br)
			/* Reads 2 - 31 bits. */
			if result != decoderSuccess {
				break
			}

			if s.isMetadata != 0 || s.isUncompressed != 0 {
				if !br.JumpToByteBoundary() {
					result = decoderErrorFormatPadding1
					break
				}
			}

			if s.isMetadata != 0 {
				s.state = stateMetadata
				break
			}

			if s.metaBlockRemainingLen == 0 {
				s.state = stateMetablockDone
				break
			}

			calculateRingBufferSize(s)
			if s.isUncompressed != 0 {
				s.state = stateUncompressed
				break
			}

			s.loopCounter = 0
			s.state = stateHuffmanCode0

		case stateUncompressed:
			result = copyUncompressedBlockToOutput(out, s)
			if result == decoderSuccess {
				s.state = stateMetablockDone
			}

		case stateMetadata:
			for ; s.metaBlockRemainingLen > 0; s.metaBlockRemainingLen-- {
				var bits uint32

				/* Read one byte and ignore it. */
				if !br.SafeReadBits(8, &bits) {
					result = decoderNeedsMoreInput
					break
				}
			}

			if result == decoderSuccess {
				s.state = stateMetablockDone
			}

		case stateHuffmanCode0:
			if s.loopCounter >= 3 {
				s.state = stateMetablockHeader2
				break
			}

			/* Reads 1..11 bits. */
			result = decodeVarLenUint8(s, br, &s.numBlockTypes[s.loopCounter])

			if result != decoderSuccess {
				break
			}

			s.numBlockTypes[s.loopCounter]++
			if s.numBlockTypes[s.loopCounter] < 2 {
				s.loopCounter++
				break
			}

			s.state = stateHuffmanCode1
			fallthrough

		case stateHuffmanCode1:
			{
				var alphabet_size uint32 = s.numBlockTypes[s.loopCounter] + 2
				var tree_offset int = s.loopCounter * common.HuffmanMaxSize258
				result = readHuffmanCode(
					alphabet_size,
					alphabet_size,
					s.blockTypeTrees[tree_offset:],
					nil,
					s,
				)
				if result != decoderSuccess {
					break
				}
				s.state = stateHuffmanCode2
			}
			fallthrough

		case stateHuffmanCode2:
			{
				var alphabet_size uint32 = common.NumBlockLenSymbols
				var tree_offset int = s.loopCounter * common.HuffmanMaxSize26
				result = readHuffmanCode(
					alphabet_size,
					alphabet_size,
					s.blockLenTrees[tree_offset:],
					nil,
					s,
				)
				if result != decoderSuccess {
					break
				}
				s.state = stateHuffmanCode3
			}
			fallthrough

		case stateHuffmanCode3:
			var tree_offset int = s.loopCounter * common.HuffmanMaxSize26
			if !safeReadBlockLength(
				s,
				&s.blockLength[s.loopCounter],
				s.blockLenTrees[tree_offset:],
				br,
			) {
				result = decoderNeedsMoreInput
				break
			}

			s.loopCounter++
			s.state = stateHuffmanCode0

		case stateMetablockHeader2:
			{
				var bits uint32
				if !br.SafeReadBits(6, &bits) {
					result = decoderNeedsMoreInput
					break
				}

				s.distancePostfixBits = bits & common.BitMask(2)
				bits >>= 2
				s.numDirectDistanceCodes = common.NumDistanceShortCodes + (bits << s.distancePostfixBits)
				s.distancePostfixMask = int(common.BitMask(s.distancePostfixBits))
				neededModes := uint(s.numBlockTypes[0])
				if cap(s.contextModes) >= int(neededModes) {
					s.contextModes = s.contextModes[:neededModes]
				} else {
					s.contextModes = make([]byte, neededModes)
				}

				s.loopCounter = 0
				s.state = stateContextModes
			}
			fallthrough

		case stateContextModes:
			result = readContextModes(s)

			if result != decoderSuccess {
				break
			}

			s.state = stateContextMap1
			fallthrough

		case stateContextMap1:
			result = decodeContextMap(
				s.numBlockTypes[0]<<common.LiteralContextBits,
				&s.num_literalHtrees,
				&s.contextMap,
				s,
			)

			if result != decoderSuccess {
				break
			}

			detectTrivialLiteralBlockTypes(s)
			s.state = stateContextMap2
			fallthrough

		case stateContextMap2:
			{
				var num_direct_codes uint32 = s.numDirectDistanceCodes - common.NumDistanceShortCodes
				var num_distanceCodes uint32
				var maxDistSymbol uint32
				if s.largeWindow {
					num_distanceCodes = uint32(
						common.DistanceAlphabetSize(
							uint(s.distancePostfixBits),
							uint(num_direct_codes),
							common.LargeMaxDistanceBits,
						),
					)
					maxDistSymbol = maxDistanceSymbol(num_direct_codes, s.distancePostfixBits)
				} else {
					num_distanceCodes = uint32(common.DistanceAlphabetSize(uint(s.distancePostfixBits), uint(num_direct_codes), common.MaxDistanceBits))
					maxDistSymbol = num_distanceCodes
				}
				var allocation_success bool = true
				result = decodeContextMap(
					s.numBlockTypes[2]<<common.DistanceContextBits,
					&s.numDistHtrees,
					&s.distContextMap,
					s,
				)
				if result != decoderSuccess {
					break
				}

				if !decoderHuffmanTreeGroupInit(
					s,
					&s.literalHGroup,
					common.NumLiteralSymbols,
					common.NumLiteralSymbols,
					s.num_literalHtrees,
					&literalCodesPool,
				) {
					allocation_success = false
				}

				if !decoderHuffmanTreeGroupInit(
					s,
					&s.insertCopyHGroup,
					common.NumCommandSymbols,
					common.NumCommandSymbols,
					s.numBlockTypes[1],
					&commandCodesPool,
				) {
					allocation_success = false
				}

				if !decoderHuffmanTreeGroupInit(
					s,
					&s.distanceHGroup,
					num_distanceCodes,
					maxDistSymbol,
					s.numDistHtrees,
					&distanceCodesPool,
				) {
					allocation_success = false
				}

				if !allocation_success {
					return saveErrorCode(s, decoderErrorAllocTreeGroups)
				}

				s.loopCounter = 0
				s.state = stateTreeGroup
			}
			fallthrough

		case stateTreeGroup:
			var hgroup *huffmanGroup = nil
			switch s.loopCounter {
			case 0:
				hgroup = &s.literalHGroup
			case 1:
				hgroup = &s.insertCopyHGroup
			case 2:
				hgroup = &s.distanceHGroup
			default:
				return saveErrorCode(s, decoderErrorUnreachable)
			}

			result = HuffmanTreeGroupDecode(&hgroup.HuffmanTreeGroup, s)
			if result != decoderSuccess {
				break
			}
			s.loopCounter++
			if s.loopCounter >= 3 {
				prepareLiteralDecoding(s)
				s.setDistanceContextMap(s.distContextMap)
				s.setCommandTree(s.insertCopyHGroup.HTrees[0])
				prepareDistanceFast(s)
				out.prepareHistory(s)

				s.state = stateCommandBegin
			}

		case stateCommandBegin,
			stateCommandInner,
			stateCommandPostDecodeLiterals,
			stateCommandPostWrapCopy:
			if handledResult, ok := processCommandsFast(s); ok {
				result = handledResult
				break
			}
			result = processCommands(s)

			if result == decoderNeedsMoreInput {
				result = safeProcessCommands(s)
			}

		case stateCommandInnerWrite, stateCommandPostWrite1, stateCommandPostWrite2:
			result = writeRingBuffer(s, out, false)

			if result != decoderSuccess {
				break
			}

			wrapRingBuffer(s)
			if s.ringbufferSize == 1<<s.windowBits {
				s.maxDistance = s.maxBackwardDistance
			}

			if s.state == stateCommandPostWrite1 {
				if s.metaBlockRemainingLen == 0 {
					/* Next metablock, if any. */
					s.state = stateMetablockDone
				} else {
					s.state = stateCommandBegin
				}
			} else if s.state == stateCommandPostWrite2 {
				s.state = stateCommandPostWrapCopy /* BROTLI_STATE_COMMAND_INNER_WRITE */
			} else {
				if s.loopCounter == 0 {
					if s.metaBlockRemainingLen == 0 {
						s.state = stateMetablockDone
					} else {
						s.state = stateCommandPostDecodeLiterals
					}

					break
				}

				s.state = stateCommandInner
			}

		case stateMetablockDone:
			if s.metaBlockRemainingLen < 0 {
				result = decoderErrorFormatBlockLength2
				break
			}

			decoderStateCleanupAfterMetablock(s)
			if s.isLastMetablock == 0 {
				s.state = stateMetablockBegin
				break
			}

			if !br.JumpToByteBoundary() {
				result = decoderErrorFormatPadding2
				break
			}

			if s.bufferLength == 0 {
				br.Unload()
				s.in = br.Input[br.BytePos:]
			}

			s.state = stateDone
			fallthrough

		case stateDone:
			if s.ringbuffer != nil {
				result = writeRingBuffer(s, out, true)
				if result != decoderSuccess {
					break
				}
			}
			if !out.block {
				releaseStreamWorkspace(s)
				if s.bufferLength == 0 && len(s.in) == 0 {
					releaseReadBuf(s)
				}
			}

			return saveErrorCode(s, result)
		}
	}

	return saveErrorCode(s, result)
}

func decoderHasMoreOutput(s *Reader) bool {
	/* After unrecoverable error remaining output is considered nonsensical. */
	if int(s.errorCode) < 0 {
		return false
	}

	return s.ringbuffer != nil && unwrittenBytes(s, false) != 0
}

func decoderErrorString(c int) string {
	switch c {
	case decoderNoError:
		return "NO_ERROR"
	case decoderSuccess:
		return "SUCCESS"
	case decoderNeedsMoreInput:
		return "NEEDS_MORE_INPUT"
	case decoderNeedsMoreOutput:
		return "NEEDS_MORE_OUTPUT"
	case decoderErrorFormatExuberantNibble:
		return "EXUBERANT_NIBBLE"
	case decoderErrorFormatReserved:
		return "RESERVED"
	case decoderErrorFormatExuberantMetaNibble:
		return "EXUBERANT_META_NIBBLE"
	case decoderErrorFormatSimpleHuffmanAlphabet:
		return "SIMPLE_HUFFMAN_ALPHABET"
	case decoderErrorFormatSimpleHuffmanSame:
		return "SIMPLE_HUFFMAN_SAME"
	case decoderErrorFormatClSpace:
		return "CL_SPACE"
	case decoderErrorFormatHuffmanSpace:
		return "HUFFMAN_SPACE"
	case decoderErrorFormatContextMapRepeat:
		return "CONTEXT_MAP_REPEAT"
	case decoderErrorFormatBlockLength1:
		return "BLOCK_LENGTH_1"
	case decoderErrorFormatBlockLength2:
		return "BLOCK_LENGTH_2"
	case decoderErrorFormatTransform:
		return "TRANSFORM"
	case decoderErrorFormatDictionary:
		return "DICTIONARY"
	case decoderErrorFormatWindowBits:
		return "WINDOW_BITS"
	case decoderErrorFormatPadding1:
		return "PADDING_1"
	case decoderErrorFormatPadding2:
		return "PADDING_2"
	case decoderErrorFormatDistance:
		return "DISTANCE"
	case decoderErrorFormatBlockSwitch:
		return "BLOCK_SWITCH"
	case decoderErrorWindowBitsLimit:
		return "WINDOW_BITS_LIMIT"
	case decoderErrorDictionaryNotSet:
		return "DICTIONARY_NOT_SET"
	case decoderErrorInvalidArguments:
		return "INVALID_ARGUMENTS"
	case decoderErrorAllocContextModes:
		return "CONTEXT_MODES"
	case decoderErrorAllocTreeGroups:
		return "TREE_GROUPS"
	case decoderErrorAllocContextMap:
		return "CONTEXT_MAP"
	case decoderErrorAllocBlockTypeTrees:
		return "BLOCK_TYPE_TREES"
	case decoderErrorUnreachable:
		return "UNREACHABLE"
	default:
		return "INVALID"
	}
}
