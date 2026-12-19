package encoder

import (
	"testing"

	"github.com/nijaru/brotli/internal/common"
)

func mixedSplitInput() ([]Command, []byte) {
	cmds := make([]Command, 16384)
	data := make([]byte, 1<<16)
	for i := range cmds {
		group := (i / 128) % 4
		data[4*i] = byte(group*64 + i%11)
		cmds[i] = Command{Insert_len_: 1, Copy_len_: 3, Cmd_prefix_: uint16(128 + group*100 + i%7), Dist_prefix_: uint16(group*12 + i%5)}
	}
	return cmds, data
}

func TestMixedBlockSplit(t *testing.T) {
	cmds, data := mixedSplitInput()
	mb := new(MetaBlockSplit)
	for _, n := range []int{16384, 19, 16384} {
		SplitBlock(cmds[:n], data, 0, uint(len(data)-1), &common.EncoderParams{Quality: 11}, mb)
		for _, s := range []*BlockSplit{&mb.Literal_split, &mb.Command_split, &mb.Distance_split} {
			if s.Num_blocks != uint((n+127)/128) || s.Num_types != min(4, s.Num_blocks) {
				t.Fatalf("size %d: got %d blocks and %d types", n, s.Num_blocks, s.Num_types)
			}
			for i := range s.Num_blocks {
				if s.Types[i] != byte(i%4) || s.Lengths[i] != uint32(min(n, 128)) {
					t.Fatalf("block %d: type %d length %d", i, s.Types[i], s.Lengths[i])
				}
			}
			InitBlockSplit(s)
		}
	}
}

// Compare the compact run traceback against explicit per-model transitions.
func TestSplitPath(t *testing.T) {
	const n = 4096
	for _, k := range []int{2, 7, 50, maxSplitModels} {
		data := make([]byte, n)
		costs := make([]float64, k*k)
		seed := uint32(42)
		for i := range data {
			data[i] = byte((i/17 + int(myRand(&seed)%3)) % k)
		}
		for i := range costs {
			costs[i] = float64(myRand(&seed) % 9)
		}
		running := make([]float64, k)
		switches := make([]bool, n*k)
		want := make([]byte, n)
		for i, s := range data {
			best := 1e99
			for j := range running {
				running[j] += costs[int(s)*k+j]
				if running[j] < best {
					best, want[i] = running[j], byte(j)
				}
			}
			limit := 10.0
			if i < 2000 {
				limit *= 0.77 + 0.07*float64(i)/2000
			}
			for j := range running {
				running[j] -= best
				if running[j] >= limit {
					running[j] = limit
					switches[i*k+j] = true
				}
			}
		}
		blocks := 1
		for i := n - 2; i >= 0; i-- {
			if switches[i*k+int(want[i+1])] {
				blocks++
			} else {
				want[i] = want[i+1]
			}
		}
		got := make([]byte, n)
		if b := findSplitPath(data, got, k, costs, 10, make([]uint32, n)); b != blocks {
			t.Fatalf("%d models: got %d blocks, want %d", k, b, blocks)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%d models at %d: got %d, want %d", k, i, got[i], want[i])
			}
		}
	}
}

func TestSplitWorkspaceTrim(t *testing.T) {
	w := splitWorkspace{starts: make([]uint32, 512<<10+1)}
	w.trim()
	if w.starts != nil {
		t.Fatal("oversized traceback retained")
	}
}

func BenchmarkMixedBlockSplit(b *testing.B) {
	cmds, data := mixedSplitInput()
	mb := new(MetaBlockSplit)
	b.ReportAllocs()
	for b.Loop() {
		InitBlockSplit(&mb.Literal_split)
		InitBlockSplit(&mb.Command_split)
		InitBlockSplit(&mb.Distance_split)
		SplitBlock(cmds, data, 0, uint(len(data)-1), &common.EncoderParams{Quality: 11}, mb)
	}
}

func TestSplitModelCostsUseFractionalLogTotals(t *testing.T) {
	const k, alphabet = 2, 8
	counts := make([]uint32, k*alphabet)
	totals := []uint{1000, 3000}
	counts[0*alphabet+1] = 1000
	counts[1*alphabet+2] = 3000
	costs := make([]float64, k*alphabet)
	fillSplitModelCosts(costs, counts, totals, k, alphabet)
	if got, want := costs[1*k+0], common.FastLog2(1000)-bitCost(1000); got != want {
		t.Fatalf("present cost %v, want %v", got, want)
	}
	if got, want := costs[1*k+1], common.FastLog2(3000)-bitCost(0); got != want {
		t.Fatalf("missing cost %v, want %v", got, want)
	}
}
