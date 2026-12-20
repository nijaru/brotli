package decoder

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/nijaru/brotli/internal/common"
)

// Resume immediately before an explicit distance so both the table and
// fallback paths must finish a copy in the fast loop, not the generic one.
func TestFastDistanceCopy(t *testing.T) {
	const pos, size = 128, 256
	var s Reader
	s.numBlockTypes = [3]uint32{1, 1, 1}
	s.ringbufferSize, s.maxBackwardDistance = size, size
	s.ringbuffer = make([]byte, size+kRingBufferWriteAheadSlack)
	for i := range pos {
		s.ringbuffer[i] = byte(i * 71)
	}
	s.numDirectDistanceCodes = common.NumDistanceShortCodes
	tree := make([]common.HuffmanCode, 256)
	s.distanceHGroup.HTrees = [][]common.HuffmanCode{tree}
	s.fastDist = make([]fastDistEntry, 256)
	input := make([]byte, 1024)
	for postfix := uint(0); postfix <= 3; postfix++ {
		s.distancePostfixBits = uint32(postfix)
		s.distancePostfixMask = 1<<postfix - 1
		for _, n := range []int{15, 16, 17, 31, 32, 33} {
			for _, d := range []int{n, n + 1, 97} {
				var code uint16
				var extra uint32
				common.PrefixEncodeCopyDistance(uint(d)+common.NumDistanceShortCodes-1, 0, postfix, &code, &extra)
				tree[0] = common.HuffmanCode{Bits: 8, Value: code & 1023}
				binary.LittleEndian.PutUint32(input, extra<<8)
				for _, cached := range []bool{false, true} {
					clear(s.ringbuffer[pos:])
					s.br = common.BitReader{BitPos: 64, Input: input, InputLen: uint(len(input))}
					s.numDistHtrees = 1
					if !cached {
						s.numDistHtrees = 0
					}
					prepareDistanceFast(&s)
					if (s.fastDistByContext[0] != nil) != cached {
						t.Fatal("wrong distance path")
					}
					s.state, s.pos = stateCommandPostDecodeLiterals, pos
					s.distanceCode, s.distanceContext = -1, 0
					s.copyLength, s.metaBlockRemainingLen = n, n
					s.blockLength[2] = 1
					result, handled := processCommandsFast(&s)
					if !handled || result != decoderSuccess || s.pos != pos+n || s.distanceCode != d ||
						!bytes.Equal(s.ringbuffer[pos:pos+n], s.ringbuffer[pos-d:pos-d+n]) {
						t.Fatalf("postfix=%d copy=%d distance=%d cached=%v: handled=%v result=%d pos=%d distance=%d", postfix, n, d, cached, handled, result, s.pos, s.distanceCode)
					}
				}
			}
		}
	}
}

func TestFastDistanceRootWidth(t *testing.T) {
	// An eight-bit root and 24 extra bits fit exactly in the lookup word.
	// Larger fields must still go through the refill-capable decoder.
	var s Reader
	s.numDirectDistanceCodes = common.NumDistanceShortCodes
	s.numDistHtrees = 1
	tree := make([]common.HuffmanCode, 256)
	s.distanceHGroup.HTrees = [][]common.HuffmanCode{tree}
	s.fastDist = make([]fastDistEntry, 256)
	s.br.InputLen = 1024
	for postfix := uint32(0); postfix <= 3; postfix++ {
		s.distancePostfixBits = postfix
		s.distancePostfixMask = 1<<postfix - 1
		for n := 17; n <= 25; n++ {
			symbol := common.NumDistanceShortCodes + (2 * (n - 1) << postfix)
			tree[0] = common.HuffmanCode{Bits: 8, Value: uint16(symbol)}
			prepareDistanceFast(&s)
			var want fastDistEntry
			if n <= 24 {
				base, _ := s.distancePrefix(symbol)
				want = fastDistEntry{value: uint32(base), depth: 8, extraBits: byte(n), kind: 2}
			}
			if got := s.fastDist[0]; got != want {
				t.Fatalf("postfix %d, extra %d: got %+v, want %+v", postfix, n, got, want)
			}
		}
	}
}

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
