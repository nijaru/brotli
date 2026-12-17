package decoder

import (
	"encoding/binary"
	"testing"

	"github.com/nijaru/brotli/internal/common"
)

func TestDistanceWindow(t *testing.T) {
	// The maximum 15-bit prefix leaves exactly 17 usable bits in the
	// fast lookup word. Exercise both sides of that cutoff and all postfix
	// widths against the encoder as well as the resumable decoder.
	var s Reader
	tree := make([]common.HuffmanCode, 256+128)
	tree[0] = common.HuffmanCode{Bits: 15, Value: 256}
	s.distanceHGroup.HTrees = [][]common.HuffmanCode{tree}
	for postfix := uint(0); postfix <= 3; postfix++ {
		for _, direct := range []uint{0, 15 << postfix} {
			s.distancePostfixBits = uint32(postfix)
			s.distancePostfixMask = 1<<postfix - 1
			s.numDirectDistanceCodes = uint32(common.NumDistanceShortCodes + direct)
			for _, distance := range []uint{1, 2, 17, 131, 1025, 1<<18 + 217, 1<<19 + 217, 1<<20 + 217, 1<<26 + 193} {
				var code uint16
				var extra uint32
				common.PrefixEncodeCopyDistance(distance+common.NumDistanceShortCodes-1, direct, postfix, &code, &extra)
				tree[256] = common.HuffmanCode{Bits: 7, Value: code & 1023}
				for _, pos := range []uint32{0, 31, 32, 56, 63} {
					var tail [8]byte
					word := uint64(extra) << 15
					binary.LittleEndian.PutUint64(tail[:], word>>(64-pos))
					fast := common.BitReader{Val: word << pos, BitPos: pos, Input: tail[:], InputLen: 8}
					slow := fast
					s.blockLength[2] = 2
					readDistance(&s, &fast)
					got := s.distanceCode
					if !safeReadDistance(&s, &slow) || got != int(distance) || s.distanceCode != got || s.blockLength[2] != 0 || fast.BytePos*8+uint(fast.BitPos) != uint(pos)+15+uint(code>>10) || slow.BytePos*8+uint(slow.BitPos) != fast.BytePos*8+uint(fast.BitPos) {
						t.Fatalf("postfix %d direct %d at bit %d: distance %d, fast %d, resumable %d", postfix, direct, pos, distance, got, s.distanceCode)
					}
				}
			}
		}
	}
}
