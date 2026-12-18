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
		dst := bytes.NewBuffer(make([]byte, 0, len(input)*2+1024))
		for i := 0; i < n; i++ {
			dst.Reset()
			start := time.Now()
			var w io.WriteCloser
			if name == "upstream" {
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
		}
		if _, err = os.Stdout.Write(dst.Bytes()); err != nil {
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
			if _, err = io.ReadFull(upstream.NewReader(bytes.NewReader(input)), dst); err != nil {
				panic(err)
			}
			result = dst
		case "baseline-stream", "native-stream":
			if _, err = io.ReadFull(native.NewReader(bytes.NewReader(input)), dst); err != nil {
				panic(err)
			}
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
