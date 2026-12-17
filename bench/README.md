# Comparing fresh encoders

Run from the repository root on macOS or Linux with Python 3.12+, Go, Git, a C compiler, pkg-config, libbrotlienc, the `brotli` CLI and Cargo. The Rust dependency is pinned in `Cargo.lock`. No foreign code is linked into the Go library.

```sh
python3 bench/compare.py > text.csv
python3 bench/compare.py testdata/Isaac.Newton-Opticks.txt \
  "$(go env GOROOT)/src/net/http/server.go" -q 4 5 6 7 --rounds 5 -n 9 > results.csv
```

Pass individual corpus files before `-q`. The default baseline is `a751361`, before the encoder and decoder redesigns. Use `--base none` in shallow clones or `--base HEAD` to compare a working tree against its last commit. Use trusted local revisions with the same module path and writer API. The current build includes uncommitted changes; the CSV records HEAD, not those changes. Record the host, compiler and installed C library versions alongside the CSV.

Each round shuffles the implementation/quality pairs for one file. Each pair gets a new process. The timer covers a fresh Go writer through Close, C's `BrotliEncoderCompress`, or Rust's `BrotliCompress`, with an in-memory source and reusable output storage. It excludes build, process launch, file I/O and verification. The APIs have different buffering and size-hint behavior; this compares their public interfaces, not isolated matcher performance.

- `first_ns` measures the first encode. `median_ns` and decimal `MB_s` use the remaining encodes, still with fresh codec state. For reused Go writers, run `BenchmarkFrontier` instead.
- `peak_rss_bytes` covers the whole worker, including runtime, input, output and allocator retention. It is not a codec allocation count. Keep `-n` fixed across comparisons.
- Each row reports the final compressed length. The runner decodes that output with the C CLI and compares it byte-for-byte with the source before writing the row.

Group by input SHA-256 and engine. Compare median throughput across rounds at similar compressed sizes, not just at the same quality number. A point is dominated if another produces no more bytes in no more time and improves at least one of those measures.
