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

## Current measured snapshot

Encode and decode rows are measured at `15bdd75`: encode with `--rounds 2 -n 5`, decode with `--rounds 5 -n 7`, both with `--base none`. Runs used Apple M3 Max (darwin/arm64), Go 1.27.5, C Brotli 1.2.1 and Rust `brotli` 9.1.6. Each cell is compressed bytes (encode) or fixture bytes (decode), followed by median throughput across rounds.

### Encode

Input sizes: `Isaac.Newton-Opticks.txt` 567,198 B; `package-lock.json` 159,770 B.

| File | Q | native | c | rust | upstream |
|---|---|---|---|---|---|
| Isaac.Newton-Opticks.txt | 5 | 160915 B / 61.7 MB/s | 164713 B / 69.0 MB/s | 164704 B / 68.4 MB/s | 164713 B / 45.6 MB/s |
| Isaac.Newton-Opticks.txt | 6 | 158813 B / 57.5 MB/s | 161164 B / 54.8 MB/s | 161160 B / 54.8 MB/s | 161164 B / 37.8 MB/s |
| Isaac.Newton-Opticks.txt | 7 | 156185 B / 47.6 MB/s | 158443 B / 48.3 MB/s | 158440 B / 43.7 MB/s | 158443 B / 28.5 MB/s |
| Isaac.Newton-Opticks.txt | 8 | 155622 B / 43.5 MB/s | 156913 B / 40.6 MB/s | 156911 B / 33.2 MB/s | 156913 B / 22.9 MB/s |
| Isaac.Newton-Opticks.txt | 9 | 155104 B / 38.5 MB/s | 155781 B / 30.5 MB/s | 155768 B / 20.7 MB/s | 155781 B / 16.6 MB/s |
| Isaac.Newton-Opticks.txt | 10 | 145302 B / 2.4 MB/s | 145331 B / 2.4 MB/s | 145365 B / 2.5 MB/s | 145331 B / 1.8 MB/s |
| Isaac.Newton-Opticks.txt | 11 | 141729 B / 1.4 MB/s | 141731 B / 0.9 MB/s | 141698 B / 1.1 MB/s | 141731 B / 0.8 MB/s |
| package-lock.json | 5 | 36588 B / 138.0 MB/s | 36784 B / 143.1 MB/s | 36784 B / 115.7 MB/s | 36784 B / 65.5 MB/s |
| package-lock.json | 6 | 36406 B / 125.2 MB/s | 36536 B / 127.1 MB/s | 36536 B / 104.9 MB/s | 36536 B / 64.3 MB/s |
| package-lock.json | 7 | 36314 B / 89.9 MB/s | 36343 B / 101.4 MB/s | 36343 B / 93.5 MB/s | 36343 B / 50.8 MB/s |
| package-lock.json | 8 | 36214 B / 100.7 MB/s | 36208 B / 91.8 MB/s | 36208 B / 79.3 MB/s | 36208 B / 45.3 MB/s |
| package-lock.json | 9 | 36021 B / 88.9 MB/s | 36009 B / 71.3 MB/s | 36009 B / 48.2 MB/s | 36009 B / 33.8 MB/s |
| package-lock.json | 10 | 35109 B / 4.7 MB/s | 35151 B / 3.8 MB/s | 35151 B / 4.0 MB/s | 35151 B / 3.0 MB/s |
| package-lock.json | 11 | 34749 B / 2.1 MB/s | 34764 B / 1.3 MB/s | 34745 B / 1.5 MB/s | 34764 B / 1.1 MB/s |

### Decode

`native block` is `Decode`; `native stream` is `Reader`. All engines decode the same C-compressed fixture and verify output byte-for-byte.

| File | Q | native block | native stream | c | rust | upstream |
|---|---|---|---|---|---|---|
| Isaac.Newton-Opticks.txt | 5 | 164713 B / 784.9 MB/s | 164713 B / 774.9 MB/s | 164713 B / 612.9 MB/s | 164713 B / 840.8 MB/s | 164713 B / 292.1 MB/s |
| Isaac.Newton-Opticks.txt | 6 | 161164 B / 812.1 MB/s | 161164 B / 805.3 MB/s | 161164 B / 640.9 MB/s | 161164 B / 839.6 MB/s | 161164 B / 302.9 MB/s |
| Isaac.Newton-Opticks.txt | 9 | 155781 B / 842.2 MB/s | 155781 B / 838.5 MB/s | 155781 B / 694.2 MB/s | 155781 B / 862.1 MB/s | 155781 B / 323.4 MB/s |
| package-lock.json | 5 | 36784 B / 1592.7 MB/s | 36784 B / 1382.3 MB/s | 36784 B / 1117.3 MB/s | 36784 B / 1192.7 MB/s | 36784 B / 415.9 MB/s |
| package-lock.json | 6 | 36536 B / 1649.6 MB/s | 36536 B / 1537.5 MB/s | 36536 B / 1162.0 MB/s | 36536 B / 1291.7 MB/s | 36536 B / 417.6 MB/s |
| package-lock.json | 9 | 36009 B / 1689.2 MB/s | 36009 B / 1581.6 MB/s | 36009 B / 1141.2 MB/s | 36009 B / 1349.7 MB/s | 36009 B / 429.0 MB/s |

`peak_rss_bytes` in the CSV includes the Go runtime and retained codec workspaces for native rows, so native RSS is not directly comparable to C/Rust. Keep the full CSV for RSS and first-encode measurements; this snapshot records the current compression/speed tradeoffs and remaining gaps.
