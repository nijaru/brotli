package decoder

import "testing"

func TestReleaseBorrowedTables(t *testing.T) {
	var r Reader
	tree := new(literalTree)
	r.literalHtree, r.literalContextTables[63] = tree, tree
	r.htreeCommand, r.next = tree[:], tree[:]
	r.ensureReadBuf()
	r.br.Input = r.buf
	releaseStreamWorkspace(&r)
	releaseReadBuf(&r)
	if r.literalHtree != nil || r.literalContextTables[63] != nil || r.htreeCommand != nil || r.next != nil || r.br.Input != nil {
		t.Fatal("released workspace still referenced")
	}
}

func TestDiscardRingOwner(t *testing.T) {
	var r Reader
	for _, size := range []int{4096, maxPooledRingBuffer + 1} {
		r.ringbuffer = make([]byte, size)
		r.ringBufferPooled = &pooledRingBuffer{buf: r.ringbuffer}
		if size <= maxPooledRingBuffer {
			r.SetMaxWindowBits(10)
		} else {
			r.ResetBytes(nil)
		}
		if r.ringbuffer != nil || r.ringBufferPooled != nil {
			t.Fatalf("retained %d-byte ring", size)
		}
	}
}

func TestPoolableRingBufferCoversTwoMiBWindowWithSlack(t *testing.T) {
	twoMiBWithSlack := (2 << 20) + int(kRingBufferWriteAheadSlack)
	for _, tt := range []struct {
		size int
		want bool
	}{
		{0, false},
		{-1, false},
		{1024, true},
		{twoMiBWithSlack, true},
		{twoMiBWithSlack + 1, false},
	} {
		if got := poolableRingBuffer(tt.size); got != tt.want {
			t.Errorf("poolableRingBuffer(%d) = %v, want %v", tt.size, got, tt.want)
		}
	}
}
