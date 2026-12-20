package encoder

import (
	"bytes"
	"math/rand"
	"testing"
)

func TestUncompressedBlockStorage(t *testing.T) {
	src := make([]byte, 256<<10)
	rand.New(rand.NewSource(51)).Read(src)
	for _, q := range []int{3, 6, 9, 10, 11} {
		var s State
		InitState(&s, NewPlan(q, 22, false))
		if got := s.EncodeBlock(nil, src); !bytes.Contains(got, src) {
			t.Fatalf("Q%d: expected a stored block", q)
		}
		if cap(s.Storage) > len(src)+1024 {
			t.Fatalf("Q%d retained %d bytes for a stored block", q, cap(s.Storage))
		}
	}
}

func TestSparseCommandStorage(t *testing.T) {
	// A large copy should not leave an input-sized command table in the pool.
	src := bytes.Repeat([]byte("abcdefg"), 40000)
	for _, q := range []int{3, 6, 9, 10, 11} {
		var s State
		InitState(&s, NewPlan(q, 22, false))
		if got := s.EncodeBlock(nil, src); len(got) == 0 || len(got) > 1024 {
			t.Fatalf("Q%d: unexpected compressed size %d", q, len(got))
		}
		if cap(s.Commands) > 256 {
			t.Fatalf("Q%d retained space for %d commands", q, cap(s.Commands))
		}
	}
}

func TestCompactIndexParity(t *testing.T) {
	// A reused encoder can already have wide positions. Its search order
	// must agree with a fresh encoder at the largest compact input size.
	src := make([]byte, 1<<16+1)
	for i := range src {
		src[i] = byte((i * i >> 9) ^ i)
	}
	copy(src[len(src)-4000:], src[200:4200])
	for q := 5; q <= 9; q++ {
		plan := NewPlan(q, 22, false)
		var fresh, reused State
		InitState(&reused, plan)
		reused.EncodeBlock(nil, src)
		InitState(&reused, plan)
		InitState(&fresh, plan)
		block := src[:1<<16]
		if !bytes.Equal(fresh.EncodeBlock(nil, block), reused.EncodeBlock(nil, block)) {
			t.Fatalf("Q%d: position width changed output", q)
		}
	}
}

func TestBufferedFinish(t *testing.T) {
	// Finishing an already buffered tail must give it the same last-block
	// semantics as a slice encode, without a second empty parser pass.
	for _, q := range []int{4, 5, 6, 7, 9, 10, 11} {
		plan := NewPlan(q, 22, false)
		var block, stream State
		for _, n := range []int{4096, 131077, 19} {
			if q >= 10 && n > 4096 {
				continue
			}
			const phrase = "a recurring prefix and a few other bytes\n"
			src := bytes.Repeat([]byte(phrase), n/len(phrase)+1)[:n]
			InitState(&block, plan)
			want := block.EncodeBlock(nil, src)
			InitState(&stream, plan)
			var dst bytes.Buffer
			stream.Dst = &dst
			p := src
			available := uint(n)
			if !CompressStream(&stream, OpProcess, &available, &p) || available != 0 {
				t.Fatal("write failed")
			}
			if got := stream.Ringbuffer_.Cur_size_; got != uint32(n) {
				t.Fatalf("Q%d: history %d, want %d", q, got, n)
			}
			if !CompressStream(&stream, OpFinish, &available, &p) || !bytes.Equal(dst.Bytes(), want) {
				t.Fatalf("Q%d size %d: finished stream differs from block", q, n)
			}
		}
	}
}

func TestBlockHistory(t *testing.T) {
	plan := NewPlan(6, 18, false)
	var s State
	for _, n := range []int{1<<16 + 1, 1<<18 - 1, 1 << 18, 1<<18 + 1, 17} {
		InitState(&s, plan)
		src := bytes.Repeat([]byte{'a'}, n)
		dst := make([]byte, 0, n+1024)
		got := s.EncodeBlock(dst, src)
		if len(got) == 0 || s.blockDst != nil {
			t.Fatalf("size %d: empty output or caller destination retained", n)
		}
		rb := &s.Ringbuffer_
		want := uint32(n)
		if want >= rb.Size_ {
			want = rb.Total_size_
		}
		if rb.Cur_size_ != want {
			t.Fatalf("size %d: history size %d, want %d", n, rb.Cur_size_, want)
		}
	}
}
