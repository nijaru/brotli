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
	q, err := strconv.Atoi(os.Args[2])
	if err != nil {
		panic(err)
	}
	n, err := strconv.Atoi(os.Args[3])
	if err != nil {
		panic(err)
	}
	src, err := io.ReadAll(os.Stdin)
	if err != nil {
		panic(err)
	}
	dst := bytes.NewBuffer(make([]byte, 0, len(src)*2+1024))
	for i := 0; i < n; i++ {
		dst.Reset()
		start := time.Now()
		var w io.WriteCloser
		if os.Args[1] == "upstream" {
			w = upstream.NewWriterLevel(dst, q)
		} else {
			w = native.NewWriterLevel(dst, q)
		}
		if _, err = w.Write(src); err != nil {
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
}
