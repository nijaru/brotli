package brotli

import (
	"bytes"
	"io"
	"os"
	"sync"
	"testing"
)

func TestWorkspaceReuseAndDetach(t *testing.T) {
	text, err := os.ReadFile("testdata/Isaac.Newton-Opticks.txt")
	if err != nil {
		t.Fatal(err)
	}
	first := text[:64<<10]
	second := text[64<<10 : 128<<10]

	encode := func(dst io.Writer, q int, src []byte) *Writer {
		w := NewWriterLevel(dst, q)
		if _, err := w.Write(src); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return w
	}

	var a, b bytes.Buffer
	w := encode(&a, 6, first)
	if w.genericState.Dst != nil || w.genericState.Err != nil || w.genericState.Hasher_ != nil || w.genericState.Storage != nil {
		t.Fatal("Close retained stream state or destination")
	}
	// A writer with the same plan may reuse the completed workspace, and
	// Reset after Close must still produce a valid fresh stream.
	var reused bytes.Buffer
	w2 := NewWriterLevel(&reused, 6)
	if _, err := w2.Write(second); err != nil {
		t.Fatal(err)
	}
	if err := w2.Close(); err != nil {
		t.Fatal(err)
	}
	encode(&b, 6, second)
	if !bytes.Equal(reused.Bytes(), b.Bytes()) {
		t.Fatal("recycled workspace changed output")
	}
	var c bytes.Buffer
	w2.Reset(&c)
	if _, err := w2.Write(second); err != nil {
		t.Fatal(err)
	}
	if err := w2.Close(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(c.Bytes(), b.Bytes()) {
		t.Fatal("Reset after Close changed output")
	}
	// A different plan must still produce a valid fresh stream.
	var other bytes.Buffer
	w3 := NewWriterLevel(&other, 9)
	if _, err := w3.Write(first); err != nil {
		t.Fatal(err)
	}
	if err := w3.Close(); err != nil {
		t.Fatal(err)
	}
	// Zopfli workspaces are recycled too; repeated streams must reset.
	for _, q := range []int{10, 11} {
		small := first[:4096]
		var firstOut, secondOut bytes.Buffer
		encode(&firstOut, q, small)
		encode(&secondOut, q, small)
		decoded, err := io.ReadAll(NewReader(bytes.NewReader(secondOut.Bytes())))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(decoded, small) || !bytes.Equal(firstOut.Bytes(), secondOut.Bytes()) {
			t.Fatalf("Q%d recycled workspace roundtrip mismatch", q)
		}
	}
}

func TestWorkspaceConcurrentFreshWriters(t *testing.T) {
	text, err := os.ReadFile("testdata/Isaac.Newton-Opticks.txt")
	if err != nil {
		t.Fatal(err)
	}
	input := text[:96<<10]
	encoded := func(q int) []byte {
		var out bytes.Buffer
		w := NewWriterLevel(&out, q)
		if _, err := w.Write(input); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return append([]byte(nil), out.Bytes()...)
	}
	want := map[int][]byte{5: encoded(5), 6: encoded(6), 7: encoded(7)}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(q int) {
			defer wg.Done()
			for range 4 {
				var out bytes.Buffer
				w := NewWriterLevel(&out, q)
				if _, err := w.Write(input); err != nil {
					t.Error(err)
					return
				}
				if err := w.Close(); err != nil {
					t.Error(err)
					return
				}
				if !bytes.Equal(out.Bytes(), want[q]) {
					t.Errorf("Q%d output mismatch", q)
					return
				}
			}
		}(5 + i%3)
	}
	wg.Wait()
}
