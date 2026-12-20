package encoder

import (
	"testing"

	"github.com/nijaru/brotli/internal/common"
)

func TestLiteralPairsAcrossBlocks(t *testing.T) {
	// The first pair wraps the ring. An odd literal then finishes block
	// zero, so the second pair needs both a new block and the old context.
	input := []byte("abcdefgh")
	lut := common.GetContextLUT(0)
	cmd := Command{Insert_len_: 5, Copy_len_: 2, Cmd_prefix_: CombineLengthCodes(5, 0, true)}
	for _, mapped := range []bool{false, true} {
		var contexts []uint32
		if mapped {
			contexts = make([]uint32, 128)
			for i := range contexts {
				contexts[i] = uint32(i/64*2 + i%2)
			}
		}
		lit := blockEncoder{histogram_length_: 256, block_len_: 3, block_types_: []byte{0, 1}, block_lengths_: []uint32{3, 2}, depths_: make([]byte, 1024), bits_: make([]uint16, 1024)}
		for i := range lit.bits_ {
			lit.depths_[i], lit.bits_[i] = 10, uint16(i)
		}
		cmds := blockEncoder{block_len_: 1, depths_: make([]byte, 128), bits_: make([]uint16, 128)}
		var got, want [24]byte
		n := emitCommands(input, 7, 7, 'g', 'f', lut, []Command{cmd}, &lit, &cmds, &blockEncoder{}, contexts, nil, 3, got[:])
		ix := uint(3)
		for i, c := range []byte("habcd") {
			if i == 3 {
				storeBlockSwitch(&blockSplitCode{}, 2, 1, false, &ix, want[:])
			}
			table := i / 3
			if mapped {
				table = table*2 + int(input[(6+i)&7]&1)
			}
			WriteBits(10, uint64(table*256+int(c)), &ix, want[:])
		}
		if got != want || n != ix || lit.block_len_ != 0 || lit.block_ix_ != 1 {
			t.Fatalf("mapped %t: got %x (%d bits), want %x (%d bits)", mapped, got, n, want, ix)
		}
	}
}

func TestCommandExtra(t *testing.T) {
	// Check the shared decoding table against the encoder's length classes,
	// including both implicit-distance groups and the largest 48-bit pair.
	var seen [common.NumCommandSymbols]bool
	for ins := range uint16(24) {
		for copyCode := range uint16(24) {
			for _, implicit := range []bool{false, true} {
				prefix := CombineLengthCodes(ins, copyCode, implicit)
				seen[prefix] = true
				p := common.CommandPrefixes[prefix]
				if (p.DistanceCode == 0) != (implicit && ins < 8 && copyCode < 16) || p.Context != byte(min(copyCode, 3)) {
					t.Fatalf("prefix %d: unexpected distance or context: %+v", prefix, p)
				}
				ni, nc := GetInsertExtra(ins), GetCopyExtra(copyCode)
				di, dc := uint32(1)<<ni-1, uint32(1)<<nc-1
				cmd := Command{Cmd_prefix_: prefix, Insert_len_: GetInsertBase(ins) + di, Copy_len_: GetCopyBase(copyCode) + dc}
				n, bits := commandExtra(&cmd)
				if n != uint(ni+nc) || bits != uint64(di)|uint64(dc)<<ni {
					t.Fatalf("prefix %d: %d bits, value %x", prefix, n, bits)
				}
			}
		}
	}
	for i, ok := range seen {
		if !ok {
			t.Fatalf("uncovered prefix %d", i)
		}
	}
}

func TestStorePrefix(t *testing.T) {
	for depth := uint(0); depth <= 15; depth++ {
		code := uint16(1)<<depth - 1
		e := blockEncoder{depths_: []byte{byte(depth)}, bits_: []uint16{code}}
		for extra := uint(0); extra <= 48; extra++ {
			value := uint64(0xa6c05732efba) & (1<<extra - 1)
			for offset := range uint(8) {
				var got, want [24]byte
				got[0], want[0] = 1<<offset-1, 1<<offset-1
				a, b := offset, offset
				e.storePrefix(0, extra, value, &a, got[:])
				WriteBits(depth, uint64(code), &b, want[:])
				WriteBits(extra, value, &b, want[:])
				if a != b || got != want {
					t.Fatalf("depth %d extra %d offset %d", depth, extra, offset)
				}
			}
		}
	}
}
