package encoder

import (
	"bytes"
	"testing"
)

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
