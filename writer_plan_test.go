package brotli

import (
	"bytes"
	"fmt"
	"testing"
)

func TestWriterPlanAcrossReset(t *testing.T) {
	small := bytes.Repeat([]byte("the quick brown fox jumps over the lazy dog\n"), 256)
	large := bytes.Repeat(small, 100)
	for _, q := range []int{3, 4, 6} {
		t.Run(fmt.Sprintf("Q%d", q), func(t *testing.T) {
			config := WriterConfig{Quality: q, LGWin: 25, LargeWindow: true}
			var buf bytes.Buffer
			w := NewWriterConfig(&buf, config)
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
				other := NewWriterConfig(&fresh, config)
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
