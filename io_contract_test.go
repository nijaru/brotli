package brotli

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

type finalRead struct {
	data []byte
	err  error
}

func (r *finalRead) Read(p []byte) (int, error) {
	if r.data == nil {
		return 0, errors.New("unexpected extra read")
	}
	n := copy(p, r.data)
	r.data = nil
	return n, r.err
}

func TestReaderFinalDataAndError(t *testing.T) {
	src := Encode(nil, []byte("hello"), 5)
	both := append(bytes.Clone(src), src...)
	sentinel := errors.New("source error")
	for _, split := range []int{0, 1} {
		for _, tc := range []struct {
			data      []byte
			err, want error
		}{{both, sentinel, sentinel}, {both, io.EOF, nil}, {src[:len(src)-1], io.EOF, io.ErrUnexpectedEOF}} {
			var source io.Reader = &finalRead{tc.data[split:], tc.err}
			if split != 0 {
				source = io.MultiReader(bytes.NewReader(tc.data[:split]), source)
			}
			got, err := io.ReadAll(NewReader(source))
			if err != tc.want || (tc.want != io.ErrUnexpectedEOF && string(got) != "hellohello") {
				t.Fatalf("split %d: got %q, %v; want error %v", split, got, err, tc.want)
			}
		}
	}
	r := NewReader(&finalRead{both, sentinel})
	var b [1]byte
	if _, err := r.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	r.ResetBytes(src)
	if got, err := io.ReadAll(r); err != nil || string(got) != "hello" {
		t.Fatalf("reset: %q %v", got, err)
	}
}

func TestWriterReadFromFinalData(t *testing.T) {
	sentinel := errors.New("source error")
	for _, level := range []int{0, 1, 6, 11} {
		for _, tc := range []struct{ end, want error }{{io.EOF, nil}, {sentinel, sentinel}} {
			var dst bytes.Buffer
			w := NewWriterLevel(&dst, level)
			if err := w.WriteByte('a'); err != nil {
				t.Fatal(err)
			}
			n, err := w.ReadFrom(&finalRead{[]byte("bc"), tc.end})
			if n != 2 || err != tc.want {
				t.Fatalf("Q%d: ReadFrom = %d, %v; want 2, %v", level, n, err, tc.want)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			got, err := Decode(nil, dst.Bytes())
			if err != nil || string(got) != "abc" {
				t.Fatalf("Q%d: decoded %q, %v", level, got, err)
			}
		}
	}
}

type incompleteWriter struct{}

func (incompleteWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }
func TestEncoderShortWrite(t *testing.T) {
	for _, q := range []int{0, 1, 5, 11} {
		w := NewWriterLevel(incompleteWriter{}, q)
		_, err := w.Write([]byte("hello"))
		closeErr := w.Close()
		if err == nil {
			err = closeErr
		}
		if err != io.ErrShortWrite {
			t.Errorf("Q%d: %v", q, err)
		}
	}
}
