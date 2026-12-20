package brotli

import (
	"bytes"
	"encoding/base64"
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
	// Long unpredictable fields alternate with highly reusable record framing.
	var records bytes.Buffer
	for i := range 1600 {
		digest := base64.StdEncoding.EncodeToString(random[i*64 : (i+1)*64])
		fmt.Fprintf(&records, "{\"id\":%d,\"integrity\":\"sha512-%s\"}\n", i, digest)
	}
	return map[string][]byte{
		"records": records.Bytes(),
		"text":    text,
		"logs":    logs.Bytes(),
		"random":  random,
		"runs":    bytes.Repeat([]byte("0123456789abcdef"), 16384),
		"large":   bytes.Join([][]byte{text, logs.Bytes(), text}, nil),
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
	for _, name := range []string{"text", "logs", "records", "random", "runs", "large"} {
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

// BenchmarkDecodeFrontier uses identical wire bytes and reusable output
// for both readers. Fragmented limits source reads to 317 bytes to exercise
// transitions at input boundaries. Block measures the separate slice API.
func BenchmarkDecodeFrontier(b *testing.B) {
	inputs := frontierInputs(b)
	for _, name := range []string{"text", "logs", "records", "random", "runs", "large"} {
		src := inputs[name]
		for _, q := range []int{1, 6, 11} {
			b.Run(fmt.Sprintf("%s/Q%d", name, q), func(b *testing.B) {
				wire := Encode(nil, src, q)
				for _, which := range []string{"native", "fragmented", "upstream", "block"} {
					b.Run(which, func(b *testing.B) {
						var input bytes.Reader
						var source io.Reader = &input
						var reader interface {
							io.Reader
							Reset(io.Reader) error
						}
						switch which {
						case "native", "fragmented":
							if which == "fragmented" {
								source = fragmentedInput{&input, 317}
							}
							reader = NewReader(source)
						case "upstream":
							reader = upstream.NewReader(&input)
						}
						dst := make([]byte, len(src)+1)
						decode := func() []byte {
							if reader == nil {
								got, err := Decode(dst, wire)
								if err != nil {
									b.Fatal(err)
								}
								return got
							}
							input.Reset(wire)
							if err := reader.Reset(source); err != nil {
								b.Fatal(err)
							}
							n, err := io.ReadFull(reader, dst)
							if err != io.ErrUnexpectedEOF || n != len(src) {
								b.Fatalf("decoded %d: %v", n, err)
							}
							return dst[:n]
						}
						if !bytes.Equal(decode(), src) {
							b.Fatal("decoded data differs")
						}
						b.SetBytes(int64(len(src)))
						b.ReportAllocs()
						for b.Loop() {
							decode()
						}
					})
				}
			})
		}
	}
}

func TestBalancedEncoderInterop(t *testing.T) {
	inputs := frontierInputs(t)
	var output bytes.Buffer
	for q := 5; q <= 9; q++ {
		w := NewWriterLevel(&output, q)
		for _, src := range [][]byte{inputs["text"][:4096], inputs["text"], inputs["large"], inputs["random"], inputs["records"], inputs["logs"][:4096]} {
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
