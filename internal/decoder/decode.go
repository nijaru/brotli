package decoder

import (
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
	decoderErrorAllocRingBuffer1            = -26
	decoderErrorAllocRingBuffer2            = -27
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

/*
Decodes the Huffman code.

	This method doesn't read data from the bit reader, BUT drops the amount of
	bits that correspond to the decoded symbol.
	bits MUST contain at least 15 (BROTLI_HUFFMAN_MAX_CODE_LENGTH) valid bits.
*/
func decodeSymbol(bits uint32, table []common.HuffmanCode, br *common.BitReader) uint32 {
	table = table[bits&huffmanTableMask:]
	if table[0].Bits > huffmanTableBits {
		var nbits uint32 = uint32(table[0].Bits) - huffmanTableBits
		br.DropBits(huffmanTableBits)
		table = table[uint32(table[0].Value)+((bits>>huffmanTableBits)&((uint32(1)<<nbits)-1)):]
	}

	br.DropBits(uint32(table[0].Bits))
	return uint32(table[0].Value)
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

/* Makes a look-up in first level Huffman table. Peeks 8 bits. */
func preloadSymbol(
	safe int,
	table []common.HuffmanCode,
	br *common.BitReader,
	bits *uint32,
	value *uint32,
) {
	if safe != 0 {
		return
	}

	table = table[br.GetBits(huffmanTableBits):]
	*bits = uint32(table[0].Bits)
	*value = uint32(table[0].Value)
}

/*
Decodes the next Huffman code using data prepared by PreloadSymbol.

	Reads 0 - 15 bits. Also peeks 8 following bits.
*/
func readPreloadedSymbol(
	table []common.HuffmanCode,
	br *common.BitReader,
	bits *uint32,
	value *uint32,
) uint32 {
	var result uint32 = *value
	var ext []common.HuffmanCode
	if *bits > huffmanTableBits {
		var val uint32 = br.Get16BitsUnmasked()
		ext = table[val&huffmanTableMask:][*value:]
		var mask uint32 = common.BitMask((*bits - huffmanTableBits))
		br.DropBits(huffmanTableBits)
		ext = ext[(val>>huffmanTableBits)&mask:]
		br.DropBits(uint32(ext[0].Bits))
		result = uint32(ext[0].Value)
	} else {
		br.DropBits(*bits)
	}

	preloadSymbol(0, table, br, bits, value)
	return result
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

func prepareLiteralDecoding(s *Reader) {
	var context_mode byte
	var trivial uint
	var block_type uint32 = s.blockTypeRb[1]
	var context_offset uint32 = block_type << common.LiteralContextBits
	s.contextMapSlice = s.contextMap[context_offset:]
	trivial = uint(s.trivialLiteralContexts[block_type>>5])
	s.trivialLiteralContext = int((trivial >> (block_type & 31)) & 1)
	s.literalHtree = []common.HuffmanCode(s.literalHGroup.HTrees[s.contextMapSlice[0]])
	context_mode = s.contextModes[block_type] & 3
	s.contextLookup = common.GetContextLUT(int(context_mode))
}

/*
Decodes the block type and updates the state for literal context.

	Reads 3..54 bits.
*/
func decodeLiteralBlockSwitchInternal(safe int, s *Reader) int {
	result := decodeBlockTypeAndLength(safe, s, 0)
	if result != decoderSuccess {
		return result
	}

	prepareLiteralDecoding(s)
	return decoderSuccess
}

func decodeLiteralBlockSwitch(s *Reader) int {
	return decodeLiteralBlockSwitchInternal(0, s)
}

func safeDecodeLiteralBlockSwitch(s *Reader) int {
	return decodeLiteralBlockSwitchInternal(1, s)
}

/*
Block switch for insert/copy length.

	Reads 3..54 bits.
*/
func decodeCommandBlockSwitchInternal(safe int, s *Reader) int {
	result := decodeBlockTypeAndLength(safe, s, 1)
	if result != decoderSuccess {
		return result
	}

	s.htreeCommand = []common.HuffmanCode(s.insertCopyHGroup.HTrees[s.blockTypeRb[3]])
	return decoderSuccess
}

func decodeCommandBlockSwitch(s *Reader) int {
	return decodeCommandBlockSwitchInternal(0, s)
}

func safeDecodeCommandBlockSwitch(s *Reader) int {
	return decodeCommandBlockSwitchInternal(1, s)
}

/*
Block switch for distance codes.

	Reads 3..54 bits.
*/
func decodeDistanceBlockSwitchInternal(safe int, s *Reader) int {
	result := decodeBlockTypeAndLength(safe, s, 2)
	if result != decoderSuccess {
		return result
	}

	s.dist_contextMapSlice = s.distContextMap[s.blockTypeRb[5]<<common.DistanceContextBits:]
	s.distHtreeIndex = s.dist_contextMapSlice[s.distanceContext]
	return decoderSuccess
}

func decodeDistanceBlockSwitch(s *Reader) int {
	return decodeDistanceBlockSwitchInternal(0, s)
}

func safeDecodeDistanceBlockSwitch(s *Reader) int {
	return decodeDistanceBlockSwitchInternal(1, s)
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
func writeRingBuffer(
	s *Reader,
	available_out *uint,
	next_out *[]byte,
	total_out *uint,
	force bool,
) int {
	start := s.ringbuffer[s.partialPosOut&uint(s.ringbufferMask):]
	var to_write uint = unwrittenBytes(s, true)
	var num_written uint = *available_out
	if num_written > to_write {
		num_written = to_write
	}

	if s.metaBlockRemainingLen < 0 {
		return decoderErrorFormatBlockLength1
	}

	if next_out != nil && *next_out == nil {
		*next_out = start
	} else {
		if next_out != nil {
			copy(*next_out, start[:num_written])
			*next_out = (*next_out)[num_written:]
		}
	}

	*available_out -= num_written
	s.partialPosOut += num_written
	if total_out != nil {
		*total_out = s.partialPosOut
	}

	if num_written < to_write {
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

/*
Allocates ring-buffer.

	s->ringbufferSize MUST be updated by BrotliCalculateRingBufferSize before
	this function is called.

	Last two bytes of ring-buffer are initialized to 0, so context calculation
	could be done uniformly for the first two and all other positions.
*/
func ensureRingBuffer(s *Reader) bool {
	var old_ringbuffer []byte
	if s.ringbufferSize == s.new_ringbufferSize {
		return true
	}
	spaceNeeded := int(s.new_ringbufferSize) + int(kRingBufferWriteAheadSlack)
	if cap(s.ringbuffer) >= spaceNeeded {
		s.ringbuffer = s.ringbuffer[:spaceNeeded]
	} else {
		old_ringbuffer = s.ringbuffer
		s.ringbuffer = make([]byte, spaceNeeded)
	}

	s.ringbuffer[s.new_ringbufferSize-2] = 0
	s.ringbuffer[s.new_ringbufferSize-1] = 0

	if old_ringbuffer != nil {
		copy(s.ringbuffer, old_ringbuffer[:uint(s.pos)])
	}

	s.ringbufferSize = s.new_ringbufferSize
	s.ringbufferMask = s.new_ringbufferSize - 1
	s.ringbufferEnd = s.ringbuffer[s.ringbufferSize:]

	return true
}

func copyUncompressedBlockToOutput(
	available_out *uint,
	next_out *[]byte,
	total_out *uint,
	s *Reader,
) int {
	/* TODO: avoid allocation for single uncompressed block. */
	if !ensureRingBuffer(s) {
		return decoderErrorAllocRingBuffer1
	}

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
				result := writeRingBuffer(s, available_out, next_out, total_out, false)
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

/* Precondition: s->distanceCode < 0. */
func readDistanceInternal(safe int, s *Reader, br *common.BitReader) bool {
	var distval int
	var memento common.BitReaderState
	var distance_tree []common.HuffmanCode = []common.HuffmanCode(s.distanceHGroup.HTrees[s.distHtreeIndex])
	if safe == 0 {
		s.distanceCode = int(readSymbol(distance_tree, br))
	} else {
		var code uint32
		br.SaveState(&memento)
		if !safeReadSymbol(distance_tree, br, &code) {
			return false
		}

		s.distanceCode = int(code)
	}

	/* Convert the distance code to the actual distance by possibly
	   looking up past distances from the s->ringbuffer. */
	s.distanceContext = 0

	if s.distanceCode&^0xF == 0 {
		takeDistanceFromRingBuffer(s)
		s.blockLength[2]--
		return true
	}

	distval = s.distanceCode - int(s.numDirectDistanceCodes)
	if distval >= 0 {
		var nbits uint32
		var postfix int
		var offset int
		if safe == 0 && (s.distancePostfixBits == 0) {
			nbits = (uint32(distval) >> 1) + 1
			offset = ((2 + (distval & 1)) << nbits) - 4
			s.distanceCode = int(s.numDirectDistanceCodes) + offset + int(br.ReadBits(nbits))
		} else {
			/* This branch also works well when s->distancePostfixBits == 0. */
			var bits uint32
			postfix = distval & s.distancePostfixMask
			distval >>= s.distancePostfixBits
			nbits = (uint32(distval) >> 1) + 1
			if safe != 0 {
				if !safeReadBitsMaybeZero(br, nbits, &bits) {
					s.distanceCode = -1 /* Restore precondition. */
					br.RestoreState(&memento)
					return false
				}
			} else {
				bits = br.ReadBits(nbits)
			}

			offset = ((2 + (distval & 1)) << nbits) - 4
			s.distanceCode = int(s.numDirectDistanceCodes) + ((offset + int(bits)) << s.distancePostfixBits) + postfix
		}
	}

	s.distanceCode = s.distanceCode - common.NumDistanceShortCodes + 1
	s.blockLength[2]--
	return true
}

func readDistance(s *Reader, br *common.BitReader) {
	readDistanceInternal(0, s, br)
}

func safeReadDistance(s *Reader, br *common.BitReader) bool {
	return readDistanceInternal(1, s, br)
}

// The fast path has enough input for the full command. Read both
// lengths from one bit window unless their extra bits exceed 32.
func readCommand(s *Reader, br *common.BitReader, insert *int) {
	cmd := kCmdLut[readSymbol(s.htreeCommand, br)]
	ni, nc := uint32(cmd.InsertLenExtraBits), uint32(cmd.CopyLenExtraBits)
	var ins, copyExtra uint32
	if n := ni + nc; n <= 32 {
		br.FillBitWindow(n)
		bits := uint32(br.GetBitsUnmasked())
		br.DropBits(n)
		ins, copyExtra = bits&common.BitMask(ni), (bits>>ni)&common.BitMask(nc)
	} else {
		ins, copyExtra = br.ReadBits(ni), br.ReadBits(nc)
	}
	s.applyCommand(cmd, ins, copyExtra, insert)
}

func safeReadCommand(s *Reader, br *common.BitReader, insert *int) bool {
	var saved common.BitReaderState
	br.SaveState(&saved)
	var code, ins, copyExtra uint32
	if !safeReadSymbol(s.htreeCommand, br, &code) {
		return false
	}
	cmd := kCmdLut[code]
	if !safeReadBitsMaybeZero(br, uint32(cmd.InsertLenExtraBits), &ins) ||
		!safeReadBitsMaybeZero(br, uint32(cmd.CopyLenExtraBits), &copyExtra) {
		br.RestoreState(&saved)
		return false
	}
	s.applyCommand(cmd, ins, copyExtra, insert)
	return true
}

func (s *Reader) applyCommand(cmd CmdLutElement, ins, copyExtra uint32, insert *int) {
	s.distanceCode = int(cmd.DistanceCode)
	s.distanceContext = int(cmd.Context)
	s.distHtreeIndex = s.dist_contextMapSlice[s.distanceContext]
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

func processCommandsInternal(safe int, s *Reader) int {
	var pos int = s.pos
	var i int = s.loopCounter
	var result int = decoderSuccess
	var br *common.BitReader = &s.br
	var hc []common.HuffmanCode

	ringbuffer := s.ringbuffer
	rSize := s.ringbufferSize
	mask := s.ringbufferMask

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
		var status int
		if safe != 0 {
			status = safeDecodeCommandBlockSwitch(s)
		} else {
			status = decodeCommandBlockSwitch(s)
		}
		if status != decoderSuccess {
			result = status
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
		readCommand(s, br, &i)
	}

	if i == 0 {
		goto CommandPostDecodeLiterals
	}

	s.metaBlockRemainingLen -= i

CommandInner:
	if safe != 0 {
		s.state = stateCommandInner
	}

	/* Read the literals in the command. */
	if s.trivialLiteralContext != 0 {
		var bits uint32
		var value uint32
		preloadSymbol(safe, s.literalHtree, br, &bits, &value)
		for {
			if !checkInputAmountMaybeSafe(safe, br, 28) { /* 162 bits + 7 bytes */
				s.state = stateCommandInner
				result = decoderNeedsMoreInput
				goto saveStateAndReturn
			}

			if s.blockLength[0] == 0 {
				var status int
				if safe != 0 {
					status = safeDecodeLiteralBlockSwitch(s)
				} else {
					status = decodeLiteralBlockSwitch(s)
				}
				if status != decoderSuccess {
					result = status
					goto saveStateAndReturn
				}

				preloadSymbol(safe, s.literalHtree, br, &bits, &value)
				if s.trivialLiteralContext == 0 {
					goto CommandInner
				}
			}

			if safe == 0 {
				ringbuffer[pos] = byte(readPreloadedSymbol(s.literalHtree, br, &bits, &value))
			} else {
				var literal uint32
				if !safeReadSymbol(s.literalHtree, br, &literal) {
					result = decoderNeedsMoreInput
					goto saveStateAndReturn
				}

				ringbuffer[pos] = byte(literal)
			}

			s.blockLength[0]--
			pos++
			if pos == rSize {
				s.state = stateCommandInnerWrite
				i--
				goto saveStateAndReturn
			}
			i--
			if i == 0 {
				break
			}
		}
	} else {
		var p1 byte = ringbuffer[(pos-1)&mask]
		var p2 byte = ringbuffer[(pos-2)&mask]
		for {
			var ctx byte
			if !checkInputAmountMaybeSafe(safe, br, 28) { /* 162 bits + 7 bytes */
				s.state = stateCommandInner
				result = decoderNeedsMoreInput
				goto saveStateAndReturn
			}

			if s.blockLength[0] == 0 {
				var status int
				if safe != 0 {
					status = safeDecodeLiteralBlockSwitch(s)
				} else {
					status = decodeLiteralBlockSwitch(s)
				}
				if status != decoderSuccess {
					result = status
					goto saveStateAndReturn
				}

				if s.trivialLiteralContext != 0 {
					goto CommandInner
				}
			}

			ctx = common.GetContext(p1, p2, s.contextLookup)
			hc = []common.HuffmanCode(s.literalHGroup.HTrees[s.contextMapSlice[ctx]])
			p2 = p1
			if safe == 0 {
				p1 = byte(readSymbol(hc, br))
			} else {
				var literal uint32
				if !safeReadSymbol(hc, br, &literal) {
					result = decoderNeedsMoreInput
					goto saveStateAndReturn
				}

				p1 = byte(literal)
			}

			ringbuffer[pos] = p1
			s.blockLength[0]--
			pos++
			if pos == rSize {
				s.state = stateCommandInnerWrite
				i--
				goto saveStateAndReturn
			}
			i--
			if i == 0 {
				break
			}
		}
	}

	if s.metaBlockRemainingLen <= 0 {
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
			var status int
			if safe != 0 {
				status = safeDecodeDistanceBlockSwitch(s)
			} else {
				status = decodeDistanceBlockSwitch(s)
			}
			if status != decoderSuccess {
				result = status
				goto saveStateAndReturn
			}
		}

		if safe != 0 {
			if !safeReadDistance(s, br) {
				result = decoderNeedsMoreInput
				goto saveStateAndReturn
			}
		} else {
			readDistance(s, br)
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
					len = common.TransformDictionaryWord(ringbuffer[pos:], word, int(len), trans, transform_idx)
				}

				pos += int(len)
				s.metaBlockRemainingLen -= int(len)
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
		var src_start int = (pos - s.distanceCode) & mask
		copy_dst := ringbuffer[pos:]
		copy_src := ringbuffer[src_start:]
		var dst_end int = pos + i
		var src_end int = src_start + i

		/* Update the recent distances cache. */
		s.distRb[s.distRbIdx&3] = s.distanceCode

		s.distRbIdx++
		s.metaBlockRemainingLen -= i

		/* There are 32+ bytes of slack in the ring-buffer allocation.
		   Also, we have 16 short codes, that make these 16 bytes irrelevant
		   in the ring-buffer. Let's copy over them as a first guess. */
		copy(copy_dst, copy_src[:16])

		if src_end > pos && dst_end > src_start {
			/* Regions intersect. */
			goto CommandPostWrapCopy
		}

		if dst_end >= rSize || src_end >= rSize {
			/* At least one region wraps. */
			goto CommandPostWrapCopy
		}

		pos += i
		if i > 16 {
			if i > 32 {
				copy(copy_dst[16:], copy_src[16:][:uint(i-16)])
			} else {
				/* This branch covers about 45% cases.
				   Fixed size short copy allows more compiler optimizations. */
				copy(copy_dst[16:], copy_src[16:][:16])
			}
		}
	}

	if s.metaBlockRemainingLen <= 0 {
		/* Next metablock, if any. */
		s.state = stateMetablockDone

		goto saveStateAndReturn
	} else {
		goto CommandBegin
	}
CommandPostWrapCopy:
	{
		var wrap_guard int = rSize - pos
		for {
			i--
			if i < 0 {
				break
			}
			ringbuffer[pos] = ringbuffer[(pos-s.distanceCode)&mask]
			pos++
			wrap_guard--
			if wrap_guard == 0 {
				s.state = stateCommandPostWrite2
				goto saveStateAndReturn
			}
		}
	}

	if s.metaBlockRemainingLen <= 0 {
		/* Next metablock, if any. */
		s.state = stateMetablockDone

		goto saveStateAndReturn
	} else {
		goto CommandBegin
	}

saveStateAndReturn:
	s.pos = pos
	s.loopCounter = i
	return result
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
func decoderDecompressStream(
	s *Reader,
	available_in *uint,
	next_in *[]byte,
	available_out *uint,
	next_out *[]byte,
) int {
	var result int = decoderSuccess
	var br *common.BitReader = &s.br

	/* Do not try to process further in a case of unrecoverable error. */
	if int(s.errorCode) < 0 {
		return decoderResultError
	}

	if *available_out != 0 && (next_out == nil || *next_out == nil) {
		return saveErrorCode(s, decoderErrorInvalidArguments)
	}

	if *available_out == 0 {
		next_out = nil
	}
	if s.bufferLength == 0 { /* Just connect bit reader to input stream. */
		br.InputLen = *available_in
		br.Input = *next_in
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
					var intermediate_result int = writeRingBuffer(s, available_out, next_out, nil, true)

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

						br.InputLen = *available_in
						br.Input = *next_in
						br.BytePos = 0
						continue
					} else if *available_in != 0 {
						/* Not enough data in buffer, but can take one more byte from
						   input stream. */
						result = decoderSuccess

						if s.bufferLength >= uint32(len(s.buffer.u8)) {
							/* A read that keeps requesting bytes without completing
							   must fail instead of overrunning this staging buffer. */
							return saveErrorCode(s, decoderErrorUnreachable)
						}
						s.buffer.u8[s.bufferLength] = (*next_in)[0]
						s.bufferLength++
						br.InputLen = uint(s.bufferLength)
						*next_in = (*next_in)[1:]
						(*available_in)--

						/* Retry with more data in buffer. */
						continue
					}

					/* Can't finish reading and no more input. */
					break
					/* Input stream doesn't contain enough input. */
				} else {
					/* Copy tail to internal buffer and return. */
					*next_in = br.Input[br.BytePos:]

					*available_in = br.InputLen - br.BytePos
					for *available_in != 0 {
						if s.bufferLength >= uint32(len(s.buffer.u8)) {
							/* A read that keeps requesting bytes without completing
							   must fail instead of overrunning this staging buffer. */
							return saveErrorCode(s, decoderErrorUnreachable)
						}
						s.buffer.u8[s.bufferLength] = (*next_in)[0]
						s.bufferLength++
						*next_in = (*next_in)[1:]
						(*available_in)--
					}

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

				*available_in = br.InputLen - br.BytePos
				*next_in = br.Input[br.BytePos:]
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
				s.blockTypeTrees = make([]common.HuffmanCode, neededTrees)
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
			result = copyUncompressedBlockToOutput(available_out, next_out, nil, s)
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
				) {
					allocation_success = false
				}

				if !decoderHuffmanTreeGroupInit(
					s,
					&s.insertCopyHGroup,
					common.NumCommandSymbols,
					common.NumCommandSymbols,
					s.numBlockTypes[1],
				) {
					allocation_success = false
				}

				if !decoderHuffmanTreeGroupInit(
					s,
					&s.distanceHGroup,
					num_distanceCodes,
					maxDistSymbol,
					s.numDistHtrees,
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
			var hgroup *common.HuffmanTreeGroup = nil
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

			result = HuffmanTreeGroupDecode(hgroup, s)
			if result != decoderSuccess {
				break
			}
			s.loopCounter++
			if s.loopCounter >= 3 {
				prepareLiteralDecoding(s)
				s.dist_contextMapSlice = s.distContextMap
				s.htreeCommand = []common.HuffmanCode(s.insertCopyHGroup.HTrees[0])
				if !ensureRingBuffer(s) {
					result = decoderErrorAllocRingBuffer2
					break
				}

				s.state = stateCommandBegin
			}

		case stateCommandBegin,
			stateCommandInner,
			stateCommandPostDecodeLiterals,
			stateCommandPostWrapCopy:
			result = processCommands(s)

			if result == decoderNeedsMoreInput {
				result = safeProcessCommands(s)
			}

		case stateCommandInnerWrite, stateCommandPostWrite1, stateCommandPostWrite2:
			result = writeRingBuffer(s, available_out, next_out, nil, false)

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
				*available_in = br.InputLen - br.BytePos
				*next_in = br.Input[br.BytePos:]
			}

			s.state = stateDone
			fallthrough

		case stateDone:
			if s.ringbuffer != nil {
				result = writeRingBuffer(s, available_out, next_out, nil, true)
				if result != decoderSuccess {
					break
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

func decoderGetErrorCode(s *Reader) int {
	return int(s.errorCode)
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
	case decoderErrorAllocRingBuffer1:
		return "RING_BUFFER_1"
	case decoderErrorAllocRingBuffer2:
		return "RING_BUFFER_2"
	case decoderErrorAllocBlockTypeTrees:
		return "BLOCK_TYPE_TREES"
	case decoderErrorUnreachable:
		return "UNREACHABLE"
	default:
		return "INVALID"
	}
}
