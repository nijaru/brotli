package brotli

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"
)

type fragmentedInput struct {
	io.Reader
	chunk int
}

func (r fragmentedInput) Read(p []byte) (int, error) {
	return r.Reader.Read(p[:min(len(p), r.chunk)])
}

func TestLiteralResume(t *testing.T) {
	// Cross the literal, command/distance and block-switch lookahead
	// boundaries with both single and context-dependent literal tables.
	inputs := frontierInputs(t)
	src := bytes.Join([][]byte{inputs["text"][:32768], inputs["logs"][:32768], inputs["text"][32768:65536]}, nil)
	for _, q := range []int{1, 6, 11} {
		wire := Encode(nil, src, q)
		for _, chunk := range []int{1, 7, 8, 9, 11, 12, 13, 27, 28, 29, 67} {
			r := NewReader(fragmentedInput{bytes.NewReader(wire), chunk})
			got, err := io.ReadAll(r)
			if err != nil || !bytes.Equal(got, src) {
				t.Fatalf("Q%d, chunks of %d: decoded %d bytes, err %v", q, chunk, len(got), err)
			}
		}
	}
}

func TestIncompleteStreams(t *testing.T) {
	payload := bytes.Repeat([]byte("hello "), 100)
	complete := Encode(nil, payload, DefaultCompression)
	reported, err := hex.DecodeString("1b220000244072904598c965f23c5d")
	if err != nil {
		t.Fatal(err)
	}
	type testCase struct {
		name  string
		data  []byte
		limit int
	}
	tests := []testCase{
		{"no member", nil, 0},
		{"header only", complete[:1], len(payload)},
		{"missing tail", complete[:len(complete)-1], len(payload)},
		{"reported truncation", reported, len(payload)},
	}
	for _, quality := range []int{BestSpeed, DefaultCompression} {
		var buf bytes.Buffer
		w := NewWriterLevel(&buf, quality)
		if _, err := w.Write(payload); err != nil {
			t.Fatal(err)
		}
		if err := w.Flush(); err != nil {
			t.Fatal(err)
		}
		flushed := bytes.Clone(buf.Bytes())
		tests = append(tests, testCase{fmt.Sprintf("flushed Q%d", quality), flushed, len(payload)})
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
	tests = append(tests, testCase{"incomplete second member", append(bytes.Clone(complete), reported...), 2 * len(payload)})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			decoders := map[string]func() error{
				"Decode": func() error {
					_, err := Decode(nil, tt.data)
					return err
				},
				"DecodeLimit": func() error {
					_, err := DecodeLimit(nil, tt.data, tt.limit)
					return err
				},
				"DecodeWithLimits": func() error {
					_, err := DecodeWithLimits(nil, tt.data, tt.limit, 24)
					return err
				},
				"ResetBytes": func() error {
					r := NewReader(bytes.NewReader(complete))
					if _, err := io.ReadAll(r); err != nil {
						return err
					}
					r.ResetBytes(tt.data)
					_, err := io.ReadAll(r)
					return err
				},
				"Reader": func() error {
					_, err := io.ReadAll(NewReader(bytes.NewReader(tt.data)))
					return err
				},
			}
			for name, decode := range decoders {
				t.Run(name, func(t *testing.T) {
					if err := decode(); !errors.Is(err, io.ErrUnexpectedEOF) {
						t.Fatalf("got %v, want io.ErrUnexpectedEOF", err)
					}
				})
			}
		})
	}
}

func TestDecodeMemberBoundaries(t *testing.T) {
	payload := []byte("hello")
	empty := Encode(nil, nil, DefaultCompression)
	complete := Encode(nil, payload, DefaultCompression)
	for _, tt := range []struct {
		name string
		data []byte
		want []byte
	}{
		{"empty", empty, nil},
		{"exact", complete, payload},
		{"empty members", append(bytes.Clone(empty), empty...), nil},
		{"mixed members", append(append(bytes.Clone(empty), complete...), empty...), payload},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, decode := range []func([]byte, []byte) ([]byte, error){
				Decode,
				func(dst, src []byte) ([]byte, error) { return DecodeLimit(dst, src, len(tt.want)) },
				func(dst, src []byte) ([]byte, error) { return DecodeWithLimits(dst, src, len(tt.want), 24) },
			} {
				got, err := decode(make([]byte, 0, len(tt.want)), tt.data)
				if err != nil || !bytes.Equal(got, tt.want) {
					t.Fatalf("got %q, %v; want %q, nil", got, err, tt.want)
				}
			}
		})
	}
}

type memberReadObserver struct {
	io.Reader
	calls    int
	readMore chan struct{}
}

func (r *memberReadObserver) Read(p []byte) (int, error) {
	r.calls++
	if r.calls == 2 {
		close(r.readMore)
	}
	return r.Reader.Read(p)
}

func TestReaderReturnsOutputBeforeReadingNextMember(t *testing.T) {
	pr, pw := io.Pipe()
	src := &memberReadObserver{Reader: pr, readMore: make(chan struct{})}
	r := NewReader(src)
	var workers sync.WaitGroup
	t.Cleanup(func() {
		pr.Close()
		pw.Close()
		workers.Wait()
	})

	for _, text := range []string{"first member", "second member"} {
		compressed := Encode(nil, []byte(text), DefaultCompression)
		writeDone := make(chan error, 1)
		workers.Add(2)
		go func() {
			defer workers.Done()
			_, err := pw.Write(compressed)
			writeDone <- err
		}()
		type result struct {
			data string
			err  error
		}
		readDone := make(chan result, 1)
		go func() {
			defer workers.Done()
			buf := make([]byte, 1024)
			n, err := r.Read(buf)
			readDone <- result{string(buf[:n]), err}
		}()
		var unexpectedRead <-chan struct{}
		if text == "first member" {
			unexpectedRead = src.readMore
		}
		select {
		case <-unexpectedRead:
			t.Fatal("Read fetched another member before returning output")
		case got := <-readDone:
			if got.data != text || got.err != nil {
				t.Fatalf("Read = %q, %v; want %q, nil", got.data, got.err, text)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Read blocked with a completed member available")
		}
		select {
		case err := <-writeDone:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("pipe write did not finish")
		}
		if text == "first member" {
			select {
			case <-src.readMore:
				t.Fatal("Read fetched another member before returning output")
			default:
			}
		}
	}
	pw.Close()
	if n, err := r.Read(make([]byte, 1)); n != 0 || err != io.EOF {
		t.Fatalf("final Read = %d, %v; want 0, EOF", n, err)
	}
}

func FuzzReaderStreaming(f *testing.F) {
	const maxOutput = 1 << 20
	text := bytes.Repeat([]byte("the quick brown fox jumps over the lazy dog; "), 8)
	for _, q := range []int{0, 1, 6, 11} {
		wire := Encode(nil, text, q)
		f.Add(wire, uint8(0), uint8(0))
		f.Add(wire, uint8(26), uint8(62))
		f.Add(append(bytes.Clone(wire), wire...), uint8(66), uint8(4))
	}

	f.Fuzz(func(t *testing.T, data []byte, chunkMode, outMode uint8) {
		chunk := int(chunkMode) + 1
		out := int(outMode) + 1
		r := NewReader(fragmentedInput{bytes.NewReader(data), chunk})
		buf := make([]byte, out)
		var got []byte
		zeroReads := 0
		for {
			n, err := r.Read(buf)
			if n < 0 || n > len(buf) {
				t.Fatalf("Read returned n=%d for buffer of %d", n, len(buf))
			}
			got = append(got, buf[:n]...)
			if len(got) > maxOutput {
				return
			}
			if err == io.EOF {
				break
			}
			if err != nil {
				want, decErr := DecodeLimit(nil, data, maxOutput)
				if errors.Is(decErr, ErrOutputLimitExceeded) {
					return
				}
				if decErr == nil {
					t.Fatalf("Reader failed (%v), DecodeLimit succeeded with %d bytes", err, len(want))
				}
				return
			}
			if n == 0 {
				zeroReads++
				if zeroReads > 32 {
					t.Fatal("Reader made no progress")
				}
			} else {
				zeroReads = 0
			}
		}

		want, err := DecodeLimit(nil, data, maxOutput)
		if errors.Is(err, ErrOutputLimitExceeded) {
			return
		}
		if err != nil {
			t.Fatalf("Reader succeeded with %d bytes, DecodeLimit failed: %v", len(got), err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("Reader output (%d bytes) differs from DecodeLimit (%d bytes)", len(got), len(want))
		}
	})
}
