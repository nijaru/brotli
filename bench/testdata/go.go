package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"

	upstream "github.com/andybalholm/brotli"
	native "github.com/nijaru/brotli"
)

// ReadFull alone can stop before the decoder consumes the end marker.
func decodeStream(r io.Reader, dst []byte) {
	if _, err := io.ReadFull(r, dst); err != nil {
		panic(err)
	}
	var extra [1]byte
	if n, err := io.ReadFull(r, extra[:]); n != 0 || err != io.EOF {
		panic(fmt.Sprintf("expected stream end, got %d bytes and %v", n, err))
	}
}

func main() {
	mode := os.Args[1]
	name := os.Args[2]
	param, err := strconv.Atoi(os.Args[3])
	if err != nil {
		panic(err)
	}
	n, err := strconv.Atoi(os.Args[4])
	if err != nil {
		panic(err)
	}
	outputSize, err := strconv.Atoi(os.Args[6])
	if err != nil {
		panic(err)
	}
	input, err := io.ReadAll(os.Stdin)
	if err != nil {
		panic(err)
	}

	if mode == "encode" {
		buf := make([]byte, 0, len(input)*2+1024)
		dst := bytes.NewBuffer(buf)
		var result []byte
		var w interface {
			io.WriteCloser
			Reset(io.Writer)
		}
		for i := 0; i < n; i++ {
			dst.Reset()
			start := time.Now()
			if name == "native-block" {
				result = native.Encode(buf, input, param)
				fmt.Fprintln(os.Stderr, time.Since(start).Nanoseconds())
				continue
			}
			if i > 0 && (name == "native-reset" || name == "upstream-reset") {
				w.Reset(dst)
			} else if name == "upstream" || name == "upstream-reset" {
				w = upstream.NewWriterLevel(dst, param)
			} else {
				w = native.NewWriterLevel(dst, param)
			}
			if _, err = w.Write(input); err != nil {
				panic(err)
			}
			if err = w.Close(); err != nil {
				panic(err)
			}
			fmt.Fprintln(os.Stderr, time.Since(start).Nanoseconds())
			result = dst.Bytes()
		}
		if _, err = os.Stdout.Write(result); err != nil {
			panic(err)
		}
		return
	}

	dst := make([]byte, outputSize)
	var result []byte
	for i := 0; i < n; i++ {
		start := time.Now()
		switch name {
		case "upstream":
			decodeStream(upstream.NewReader(bytes.NewReader(input)), dst)
			result = dst
		case "baseline-stream", "native-stream":
			decodeStream(native.NewReader(bytes.NewReader(input)), dst)
			result = dst
		default:
			result, err = native.Decode(dst[:0], input)
			if err != nil {
				panic(err)
			}
			if len(result) != outputSize {
				panic("decoded size mismatch")
			}
		}
		fmt.Fprintln(os.Stderr, time.Since(start).Nanoseconds())
	}
	if _, err = os.Stdout.Write(result); err != nil {
		panic(err)
	}
}
