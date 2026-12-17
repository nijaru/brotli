package brotli

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

func TestBlockDecodeAcrossWindowsAndMembers(t *testing.T) {
	// Force repeated ring wraps, then an empty member and another window size.
	first := bytes.Repeat([]byte("abcd0123456789"), 4096)
	last := bytes.Repeat([]byte("last member"), 737)
	encoded := encodeWindowStream(t, first, 10, false)
	encoded = append(encoded, Encode(nil, nil, 6)...)
	prefix := len(encoded)
	encoded = append(encoded, encodeWindowStream(t, last, 16, false)...)
	want := bytes.Join([][]byte{first, last}, nil)
	dst := make([]byte, len(want))
	got, err := Decode(dst, encoded)
	if err != nil || !bytes.Equal(got, want) || &got[0] != &dst[0] {
		t.Fatalf("exact destination: got %d bytes, err %v", len(got), err)
	}
	got, err = DecodeWithLimits(nil, encoded[:prefix], len(first), 22)
	if err != nil || !bytes.Equal(got, first) {
		t.Fatalf("empty member at limit: got %d bytes, err %v", len(got), err)
	}
	if got, err := DecodeLimit(dst, encoded, len(first)); got != nil || !errors.Is(err, ErrOutputLimitExceeded) {
		t.Fatalf("nonempty member past limit: got %d bytes, err %v", len(got), err)
	}
	if got, err := Decode(dst, encoded[:len(encoded)-1]); got != nil || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated final member: got %d bytes, err %v", len(got), err)
	}
}

func BenchmarkDecodeDestination(b *testing.B) {
	for _, tc := range []struct {
		name string
		src  []byte
	}{
		{"small", []byte(`{"status":"ready","count":42}`)},
		{"repeated", bytes.Repeat([]byte("bounded block decode\n"), 32768)},
	} {
		compressed := Encode(nil, tc.src, DefaultCompression)
		for _, mode := range []string{"fresh", "exact"} {
			b.Run(tc.name+"/"+mode, func(b *testing.B) {
				var dst []byte
				if mode == "exact" {
					dst = make([]byte, 0, len(tc.src))
				}
				b.SetBytes(int64(len(tc.src)))
				b.ReportAllocs()
				var got []byte
				var err error
				for b.Loop() {
					got, err = Decode(dst, compressed)
					if err != nil {
						b.Fatal(err)
					}
				}
				if !bytes.Equal(got, tc.src) {
					b.Fatal("decoded output differs")
				}
			})
		}
	}
}
