package decoder

import (
	"testing"

	"github.com/nijaru/brotli/internal/common"
)

func TestCommandExtraBits(t *testing.T) {
	// A single-symbol tree isolates the extra bits for every length pair.
	tree := make([]common.HuffmanCode, 1<<huffmanTableBits)
	var s Reader
	s.htreeCommand = tree
	s.dist_contextMapSlice = []byte{0, 1, 2, 3}
	input := []byte{0x26, 0xb5, 0x5f, 0xc3, 0x1a, 0x48, 0xe3, 0x91}
	for code := range kCmdLut {
		for i := range tree {
			tree[i].Value = uint16(code)
		}
		for _, pos := range []uint32{0, 17, 31, 32, 48, 63} {
			fast := common.BitReader{Val: 0xf68a97bd3512ce04, BitPos: pos, Input: input, InputLen: uint(len(input))}
			slow := fast
			s.blockLength[1] = 2
			var got, want int
			readCommand(&s, &fast, &got)
			copyLen := s.copyLength
			if !safeReadCommand(&s, &slow, &want) {
				t.Fatalf("command %d at %d: unexpected short input", code, pos)
			}
			if got != want || copyLen != s.copyLength || fast.BytePos*8+uint(fast.BitPos) != slow.BytePos*8+uint(slow.BitPos) {
				t.Fatalf("command %d at %d: fast and safe length decoding differ", code, pos)
			}
		}
	}
}

func TestRejectsBlockSwitchWhenOneTypeIsDeclared(t *testing.T) {
	var s Reader
	s.numBlockTypes = [3]uint32{1, 1, 1}

	for _, safe := range []int{0, 1} {
		for treeType := 0; treeType < 3; treeType++ {
			if got := decodeBlockTypeAndLength(safe, &s, treeType); got != decoderErrorFormatBlockSwitch {
				t.Fatalf("decodeBlockTypeAndLength(safe=%d, tree=%d) = %d, want %d",
					safe, treeType, got, decoderErrorFormatBlockSwitch)
			}
		}
	}
}

func TestBlockSwitchErrorPropagates(t *testing.T) {
	var s Reader
	s.numBlockTypes = [3]uint32{1, 1, 1}

	for name, decode := range map[string]func(*Reader) int{
		"literal":   decodeLiteralBlockSwitch,
		"command":   decodeCommandBlockSwitch,
		"distance":  decodeDistanceBlockSwitch,
		"safe-lit":  safeDecodeLiteralBlockSwitch,
		"safe-cmd":  safeDecodeCommandBlockSwitch,
		"safe-dist": safeDecodeDistanceBlockSwitch,
	} {
		if got := decode(&s); got != decoderErrorFormatBlockSwitch {
			t.Fatalf("%s returned %d, want %d", name, got, decoderErrorFormatBlockSwitch)
		}
	}
}
