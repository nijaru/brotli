package brotli

import (
	"bytes"
	"errors"
	"io"
	"testing"

	upstream "github.com/andybalholm/brotli"
)

func TestBlockEncodeInterop(t *testing.T) {
	// Exercise a partial chunk, an exact chunk and a subsequent partial
	// chunk with the same destination at every quality.
	src := bytes.Repeat([]byte("Brotli block encoder 0123456789\n"), 9000)
	dst := make([]byte, 0, 2*len(src))
	for q := BestSpeed; q <= BestCompression; q++ {
		for _, n := range []int{0, 19, 1 << 16, 1<<18 + 1} {
			encoded := Encode(dst, src[:n], q)
			if len(encoded) == 0 || &encoded[0] != &dst[:1][0] {
				t.Fatalf("Q%d size %d: destination not reused", q, n)
			}
			got, err := io.ReadAll(upstream.NewReader(bytes.NewReader(encoded)))
			if err != nil || !bytes.Equal(got, src[:n]) {
				t.Fatalf("Q%d size %d: upstream decoded %d bytes: %v", q, n, len(got), err)
			}
		}
	}
}

func TestEncodeOverlappingInput(t *testing.T) {
	// The first output fragment lands on top of the second input fragment.
	src := bytes.Repeat([]byte("abcdefghijklmnopqrstuvwxyz012345"), 1<<14)
	for _, q := range []int{0, 1, 6} {
		buf := make([]byte, len(src)*2)
		copy(buf, src)
		wire := Encode(buf[1<<18:][:0], buf[:len(src)], q)
		got, err := Decode(nil, wire)
		if err != nil || !bytes.Equal(got, src) {
			t.Fatalf("Q%d: decoded %d bytes: %v", q, len(got), err)
		}
	}
}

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

func FuzzBlockRoundTrip(f *testing.F) {
	f.Add([]byte{}, uint8(0))
	f.Add([]byte("a short block"), uint8(1))
	f.Add(bytes.Repeat([]byte("repeated text"), 12), uint8(6))
	f.Fuzz(func(t *testing.T, src []byte, level uint8) {
		q := int(level) % (BestCompression + 1)
		compressed := Encode(nil, src, q)
		got, err := DecodeLimit(nil, compressed, len(src))
		if err != nil || !bytes.Equal(got, src) {
			t.Fatalf("Q%d: decoded %d of %d bytes: %v", q, len(got), len(src), err)
		}
	})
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
