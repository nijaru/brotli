package encoder

import (
	"testing"

	"github.com/nijaru/brotli/internal/common"
)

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
