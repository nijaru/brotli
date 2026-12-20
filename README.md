# brotli

Pure Go [Brotli](https://www.rfc-editor.org/rfc/rfc7932) compression and
decompression for byte slices and streams. Derived from
[`andybalholm/brotli`](https://github.com/andybalholm/brotli).

[API reference](https://pkg.go.dev/github.com/nijaru/brotli) · [Examples](example_test.go) · [Benchmarks](bench/README.md)

## Installation

Requires Go 1.24 or later.

```sh
go get github.com/nijaru/brotli@latest
```

## Quick start

```go
package main

import (
	"fmt"
	"log"

	"github.com/nijaru/brotli"
)

func main() {
	src := []byte("Hello, Brotli.")
	compressed := brotli.Encode(nil, src, brotli.DefaultCompression)
	decoded, err := brotli.Decode(nil, compressed)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(string(decoded))
}
```

Quality ranges from 0 (fastest) to 11 (most compression effort). The default
is 6. To reuse storage, pass the previous result as the first argument to
`Encode` or `Decode`. Both overwrite from index zero rather than appending.
Overlapping input and output are supported, but may require a copy.

## Decoding untrusted input

Set both an output limit and a window limit. An output limit alone doesn't
bound the decoder's history buffer.

```go
// Allow 16 MiB of output and a 4 MiB window (2^22 bytes).
decoded, err := brotli.DecodeWithLimits(nil, compressed, 16<<20, 22)
```

For streams, use `NewReaderWithLimits(src, 16<<20, 22)`. The output limit
covers all concatenated members. The window limit applies to each member's
declared window, even for short messages. These limits don't cap total memory use.

- `ErrOutputLimitExceeded`: further reads return the same error until reset.
- `ErrWindowBitsLimitExceeded`: a member requested a larger window than allowed.

## Streaming

```go
var buf bytes.Buffer
w := brotli.NewWriter(&buf)
if _, err := io.WriteString(w, "some text to compress\n"); err != nil {
    log.Fatal(err)
}
if err := w.Close(); err != nil {
    log.Fatal(err)
}
if _, err := io.Copy(os.Stdout, brotli.NewReader(&buf)); err != nil {
    log.Fatal(err)
}
```

Call `Close` to finish the stream before resetting or pooling a writer.
`Writer.Reset` keeps the compression settings. `Reader.Reset` and
`Reader.ResetBytes` keep the limits and restart the output count.

`ResetBytes` borrows its input. Don't modify it until reading finishes or
the reader is reset. If you use `Reader.Chunks`, copy any chunk you want to
keep beyond the current iteration.

## Compatibility

- **Large windows:** The default window is 22 bits. For 25–30 bits, use
  `NewWriterWithConfig` with `LargeWindow: true`, set `LGWin`, and choose quality
  3–11. The decoder must support [RFC 9841](https://www.rfc-editor.org/rfc/rfc9841).
  Qualities 0–2 always use standard windows (at most 24 bits).
- **HTTP:** `HTTPCompressor(w, r, level)` negotiates Brotli, gzip, or identity
  and sets `Vary: Accept-Encoding`. Return HTTP 406 on `ErrNoAcceptableEncoding`.
  On success, close the returned writer before the handler returns.
- **Upstream differences:** This fork doesn't support pre-shared dictionaries,
  `NewWriterV2`, `Encoder`, or `FastEncoder`.

## Testing

Run `go test ./...` or `go test -race ./...`. Install the `brotli` CLI to
include interoperability tests against the C implementation.

See the [benchmark guide](bench/README.md) for reproduction commands and
[Q0–Q11 results](bench/snapshot.md) against upstream Go, Google C, and Rust.

## License

[MIT](LICENSE). The Go-derived examples in [example_test.go](example_test.go)
are covered by the [Go BSD license](LICENSE.go-examples).
