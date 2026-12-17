package brotli

import (
	"bytes"
	"fmt"
	"io"
	"math/rand"
	"os"
	"testing"

	upstream "github.com/andybalholm/brotli"
)

func frontierInputs(tb testing.TB) map[string][]byte {
	tb.Helper()
	text, err := os.ReadFile("testdata/Isaac.Newton-Opticks.txt")
	if err != nil {
		tb.Fatal(err)
	}
	random := make([]byte, 256<<10)
	rand.New(rand.NewSource(51)).Read(random)
	var logs bytes.Buffer
	for i := range 6000 {
		fmt.Fprintf(&logs, "{\"ts\":%d,\"request\":\"%x\",\"status\":%d,\"url\":\"/api/items/%d\"}\n", 1700000000+i, random[i*8:i*8+8], 200+i%5, i%231)
	}
	return map[string][]byte{
		"text":   text,
		"logs":   logs.Bytes(),
		"random": random,
		"runs":   bytes.Repeat([]byte("0123456789abcdef"), 16384),
		"large":  bytes.Join([][]byte{text, logs.Bytes(), text}, nil),
	}
}

func benchmarkWriter(b *testing.B, src []byte, w interface {
	io.WriteCloser
	Reset(io.Writer)
}) {
	b.ReportAllocs()
	b.SetBytes(int64(len(src)))
	var size compressedSize
	encode := func() {
		size = 0
		w.Reset(&size)
		if _, err := w.Write(src); err != nil {
			b.Fatal(err)
		}
		if err := w.Close(); err != nil {
			b.Fatal(err)
		}
	}
	encode() // Allocate reusable state before timing steady-state compression.
	for b.Loop() {
		encode()
	}
	b.ReportMetric(float64(size), "compressed-B/op")
}

// BenchmarkFrontier reports encoded bytes alongside throughput. Level names
// are not equivalent across implementations; compare at similar output sizes.
func BenchmarkFrontier(b *testing.B) {
	inputs := frontierInputs(b)
	for _, name := range []string{"text", "logs", "random", "runs", "large"} {
		src := inputs[name]
		for q := BestSpeed; q <= BestCompression; q++ {
			b.Run(fmt.Sprintf("%s/native/Q%d", name, q), func(b *testing.B) {
				benchmarkWriter(b, src, NewWriterLevel(io.Discard, q))
			})
			b.Run(fmt.Sprintf("%s/upstream/Q%d", name, q), func(b *testing.B) {
				benchmarkWriter(b, src, upstream.NewWriterLevel(io.Discard, q))
			})
		}
	}
}

func TestDualIndexInterop(t *testing.T) {
	inputs := frontierInputs(t)
	var output bytes.Buffer
	for q := 7; q <= 9; q++ {
		w := NewWriterLevel(&output, q)
		for _, src := range [][]byte{inputs["text"][:4096], inputs["text"], inputs["large"], inputs["random"], inputs["logs"][:4096]} {
			output.Reset()
			w.Reset(&output)
			if _, err := w.Write(src); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(upstream.NewReader(&output))
			if err != nil || !bytes.Equal(got, src) {
				t.Fatalf("Q%d size %d: decoded %d: %v", q, len(src), len(got), err)
			}
		}
	}
}
