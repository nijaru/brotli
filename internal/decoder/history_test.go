package decoder

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/nijaru/brotli/internal/common"
)

func TestCopyHistory(t *testing.T) {
	// Compare every source, destination and span in a small ring with the
	// byte-at-a-time definition. Include wrap inside the initial period.
	const size = 64
	var initial [size]byte
	for i := range initial {
		initial[i] = byte(i)
	}
	for pos := range size {
		for d := 1; d <= size; d++ {
			for n := 0; n <= size-pos; n++ {
				got, want := initial, initial
				for i := pos; i < pos+n; i++ {
					want[i] = want[(i-d)&(size-1)]
				}
				copyHistory(got[:], pos, d, n)
				if got != want {
					t.Fatalf("position %d, distance %d, length %d", pos, d, n)
				}
			}
		}
	}
}

// C Brotli -q 6, one final block with a non-power-of-two history.
func linearFixture() (wire, want []byte) {
	wire = []byte{0x5f, 0x76, 0x11, 0x01, 0x40, 0x60, 0x07, 0x6c, 0x9c, 0x1b, 0x0f, 0xe2, 0xb6, 0x48, 0xaa, 0x24, 0x04, 0xa4, 0x3b, 0x32}
	return wire, bytes.Repeat([]byte("abcdXYZ"), 10001)
}

func TestLinearBlockHistory(t *testing.T) {
	wire, want := linearFixture()
	r := NewReader(nil)
	r.ResetBytes(wire)
	got, err := r.DecodeBlock(nil, len(want))
	if err != nil || !bytes.Equal(got, want) || cap(got) != len(want) || r.ringbuffer != nil {
		t.Fatalf("linear output: len=%d cap=%d history=%d err=%v", len(got), cap(got), len(r.ringbuffer), err)
	}
	// Decode into an exact destination and one with guard bytes. Neither
	// may become reader workspace, including on truncated input.
	for _, extra := range []int{0, 64} {
		dst := bytes.Repeat([]byte{0xa5}, len(want)+extra)
		r.ResetBytes(wire)
		result, err := r.DecodeBlock(dst[:0], len(want))
		if err != nil || !bytes.Equal(result, want) || &result[0] != &dst[0] || cap(result) != len(dst) || r.ringbuffer != nil {
			t.Fatalf("borrowed history: len=%d cap=%d history=%d err=%v", len(result), cap(result), len(r.ringbuffer), err)
		}
		r.ResetBytes(wire[:len(wire)-1])
		if _, err := r.DecodeBlock(dst[:0], len(want)); !errors.Is(err, io.ErrUnexpectedEOF) || r.ringbuffer != nil {
			t.Fatalf("truncated borrowed history: %v", err)
		}
		if !bytes.Equal(dst[len(want):], bytes.Repeat([]byte{0xa5}, extra)) {
			t.Fatal("wrote beyond declared block")
		}
	}
	r.ResetBytes(bytes.Repeat(wire, 2))
	both, err := r.DecodeBlock(nil, 2*len(want))
	if err != nil || !bytes.Equal(both, bytes.Repeat(want, 2)) {
		t.Fatalf("concatenation: len=%d err=%v", len(both), err)
	}
	for cut := range len(wire) {
		r.ResetBytes(wire[:cut])
		if _, err := r.DecodeBlock(nil, len(want)); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("cut %d: %v", cut, err)
		}
	}
	r.ResetBytes(wire)
	if _, err := r.DecodeBlock(nil, len(want)-1); !errors.Is(err, ErrOutputLimitExceeded) {
		t.Fatalf("limit: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("reader reused returned output as history")
	}
}

func TestOverlappingBlockInput(t *testing.T) {
	wire, want := linearFixture()
	for _, offset := range []int{-4, 0, 17, len(want)} {
		buf := make([]byte, 4+len(want)+len(wire))
		src := buf[4+offset:][:len(wire)]
		copy(src, wire)
		dst := buf[4:][:len(want)]
		r := NewReader(nil)
		r.ResetBytes(src)
		got, err := r.DecodeBlock(dst, len(want))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("offset %d: %v", offset, err)
		}
		if (r.ringbuffer != nil) != (offset < len(want)) {
			t.Fatalf("offset %d: unexpected history allocation", offset)
		}
	}
}

func TestTransformTail(t *testing.T) {
	trans := common.GetTransforms()
	word := []byte("transformation")
	for index := 0; index < int(trans.Num_transforms); index++ {
		var want [kRingBufferWriteAheadSlack]byte
		n := common.TransformDictionaryWord(want[:], word, len(word), trans, index)
		for limit := 0; limit <= n; limit++ {
			var dst [kRingBufferWriteAheadSlack + 1]byte
			dst[limit] = 0xa5
			got := transformWord(dst[:limit], word, len(word), trans, index)
			if got != n || !bytes.Equal(dst[:limit], want[:limit]) || dst[limit] != 0xa5 {
				t.Fatalf("transform %d limit %d: got %d, want %d", index, limit, got, n)
			}
		}
	}
}

func TestUncompressedMemberWithoutHistory(t *testing.T) {
	// WBITS=22, three uncompressed bytes, empty last block.
	member := []byte{0x0b, 1, 0x80, 'a', 'b', 'c', 3}
	wire := bytes.Repeat(member, 2)
	r := NewReader(nil)
	r.ResetBytes(wire)
	got, err := r.DecodeBlock(nil, 6)
	if err != nil || string(got) != "abcabc" {
		t.Fatalf("got %q, %v", got, err)
	}
	if r.ringbuffer != nil {
		t.Fatal("allocated history for uncompressed members")
	}
	r.ResetBytes(wire)
	if _, err := r.DecodeBlock(nil, 5); !errors.Is(err, ErrOutputLimitExceeded) {
		t.Fatalf("limit: %v", err)
	}
	r.ResetBytes(member[:len(member)-1])
	if _, err := r.DecodeBlock(nil, 3); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("missing end marker: %v", err)
	}
	r.Reset(bytes.NewReader(wire))
	if got, err := io.ReadAll(r); err != nil || string(got) != "abcabc" {
		t.Fatalf("stream: %q, %v", got, err)
	}
}
