# brotli

Pure-Go Brotli compression and decompression, forked from
[`andybalholm/brotli`](https://github.com/andybalholm/brotli). Use the block
API for byte slices or the streaming API for `io.Reader` and `io.Writer`.

Requires Go 1.24 or later. This fork has no maintained releases, so install
from `master`:

```sh
go get github.com/nijaru/brotli@master
```

## Byte slices

```go
src := []byte("Hello, Brotli.")
compressed := brotli.Encode(nil, src, brotli.DefaultCompression)
decoded, err := brotli.Decode(nil, compressed)
if err != nil {
    log.Fatal(err)
}
fmt.Println(string(decoded))
```

`Encode` and `Decode` write from index zero. Pass the returned slice as the
first argument on the next call to reuse its capacity. Quality ranges from
0 (fastest) to 11 (highest compression effort). The default is 6.

### Decoding untrusted input

An output limit alone doesn't bound the decoder's history buffer. To limit
both, set the maximum decoded size in bytes and the maximum window in bits:

```go
// Allow 16 MiB of output and a window of up to 2^22 bytes (4 MiB).
decoded, err := brotli.DecodeWithLimits(nil, compressed, 16<<20, 22)
if err != nil {
    return err
}
```

The output limit covers all concatenated members. The window limit applies
to each member's **declared** window, even for short messages. The respective
errors are `ErrOutputLimitExceeded` and `ErrWindowBitsLimitExceeded`.
Use `NewReaderWithLimits` for streams. If only output size matters, use
`DecodeLimit` or `NewReaderLimit`.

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
`Writer.Reset` keeps the configuration. Completed generic writers recycle
internal working buffers for later writers with the same configuration through
a `sync.Pool`, so the runtime can reclaim them under memory pressure. Oversized
transient buffers are not retained: rings above 9 MiB, output storage above
4 MiB, command slices above 128K entries, and Zopfli match caches above 1M
entries are released instead of pooled. Match-index tables are bounded by the
configured quality and window (roughly 20 MiB for the Q9 dual index), and
metablock scratch buffers are trimmed separately after each block.
`Reader.Reset` and `Reader.ResetBytes` keep the configured limits and restart
the output count. `ResetBytes` borrows its input, so don't modify it while
reading.

See the [examples](example_test.go) for `WriterPool`, `Reader.Lines`, and
`Reader.Chunks`. Copy a chunk before retaining it past the current iteration.

### Large windows

The default window is 22 bits. For windows above 24 bits, use `WriterConfig`
and a decoder that supports the large-window extension:

```go
w := brotli.NewWriterConfig(dst, brotli.WriterConfig{
    Quality:     brotli.DefaultCompression,
    LGWin:       26,
    LargeWindow: true,
})
```

Qualities 0–2 always use the standard format and cap `LGWin` at 24.
Qualities 3–11 support up to 30 bits with `LargeWindow` enabled.

### HTTP

`HTTPCompressorWithError` adds `Vary: Accept-Encoding` and negotiates Brotli,
gzip, or identity. The handler must send the 406 response if negotiation fails:

```go
w, err := brotli.HTTPCompressorWithError(rw, req, brotli.DefaultCompression)
if err != nil {
    http.Error(rw, "no acceptable content encoding", http.StatusNotAcceptable)
    return
}
defer w.Close()
```

## API notes

`WriterOptions` has two fields, `Quality` and `LGWin`; use `WriterConfig` for
large-window encoding. `HTTPCompressor` and `HTTPCompressorWithLevel` retain
the permissive header parsing and identity fallback of the original upstream
helpers. Pre-shared dictionaries and `NewWriterV2`, `Encoder`, and
`FastEncoder` are not supported.

## Testing and benchmarks

[Compare fresh codecs](bench/README.md) across this checkout, a previous revision, upstream Go, Google C and Rust.

```sh
go test ./...
go test -race ./...
GOEXPERIMENT=simd go test ./... # optional experimental matcher; requires Go 1.27+
```

Install the `brotli` CLI to include interoperability tests against the C
implementation. The benchmark comparison dependency is pinned in [go.mod](go.mod).

```sh
# Reused writers: compare time and allocations at similar compressed-B/op.
go test -run '^$' -bench '^BenchmarkFrontier$/text/./^Q[5-9]$' -benchmem .

# Both readers and the block API decode the same Q6 streams.
go test -run '^$' -bench '^BenchmarkDecodeFrontier$/./^Q6$' -benchmem .

# Block decoding with fresh and exact-capacity destinations.
go test -run '^$' -bench '^BenchmarkDecodeDestination$' -benchmem .
```

The frontier benchmarks cover `text`, `logs`, `records`, `random`, `runs`, and
`large` (mixed text and logs). Decoder quality labels identify the encoder setting,
not a decoder option.

## License

[MIT](LICENSE)
