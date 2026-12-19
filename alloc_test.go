//go:build !race

// Race instrumentation adds allocations, so assert allocation counts only in normal builds.
package brotli

import (
	"bytes"
	"io"
	"testing"
)

func TestDecoderReuseHasNoAllocations(t *testing.T) {
	raw := bytes.Repeat([]byte("{\"name\":\"alice\",\"value\":12345,\"active\":true}\n"), 2000)
	var wire bytes.Buffer
	w := NewWriterLevel(&wire, 5)
	if _, err := w.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	compressed := wire.Bytes()
	dst := make([]byte, len(raw))

	blockAllocs := testing.AllocsPerRun(20, func() {
		out, err := Decode(dst[:0], compressed)
		if err != nil || len(out) != len(raw) {
			panic("block decode failed")
		}
	})
	if blockAllocs != 0 {
		t.Fatalf("reusable Decode allocated %v objects per call", blockAllocs)
	}

	var src bytes.Reader
	r := NewReader(nil)
	streamAllocs := testing.AllocsPerRun(20, func() {
		src.Reset(compressed)
		if err := r.Reset(&src); err != nil {
			panic(err)
		}
		if n, err := io.ReadFull(r, dst); err != nil || n != len(raw) {
			panic("stream decode failed")
		}
	})
	if streamAllocs != 0 {
		t.Fatalf("reusable Reader allocated %v objects per call", streamAllocs)
	}
}

func TestEncoderReuseHasNoAllocations(t *testing.T) {
	raw := bytes.Repeat([]byte("hello world hello world hello world: the quick brown fox jumps over the lazy dog\n"), 200)
	var out bytes.Buffer
	out.Grow(len(raw)*2 + 1024)
	w := NewWriterLevel(&out, 5)

	allocs := testing.AllocsPerRun(20, func() {
		out.Reset()
		w.Reset(&out)
		if _, err := w.Write(raw); err != nil {
			panic(err)
		}
		if err := w.Close(); err != nil {
			panic(err)
		}
	})
	if allocs != 0 {
		t.Fatalf("reusable Writer allocated %v objects per call", allocs)
	}
	decoded, err := Decode(nil, out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(decoded, raw) {
		t.Fatal("reused Writer produced different output")
	}
}
