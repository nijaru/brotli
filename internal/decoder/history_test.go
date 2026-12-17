package decoder

import (
	"bytes"
	"errors"
	"io"
	"testing"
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
