package brotli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"
)

func TestPoolCorrectness(t *testing.T) {
	wp := NewWriterPool(DefaultCompression)
	rp := NewReaderPool()

	input := []byte("Hello, pool-based compression!")

	// 1. Get Writer and compress
	var buf bytes.Buffer
	w := wp.Get(&buf)
	if _, err := w.Write(input); err != nil {
		t.Fatalf("pool writer write failed: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("pool writer close failed: %v", err)
	}
	wp.Put(w)

	// 2. Get Reader and decompress
	r := rp.Get(&buf)
	decompressed, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("pool reader read failed: %v", err)
	}
	rp.Put(r)

	if !bytes.Equal(input, decompressed) {
		t.Errorf("expected %q, got %q", input, decompressed)
	}
}

func TestGlobalPoolCorrectness(t *testing.T) {
	input := []byte("Hello from package-level default pools!")

	// 1. Get default Writer and compress
	var buf bytes.Buffer
	w := GetWriter(&buf)
	if _, err := w.Write(input); err != nil {
		t.Fatalf("global writer write failed: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("global writer close failed: %v", err)
	}
	PutWriter(w)

	// 2. Get default Reader and decompress
	r := GetReader(&buf)
	decompressed, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("global reader read failed: %v", err)
	}
	PutReader(r)

	if !bytes.Equal(input, decompressed) {
		t.Errorf("expected %q, got %q", input, decompressed)
	}
}

func TestWriterPoolWithConfig(t *testing.T) {
	input := bytes.Repeat([]byte("configured pool "), 128)
	pool := NewWriterPoolWithConfig(WriterConfig{Quality: 5, LGWin: 20})

	var buf bytes.Buffer
	w := pool.Get(&buf)
	if _, err := w.Write(input); err != nil {
		t.Fatalf("Write() error: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}
	pool.Put(w)

	decompressed, err := io.ReadAll(NewReader(bytes.NewReader(buf.Bytes())))
	if err != nil {
		t.Fatalf("ReadAll() error: %v", err)
	}
	if !bytes.Equal(decompressed, input) {
		t.Fatal("pool output did not match the input")
	}
}

func TestWriterPoolNormalizesReturnedWriterQuality(t *testing.T) {
	p := NewWriterPool(DefaultCompression)
	w := NewWriterLevel(io.Discard, BestCompression)

	p.Put(w)
	if w.plan.Quality != DefaultCompression {
		t.Fatalf("Put normalized quality to %d, want %d", w.plan.Quality, DefaultCompression)
	}

	var buf bytes.Buffer
	reused := p.Get(&buf)
	if reused.plan.Quality != DefaultCompression {
		t.Fatalf("Get returned quality %d, want %d", reused.plan.Quality, DefaultCompression)
	}
	p.Put(reused)
}

func TestWriterPoolReleasesDestinationAcrossQualitySwitch(t *testing.T) {
	for _, quality := range []int{BestSpeed, DefaultCompression} {
		t.Run(fmt.Sprintf("Q%d", quality), func(t *testing.T) {
			dst := &failingPoolDestination{err: errors.New("destination failed")}
			w := NewWriterLevel(dst, DefaultCompression)
			if _, err := w.Write([]byte("hello")); err != nil {
				t.Fatal(err)
			}
			if err := w.Flush(); !errors.Is(err, dst.err) {
				t.Fatalf("Flush = %v, want destination error", err)
			}
			NewWriterPool(quality).Put(w)
			if w.dst != nil || w.err != nil || w.genericState.Dst != nil || w.genericState.Err != nil {
				t.Fatal("Put retained the destination or its error")
			}
		})
	}
}

func TestWriterReleasesWorkspaceOnFailureAndBlockReturn(t *testing.T) {
	dst := &failingPoolDestination{err: errors.New("destination failed")}
	w := NewWriterLevel(dst, 5)
	src := bytes.Repeat([]byte("reusable workspace"), 1024)
	if _, err := w.Write(src); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); !errors.Is(err, dst.err) {
		t.Fatalf("Close = %v, want destination error", err)
	}
	check := func() {
		t.Helper()
		s := &w.genericState
		if w.dst != nil || w.err != nil || s.Dst != nil || s.Err != nil ||
			s.Storage != nil || s.Hasher_ != nil || s.Ringbuffer_.Data_ != nil || s.Commands != nil {
			t.Fatal("writer retained a destination or workspace")
		}
	}
	check()
	w.Reset(nil)
	wire := w.genericState.EncodeBlock(nil, src)
	if w.genericState.Ringbuffer_.Data_ == nil {
		t.Fatal("expected block history before return")
	}
	NewWriterPool(0).Put(w)
	check()
	if got, err := Decode(nil, wire); err != nil || !bytes.Equal(got, src) {
		t.Fatalf("block after failed close: len=%d err=%v", len(got), err)
	}
}

type failingPoolDestination struct {
	err error
}

func (w *failingPoolDestination) Write([]byte) (int, error) {
	return 0, w.err
}

func BenchmarkPoolUsage(b *testing.B) {
	input := []byte("Benchmark data for pool-based compression. Let's make it relatively short.")
	wp := NewWriterPool(DefaultCompression)
	rp := NewReaderPool()

	b.ResetTimer()
	for b.Loop() {
		var buf bytes.Buffer
		w := wp.Get(&buf)
		w.Write(input)
		w.Close()
		wp.Put(w)

		r := rp.Get(&buf)
		io.Copy(io.Discard, r)
		rp.Put(r)
	}
}

func BenchmarkGlobalPoolUsage(b *testing.B) {
	input := []byte("Benchmark data for pool-based compression. Let's make it relatively short.")

	b.ResetTimer()
	for b.Loop() {
		var buf bytes.Buffer
		w := GetWriter(&buf)
		w.Write(input)
		w.Close()
		PutWriter(w)

		r := GetReader(&buf)
		io.Copy(io.Discard, r)
		PutReader(r)
	}
}

func BenchmarkNoPoolUsage(b *testing.B) {
	input := []byte("Benchmark data for pool-based compression. Let's make it relatively short.")

	b.ResetTimer()
	for b.Loop() {
		var buf bytes.Buffer
		w := NewWriterLevel(&buf, DefaultCompression)
		w.Write(input)
		w.Close()

		r := NewReader(&buf)
		io.Copy(io.Discard, r)
	}
}

func BenchmarkWriterLifecycle(b *testing.B) {
	payloads := []struct {
		name string
		size int
	}{
		{name: "small_512B", size: 512},
		{name: "medium_8KiB", size: 8 << 10},
		{name: "medium_48KiB", size: 48 << 10},
		{name: "large_64KiB", size: 64 << 10},
	}
	levels := []int{BestSpeed, DefaultCompression, 9, BestCompression}

	for _, payload := range payloads {
		input := benchmarkPayload(b, payload.size)
		for _, level := range levels {
			b.Run(fmt.Sprintf("Q%d/%s/new", level, payload.name), func(b *testing.B) {
				b.ReportAllocs()
				b.SetBytes(int64(len(input)))
				for b.Loop() {
					w := NewWriterLevel(io.Discard, level)
					benchmarkWriteClose(b, w, input)
				}
			})

			b.Run(fmt.Sprintf("Q%d/%s/pool", level, payload.name), func(b *testing.B) {
				wp := NewWriterPool(level)
				w := wp.Get(io.Discard)
				benchmarkWriteClose(b, w, input)
				wp.Put(w)

				b.ReportAllocs()
				b.SetBytes(int64(len(input)))
				b.ResetTimer()
				for b.Loop() {
					w := wp.Get(io.Discard)
					benchmarkWriteClose(b, w, input)
					wp.Put(w)
				}
			})

			b.Run(fmt.Sprintf("Q%d/%s/reset", level, payload.name), func(b *testing.B) {
				w := NewWriterLevel(io.Discard, level)
				benchmarkWriteClose(b, w, input)

				b.ReportAllocs()
				b.SetBytes(int64(len(input)))
				b.ResetTimer()
				for b.Loop() {
					w.Reset(io.Discard)
					benchmarkWriteClose(b, w, input)
				}
			})
		}
	}
}

func benchmarkPayload(b *testing.B, size int) []byte {
	b.Helper()

	source, err := os.ReadFile("testdata/Isaac.Newton-Opticks.txt")
	if err != nil {
		b.Fatal(err)
	}
	if len(source) == 0 {
		b.Fatal("benchmark corpus is empty")
	}
	if len(source) >= size {
		return source[:size]
	}

	input := make([]byte, size)
	for n := 0; n < len(input); {
		n += copy(input[n:], source)
	}
	return input
}

func benchmarkWriteClose(b *testing.B, w *Writer, input []byte) {
	b.Helper()

	if _, err := w.Write(input); err != nil {
		b.Fatal(err)
	}
	if err := w.Close(); err != nil {
		b.Fatal(err)
	}
}

func BenchmarkWriterPoolParallel(b *testing.B) {
	payload := benchmarkPayload(b, 8192)
	wp := NewWriterPool(DefaultCompression)

	b.ReportAllocs()
	b.SetBytes(int64(len(payload)))
	b.ResetTimer()

	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			w := wp.Get(io.Discard)
			w.Write(payload)
			w.Close()
			wp.Put(w)
		}
	})
}
