package brotli

import (
	"bytes"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"testing"

	upstream "github.com/andybalholm/brotli"
)

func TestWriterDefaults(t *testing.T) {
	var zero Writer
	zero.Reset(io.Discard)
	for _, tc := range []struct {
		name    string
		w       *Writer
		quality int
	}{
		{"default", NewWriter(io.Discard), DefaultCompression},
		{"explicit zero", NewWriterLevel(io.Discard, 0), BestSpeed},
		{"zero config", NewWriterWithConfig(io.Discard, WriterConfig{}), BestSpeed},
		{"zero writer", &zero, BestSpeed},
		{"zero pool config", NewWriterPoolWithConfig(WriterConfig{}).Get(io.Discard), BestSpeed},
	} {
		if tc.w.plan.Quality != tc.quality || tc.w.plan.Lgwin != 22 {
			t.Errorf("%s: quality %d, window %d; want %d, 22", tc.name, tc.w.plan.Quality, tc.w.plan.Lgwin, tc.quality)
		}
		if err := tc.w.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestQ0LargeIncompressibleFragment(t *testing.T) {
	if testing.Short() {
		t.Skip("16 MiB fragment boundary")
	}
	src := make([]byte, 1<<24+37)
	_, _ = rand.NewChaCha8([32]byte{}).Read(src)
	wire := Encode(nil, src, 0)
	got, err := DecodeLimit(nil, wire, len(src))
	if err != nil || !bytes.Equal(got, src) {
		t.Fatalf("decoded %d bytes: %v", len(got), err)
	}
}

func TestFastWindowHeaders(t *testing.T) {
	src := bytes.Repeat([]byte("window header"), 11000)
	for _, q := range []int{0, 1} {
		for win := 10; win <= 24; win++ {
			var output bytes.Buffer
			w := NewWriterWithConfig(&output, WriterConfig{Quality: q, LGWin: win})
			if _, err := w.Write(src); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			got, err := DecodeWithLimits(nil, output.Bytes(), len(src), win)
			if err != nil || !bytes.Equal(got, src) {
				t.Fatalf("Q%d LGWin %d decoded %d bytes: %v", q, win, len(got), err)
			}
		}
	}

}

func TestStreamingHistoryWrap(t *testing.T) {
	// Cross each window several times, including prefixes divided by
	// flushes too short to supply a complete hash key on their own.
	src, err := os.ReadFile("testdata/Isaac.Newton-Opticks.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ quality, win int }{
		{2, 16}, {3, 16}, {4, 16}, // quick tables
		{5, 16}, {7, 16}, {9, 16}, // chains
		{5, 17}, {6, 17}, {9, 17}, // phrase and dual indexes
	} {
		var output bytes.Buffer
		w := NewWriterWithConfig(&output, WriterConfig{Quality: tc.quality, LGWin: tc.win})
		steps := [...]int{65531, 1, 3, 5, 65497}
		for pos, i := 0, 0; pos < len(src); i++ {
			end := min(len(src), pos+steps[i%len(steps)])
			if _, err := w.Write(src[pos:end]); err != nil {
				t.Fatal(err)
			}
			if err := w.Flush(); err != nil {
				t.Fatal(err)
			}
			pos = end
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(upstream.NewReader(&output))
		if err != nil || !bytes.Equal(got, src) {
			t.Fatalf("Q%d LGWin %d decoded %d bytes: %v", tc.quality, tc.win, len(got), err)
		}
	}
}

func TestHighQualityHistoryGrowth(t *testing.T) {
	// Force a short initial history, several growth steps and a wrap.
	src := bytes.Repeat([]byte("small writes across a window boundary\n"), 2100)
	for _, q := range []int{10, 11} {
		var buf bytes.Buffer
		w := NewWriterWithConfig(&buf, WriterConfig{Quality: q, LGWin: 16})
		for _, n := range []int{len(src), 301, len(src)} {
			buf.Reset()
			w.Reset(&buf)
			for pos := 0; pos < n; {
				end := min(n, pos*2+137)
				if _, err := w.Write(src[pos:end]); err != nil {
					t.Fatal(err)
				}
				if err := w.Flush(); err != nil {
					t.Fatal(err)
				}
				pos = end
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(upstream.NewReader(&buf))
			if err != nil || !bytes.Equal(got, src[:n]) {
				t.Fatalf("Q%d size %d: decoded %d: %v", q, n, len(got), err)
			}
		}
	}
}

func TestWriterPlanAcrossReset(t *testing.T) {
	small := bytes.Repeat([]byte("the quick brown fox jumps over the lazy dog\n"), 256)
	large := bytes.Repeat(small, 100)
	for _, q := range []int{3, 4, 6} {
		t.Run(fmt.Sprintf("Q%d", q), func(t *testing.T) {
			config := WriterConfig{Quality: q, LGWin: 25, LargeWindow: true}
			var buf bytes.Buffer
			w := NewWriterWithConfig(&buf, config)
			for _, src := range [][]byte{small, large, small} {
				buf.Reset()
				w.Reset(&buf)
				if _, err := w.Write(src); err != nil {
					t.Fatal(err)
				}
				if err := w.Close(); err != nil {
					t.Fatal(err)
				}
				got, err := DecodeWithLimits(nil, buf.Bytes(), len(src), 25)
				if err != nil || !bytes.Equal(got, src) {
					t.Fatalf("round trip for %d bytes: %v", len(src), err)
				}
				var fresh bytes.Buffer
				other := NewWriterWithConfig(&fresh, config)
				if _, err := other.Write(src); err != nil {
					t.Fatal(err)
				}
				if err := other.Close(); err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(buf.Bytes(), fresh.Bytes()) {
					t.Fatalf("reset changed output for %d bytes", len(src))
				}
			}
		})
	}
}
