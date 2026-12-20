# Comparing Brotli codecs

Run from the repository root on macOS or Linux with Python 3.12+, Go, Git, a C compiler, pkg-config, libbrotlienc, the `brotli` CLI and Cargo. The Rust dependency is pinned in `Cargo.lock`. No foreign code is linked into the Go library.

```sh
python3 bench/compare.py > text.csv
python3 bench/compare.py testdata/Isaac.Newton-Opticks.txt \
  "$(go env GOROOT)/src/net/http/server.go" -q 4 5 6 7 --rounds 5 -n 9 > results.csv
```

Pass individual corpus files before `-q`. The default baseline is `a751361`, before the encoder and decoder redesigns. Use `--base none` in shallow clones or `--base HEAD` to compare a working tree against its last commit. Use trusted local revisions with the same module path and codec API. The `revision` column records HEAD, while the native binary includes uncommitted working-tree changes. Record the host, compiler and installed C library versions alongside the CSV.

Add `--decode` to compare decoders on identical compressed streams. Each `-q` value compresses the corpus once with the `brotli` CLI, and every engine decodes that same bitstream into reusable output storage:

```sh
python3 bench/compare.py --decode testdata/Isaac.Newton-Opticks.txt -q 5 6 9
```

Decode engines are native block `Decode`, native streaming `Reader`, upstream streaming `Reader`, C `BrotliDecoderDecompress`, and Rust `Decompressor`; the baseline and baseline-streaming readers are included when a baseline revision is selected. Decode rows report the compressed fixture size in `compressed` and decoded throughput in `MB_s`.

Each round shuffles the implementation/quality pairs for one file. Each pair gets a new process. For encoding, the timer covers a fresh Go writer through Close, C's `BrotliEncoderCompress`, or Rust's `BrotliCompress`, with an in-memory source and reusable output storage. For decoding, it covers a fresh decoder on the shared compressed fixture with reusable destination storage. It excludes build, process launch, file I/O and verification. The APIs have different buffering and size-hint behavior; this compares their public interfaces, not isolated matcher performance.

- `first_ns` measures the first operation. `median_ns` and decimal `MB_s` use the remaining operations, still with fresh codec state. For reused Go writers, run `BenchmarkFrontier` instead.
- `peak_rss_bytes` covers the whole worker, including runtime, input, output and allocator retention. It is not a codec allocation count. Keep `-n` fixed across comparisons.
- Encode rows report the final compressed length and verify it by decoding with the C CLI; decode rows verify every engine's output byte-for-byte against the original source before writing the row.

Group by input SHA-256 and engine. Compare median throughput across rounds at similar compressed sizes, not just at the same quality number. A point is dominated if another produces no more bytes in no more time and improves at least one of those measures.

## Isolating API costs

Use `--apis` to add encoding variants to the same shuffled rounds:

```sh
python3 bench/compare.py --apis --base none testdata/Isaac.Newton-Opticks.txt -q 0 3 6 > apis.csv
```

| Compare | What changes |
|---|---|
| `native` vs `native-block` | Fresh Go writer vs `Encode` with a reusable destination and pooled writer |
| `native` vs `native-reset`, `upstream` vs `upstream-reset` | Construct a writer every time vs construct once and time `Reset` on subsequent operations |
| `c` vs `c-stream` | One-shot C API vs a fresh encoder with one input chunk, no size hint, then finish |
| `rust` vs `rust-nohint` | Rust's streaming helper with the exact input length vs a zero size hint |

Compare `native-block` with `c` for one-shot calls, and `native`, `upstream`,
`c-stream` and `rust-nohint` for fresh streams. Internal pooling and input
chunking still differ. Check `compressed` before attributing a timing change
to API overhead: changing the API can change the encoded stream.

## Go benchmarks

Run these from the repository root. The upstream comparison dependency is pinned in [go.mod](../go.mod).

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

## M3 Max comparison at `ebbf363`

This run used the same Opticks and JSON files, toolchains, and codec versions as
[the two-host snapshot](#measured-snapshot) below. Both directions used
`--base none --rounds 3 -n 5`. Each column is the geometric mean of 24 native / comparison
ratios (two files × Q0–Q11), using the median of three rounds per case. Higher
throughput is better; a byte ratio below 1 means smaller native output.

| Comparison | Encode MB/s ratio | Encoded bytes ratio | Block decode MB/s ratio | Stream decode MB/s ratio |
|---|---:|---:|---:|---:|
| Upstream Go | 1.67× | 0.998× | 2.77× | 2.66× |
| Google C | 0.95× | 0.998× | 1.23× | 1.18× |
| Rust | 1.22× | 0.954× | 1.01× | 0.97× |

The decode columns change the native API only. Google C encoded both files
faster at Q0–Q5. At Q11 native encoded 1.67× and 1.75× as fast as C on
Opticks and JSON respectively, within 15 bytes of C on each. These are
same-level results, not comparisons at equal compressed size. Small timing
differences on the unpinned Mac are inconclusive.

Median worker peak RSS in MiB (median across cases after taking each case's
median across rounds) includes runtime, input, output, and retained storage:

| Operation | Native | Upstream Go | Google C | Rust |
|---|---:|---:|---:|---:|
| Encode | 18.27 | 36.13 | 6.31 | 15.74 |
| Decode | 10.75 block / 11.25 stream | 14.30 | 2.66 | 3.02 |

In separate Q6 `-benchmem` runs on `text` and `logs`, native `Reader` reuse
and block decoding into reusable storage both reported 0 B/op. Reused writers
reported 0 allocs/op after rounding, but occasional allocations contributed
up to 5,419 B/op across the three 300 ms runs.

## Measured snapshot

[Full Q0–Q11 tables](snapshot.md) compare `df7fae2` with the pre-redesign baseline `a751361`, upstream Go v1.2.7, Google C 1.2.1 and Rust `brotli` 9.1.6. Both hosts used Go 1.27.5 and rustc 1.100.1:

- Apple M3 Max, macOS arm64, Apple Clang 21.0.0.
- Intel Core i9-13900KF, Linux amd64, GCC 16.2.1. The entire harness ran under `taskset -c 4`, including Go runtime threads.

The ratios below are native throughput divided by baseline throughput, using the geometric mean of the 24 per-case ratios (two files × twelve quality levels). Each case uses the median MB/s across rounds. These are same-level comparisons, not equal-size comparisons.

| Host | Encode | Decode block | Decode stream |
|---|---:|---:|---:|
| M3 Max | 1.66× | 2.94× | 2.77× |
| i9-13900KF | 1.77× | 2.13× | 2.01× |

Using the same method against the other implementations, ratios above 1 mean native was faster. Decode uses the native block API.

| Host | Comparison | Encode | Decode |
|---|---|---:|---:|
| M3 Max | Upstream Go | 1.66× | 2.92× |
| M3 Max | Google C | 0.92× | 1.28× |
| M3 Max | Rust | 1.20× | 1.05× |
| i9-13900KF | Upstream Go | 1.83× | 2.08× |
| i9-13900KF | Google C | 0.94× | 0.97× |
| i9-13900KF | Rust | 1.42× | 0.97× |

On Opticks at Q11, native produced 141,729 bytes, within 31 bytes of both C and Rust, and encoded faster than either on both hosts. C was faster overall at encoding. Rust decoded both Q11 inputs faster than native on both hosts. These results cover only prose and JSON. Small timing differences, especially on the unpinned Mac, may reflect host load.

To reproduce with the same input files (567,198 and 159,770 bytes):

```sh
set -- testdata/Isaac.Newton-Opticks.txt \
  "$(go env GOROOT)/src/cmd/vendor/golang.org/x/telemetry/package-lock.json" \
  -q 0 1 2 3 4 5 6 7 8 9 10 11
python3 bench/compare.py "$@" --rounds 3 -n 5 > encode.csv
python3 bench/compare.py --decode "$@" --rounds 5 -n 7 > decode.csv
```
