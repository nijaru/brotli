package decoder

import (
	"bytes"
	"testing"

	"github.com/nijaru/brotli/internal/common"
)

func TestCommandExtraBits(t *testing.T) {
	// A single-symbol tree isolates the extra bits for every length pair.
	tree := make([]common.HuffmanCode, 1<<huffmanTableBits)
	var s Reader
	s.htreeCommand = tree
	s.setDistanceContextMap([]byte{0, 1, 2, 3})
	input := []byte{0x26, 0xb5, 0x5f, 0xc3, 0x1a, 0x48, 0xe3, 0x91}
	for code := range common.CommandPrefixes {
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

func TestLiteralPairs(t *testing.T) {
	// All ones select a 15-bit symbol through the secondary table.
	// Two lookups must fit even at the last bit position before refill.
	table := new(literalTree)
	table[255] = common.HuffmanCode{Bits: 15, Value: 1}
	table[383] = common.HuffmanCode{Bits: 7, Value: 'x'}
	input := bytes.Repeat([]byte{0xff}, 64)
	for _, start := range []uint32{0, 1, 30, 31, 32, 63, 64} {
		for n := 2; n <= 7; n++ {
			for _, size := range []int{n, n + 1} {
				var s Reader
				s.br = common.BitReader{Val: ^uint64(0), BitPos: start, Input: input, InputLen: uint(len(input))}
				s.state = stateCommandInner
				s.loopCounter = n
				s.blockLength[0] = uint32(n)
				s.trivialLiteralContext = 1
				s.literalHtree = table
				s.ringbuffer = make([]byte, size)
				s.ringbufferSize = size
				if result := processCommands(&s); result != decoderSuccess {
					t.Fatalf("result %d", result)
				}
				want := stateMetablockDone
				if size == n {
					want = stateCommandInnerWrite
				}
				consumed := s.br.BytePos*8 + uint(s.br.BitPos) - uint(start)
				if s.state != want || s.pos != n || s.loopCounter != 0 || s.blockLength[0] != 0 || consumed != uint(n*15) || !bytes.Equal(s.ringbuffer[:n], bytes.Repeat([]byte{'x'}, n)) {
					t.Fatalf("start %d, %d literals, %d bytes: state=%d pos=%d bits=%d", start, n, size, s.state, s.pos, consumed)
				}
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

	for safe := range 2 {
		for alphabet := range 3 {
			if got := s.switchBlock(safe, alphabet); got != decoderErrorFormatBlockSwitch {
				t.Fatalf("safe=%d alphabet=%d: got %d, want %d", safe, alphabet, got, decoderErrorFormatBlockSwitch)
			}
		}
	}
}

func TestFastCommandTableSwitch(t *testing.T) {
	// Switch from short codes to secondary tables and back. The same
	// 8-bit root must populate (or invalidate) every 10-bit entry.
	var s Reader
	tree := make([]common.HuffmanCode, 264)
	for _, depth := range []byte{8, 9, 10, 11, 0, 8} {
		tree[0] = common.HuffmanCode{Bits: depth, Value: 256}
		for i := range 8 {
			tree[256+i] = common.HuffmanCode{Bits: max(depth, 9) - 8, Value: uint16(i)}
		}
		s.setCommandTree(tree)
		for i := 0; i < fastCmdSize; i += 256 {
			var want commandEntry
			if depth > 0 && depth <= fastCmdBits {
				symbol, width := lookupSymbol(uint32(i), tree)
				want = makeCommandEntry(symbol, width)
			}
			if s.fastCmd[i] != want {
				t.Fatalf("depth %d entry %d: got %+v, want %+v", depth, i, s.fastCmd[i], want)
			}
		}
	}
}

func TestFastCommandTable(t *testing.T) {
	tree := make([]common.HuffmanCode, 256)
	for i := range tree {
		tree[i] = common.HuffmanCode{Bits: 8, Value: uint16(i)}
	}
	input := make([]byte, 64)
	for i := range input {
		input[i] = byte(i*37 + 11)
	}
	var fast Reader
	fast.setCommandTree(tree)
	fast.setDistanceContextMap([]byte{0, 1, 2, 3})
	slow := fast
	slow.fastCmd = [fastCmdSize]commandEntry{}
	for code := range 256 {
		for bitPos := range uint32(8) {
			val := (uint64(code) | 0xf68a97bd3512ce00) << bitPos
			a := common.BitReader{Val: val, BitPos: bitPos, Input: input, InputLen: uint(len(input))}
			b := a
			var got, want int
			readCommand(&fast, &a, &got)
			readCommand(&slow, &b, &want)
			if got != want || fast.copyLength != slow.copyLength || fast.distanceCode != slow.distanceCode ||
				a.BytePos*8+uint(a.BitPos) != b.BytePos*8+uint(b.BitPos) {
				t.Fatalf("code %d bit %d: fast %d/%d, slow %d/%d", code, bitPos, got, fast.copyLength, want, slow.copyLength)
			}
		}
	}
}
