package brotli

import (
	"bytes"
	"errors"
	"io"
	"math/rand"
	"testing"
)

func TestLargeWindowFarCopy(t *testing.T) {
	if testing.Short() {
		t.Skip("large-window far-copy fixture is multi-megabyte")
	}
	// Force a match farther than the standard 24-bit window: 16 KiB of
	// random data repeated after a 16 MiB compressible gap.
	const gap = (16 << 20) + 4096
	head := make([]byte, 16<<10)
	rand.New(rand.NewSource(87)).Read(head)
	src := make([]byte, gap+len(head))
	copy(src, head)
	pattern := []byte("large-window-middle-pattern\n")
	for i := len(head); i < gap; i += len(pattern) {
		copy(src[i:gap], pattern)
	}
	copy(src[gap:], head)

	var compressed bytes.Buffer
	w := NewWriterWithConfig(&compressed, WriterConfig{
		Quality:     6,
		LGWin:       25,
		LargeWindow: true,
	})
	if _, err := w.Write(src); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	wire := compressed.Bytes()
	// Without the far copy the second random head would be emitted as
	// literals. Keep the bound loose enough for Huffman overhead.
	if len(wire) >= len(head)+12<<10 {
		t.Fatalf("far copy not used: compressed %d bytes for %d-byte head", len(wire), len(head))
	}

	got, err := DecodeWithLimits(nil, wire, len(src), 25)
	if err != nil || !bytes.Equal(got, src) {
		t.Fatalf("block large-window decode: len=%d err=%v", len(got), err)
	}
	if _, err := DecodeWithLimits(nil, wire, len(src), 24); !errors.Is(err, ErrWindowBitsLimitExceeded) {
		t.Fatalf("window 24 cap returned %v", err)
	}
	for _, chunk := range []int{1, 27, 28, 29, 4096} {
		r := NewReader(fragmentedInput{bytes.NewReader(wire), chunk})
		got, err := io.ReadAll(r)
		if err != nil || !bytes.Equal(got, src) {
			t.Fatalf("stream large-window decode chunk %d: len=%d err=%v", chunk, len(got), err)
		}
	}
}

func TestLargeWindowFragmentedHeader(t *testing.T) {
	source := bytes.Repeat([]byte("large window fragmented header and body\n"), 1024)
	for _, bits := range []int{25, 30} {
		wire := encodeWindowStream(t, source, bits, true)
		for _, chunk := range []int{1, 27, 28, 29, 67} {
			r := NewReader(fragmentedInput{bytes.NewReader(wire), chunk})
			got, err := io.ReadAll(r)
			if err != nil || !bytes.Equal(got, source) {
				t.Fatalf("window %d chunk %d: decoded %d bytes, err %v", bits, chunk, len(got), err)
			}
		}
	}
}
