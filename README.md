# brotli

Pure-Go Brotli compression and decompression. It is a fork of
[`github.com/andybalholm/brotli`](https://github.com/andybalholm/brotli) with a
block API, bounded decoding, reusable pools, large windows, and HTTP helpers.

## Compatibility

The stable streaming API targets upstream v1.2.2: `NewReader`,
`NewWriter`, `NewWriterLevel`, `NewWriterOptions`, `WriterOptions`,
`HTTPCompressor`, and `HTTPCompressorWithLevel` keep their signatures.
`WriterOptions` matches upstream exactly (`Quality`, `LGWin`). Use
`WriterConfig` for large windows. Pre-shared dictionaries are not supported.

`HTTPCompressor` and `HTTPCompressorWithLevel` preserve upstream v1.2.2 behavior,
including its `Accept-Encoding` parsing and identity fallback. Use
`HTTPCompressorWithError` for RFC-correct negotiation, correct `Vary`
handling, and a 406 error when no encoding is acceptable.

Upstream's experimental matchfinder API (`NewWriterV2`, `Encoder`,
`FastEncoder`) is not ported.

## Install

Install the current `master` branch; this fork has no maintained releases:

```sh
go get github.com/nijaru/brotli@master
```

Requires Go 1.26 or later.

## Usage

### Streaming

```go
var buf bytes.Buffer

w := brotli.NewWriter(&buf)
if _, err := io.WriteString(w, "some text to compress\n"); err != nil {
    log.Fatal(err)
}
if err := w.Close(); err != nil {
    log.Fatal(err)
}

r := brotli.NewReader(&buf)
if _, err := io.Copy(os.Stdout, r); err != nil {
    log.Fatal(err)
}
```

Writers and readers can be reset and reused with `Reset`.

### Block API

Use the block API when the entire input is available. Both functions write
from index zero and return the resulting slice. Pass that slice back on the
next call to reuse its capacity.

```go
src := []byte("Hello, Brotli block compression.")

compressed := brotli.Encode(nil, src, brotli.DefaultCompression)
decompressed, err := brotli.Decode(nil, compressed)
if err != nil {
    log.Fatal(err)
}
fmt.Println(string(decompressed))
```

### Bounded decoding

`DecodeLimit` and `NewReaderLimit` cap decoded output. Use
`DecodeWithLimits` or `NewReaderWithLimits` to also reject streams that request
a larger window than the caller allows.

```go
const (
    maxOutput     = 16 << 20
    maxWindowBits = 20
)

decoded, err := brotli.DecodeWithLimits(nil, compressed, maxOutput, maxWindowBits)
if errors.Is(err, brotli.ErrOutputLimitExceeded) {
    // Decoded output exceeded maxOutput.
}
if errors.Is(err, brotli.ErrWindowBitsLimitExceeded) {
    // The stream requests a window larger than maxWindowBits.
}

r, err := brotli.NewReaderWithLimits(bytes.NewReader(compressed), maxOutput, maxWindowBits)
```

### Writer configuration

Use `WriterConfig` for windows larger than 24 bits:

```go
w := brotli.NewWriterConfig(dst, brotli.WriterConfig{
    Quality:     brotli.DefaultCompression,
    LGWin:       26,
    LargeWindow: true,
})
```

Large windows require a compatible decoder. Qualities 0–2 always use the
standard format and cap `LGWin` at 24.

### HTTP

```go
w, err := brotli.HTTPCompressorWithError(rw, req, brotli.DefaultCompression)
if errors.Is(err, brotli.ErrNoAcceptableEncoding) {
    http.Error(rw, "no acceptable content encoding", http.StatusNotAcceptable)
    return
}
defer w.Close()
```

### Pools and iterators

For repeated streams, `WriterPool`, `ReaderPool`, `GetWriter`, and `GetReader`
reduce allocation overhead. `Reader.Lines` and `Reader.Chunks` provide range
iterators over decoded output.

## Testing

```sh
go test ./...
go test -race ./...
```

The differential C tests run when the `brotli` CLI is installed. Fuzz targets
cover decoding, output limits, and both block and streaming round trips.

## Performance

Compare throughput, compressed size, and allocations with the upstream Go
version pinned in `go.mod`. Both encoders reuse writers on the same corpus at
qualities 0, 6, and 9:

```sh
go test -run '^$' -bench '^BenchmarkCompareUpstreamBrotli$' -benchmem -count=6 .
```

Compare encoding time and compressed size across text, structured logs,
random bytes, repeated patterns, and a larger mixed input. Compare levels
at similar compressed sizes rather than assuming equal quality numbers
produce equal compression:

```sh
go test -run '^$' -bench '^BenchmarkFrontier$/././^Q[5-9]$' -benchmem .
```

Measure block decoding with a fresh or exact-size destination:

```sh
go test -run '^$' -bench '^BenchmarkDecodeDestination$' -benchmem .
```

## License

MIT
