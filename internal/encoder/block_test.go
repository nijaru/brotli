package encoder

import (
	"bytes"
	"testing"
)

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
