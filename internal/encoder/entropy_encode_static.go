package encoder

import "github.com/nijaru/brotli/internal/common"

var codeLengthDepth = [18]byte{4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 5, 5, 0, 4, 4}
var codeLengthBits = [18]uint32{0, 8, 4, 12, 2, 10, 6, 14, 1, 9, 5, 13, 3, 15, 31, 0, 11, 7}

func StoreStaticCodeLengthCode(pos *uint, dst []byte) {
	WriteBits(40, 0x0000FF55555554, pos, dst)
}

type repeatCode struct {
	bits  uint32
	width uint8
}

// The fast literal tree uses a fixed code for each code length. Prepack
// each possible run so the entire run can be written in one store.
var zeroRuns = repeatCodes(common.RepeatZeroCodeLength, 3)
var nonzeroRuns = repeatCodes(common.RepeatPreviousCodeLength, 2)

func repeatCodes(symbol, extra int) [common.NumLiteralSymbols + 1]repeatCode {
	var runs [common.NumLiteralSymbols + 1]repeatCode
	width := int(codeLengthDepth[symbol])
	base := 1 << extra
	for n := 3; n < len(runs); n++ {
		// A repeat extends the prior count r to (r-2)*base + 3 + digit.
		var prefix repeatCode
		if n-3 >= base {
			prefix = runs[2+(n-3)/base]
		}
		digit := (n - 3) % base
		code := codeLengthBits[symbol] | uint32(digit)<<width
		runs[n] = repeatCode{prefix.bits | code<<prefix.width, prefix.width + uint8(width+extra)}
	}
	if symbol == common.RepeatZeroCodeLength {
		// A zero has a four-bit code of 0. For eleven zeros, a literal
		// followed by a run of ten is shorter than two repeat codes.
		runs[1].width, runs[2].width = 4, 8
		runs[11] = repeatCode{runs[10].bits << 4, runs[10].width + 4}
	}
	return runs
}
