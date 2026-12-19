package brotli

import (
	"bytes"
	"io"
	"testing"
)

func TestStreamingChunkBoundaryModes(t *testing.T) {
	inputs := frontierInputs(t)
	src := bytes.Join([][]byte{
		inputs["records"][:min(len(inputs["records"]), 16000)],
		inputs["text"][:min(len(inputs["text"]), 24000)],
		inputs["logs"][:min(len(inputs["logs"]), 16000)],
		inputs["runs"][:min(len(inputs["runs"]), 8192)],
	}, nil)
	modes := []struct {
		name       string
		steps      []int
		flushEvery int
	}{
		{"tiny", []int{1, 3, 27, 28, 29, 67}, 0},
		{"blocks", []int{1, 65535, 65536, 65537}, 0},
		{"flush", []int{4093, 7, 1024, 65531}, 4096},
	}
	for _, q := range []int{0, 1, 2, 5, 9, 11} {
		for _, mode := range modes {
			var out bytes.Buffer
			w := NewWriterLevel(&out, q)
			nextFlush := mode.flushEvery
			for pos, i := 0, 0; pos < len(src); i++ {
				end := min(len(src), pos+mode.steps[i%len(mode.steps)])
				if _, err := w.Write(src[pos:end]); err != nil {
					t.Fatalf("Q%d %s write: %v", q, mode.name, err)
				}
				pos = end
				if mode.flushEvery != 0 && pos >= nextFlush {
					if err := w.Flush(); err != nil {
						t.Fatalf("Q%d %s flush: %v", q, mode.name, err)
					}
					nextFlush = pos + mode.flushEvery
				}
			}
			if err := w.Close(); err != nil {
				t.Fatalf("Q%d %s close: %v", q, mode.name, err)
			}
			wire := out.Bytes()
			got, err := Decode(nil, wire)
			if err != nil || !bytes.Equal(got, src) {
				t.Fatalf("Q%d %s block: len=%d err=%v", q, mode.name, len(got), err)
			}
			r := NewReader(fragmentedInput{bytes.NewReader(wire), 29})
			got, err = io.ReadAll(r)
			if err != nil || !bytes.Equal(got, src) {
				t.Fatalf("Q%d %s stream: len=%d err=%v", q, mode.name, len(got), err)
			}
		}
	}
}
