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

Encode Q5–Q6 rows are measured at `74c7e1b`, Q7 and Q9 rows at `7f85f0a`, and Q10–Q11 rows at `6cc8aa1`, all with `--rounds 2 -n 5`. The intermediate encoder changes reuse a pooled workspace wrapper without altering compressed output, fix block-splitting entropy costs for Q10–Q11, deepen phrase and dual-index matching histories for Q5–Q9, and speed up the Q10–Q11 splitter and Zopfli path. Decode is measured at `652b149` with `--rounds 5 -n 7`. Runs used Apple M3 Max (darwin/arm64), Go 1.27.5, C Brotli 1.2.1 and Rust `brotli` 9.1.6. Each cell is compressed bytes (encode) or fixture bytes (decode), followed by median throughput across rounds.

### Encode

Input sizes: `Isaac.Newton-Opticks.txt` 567,198 B; `package-lock.json` 159,770 B.

| File | Q | native | c | rust | upstream |
|---|---|---|---|---|---|
| Isaac.Newton-Opticks.txt | 5 | 160915 B / 57.7 MB/s | 164713 B / 65.0 MB/s | 164704 B / 63.1 MB/s | 164713 B / 44.2 MB/s |
| Isaac.Newton-Opticks.txt | 6 | 158813 B / 52.4 MB/s | 161164 B / 54.7 MB/s | 161160 B / 50.8 MB/s | 161164 B / 36.6 MB/s |
| Isaac.Newton-Opticks.txt | 7 | 156185 B / 47.6 MB/s | 158443 B / 48.7 MB/s | 158440 B / 42.9 MB/s | 158443 B / 28.7 MB/s |
| Isaac.Newton-Opticks.txt | 9 | 155104 B / 35.9 MB/s | 155781 B / 31.4 MB/s | 155768 B / 21.4 MB/s | 155781 B / 17.9 MB/s |
| Isaac.Newton-Opticks.txt | 10 | 145302 B / 2.5 MB/s | 145331 B / 2.3 MB/s | 145365 B / 2.6 MB/s | 145331 B / 1.8 MB/s |
| Isaac.Newton-Opticks.txt | 11 | 141729 B / 1.4 MB/s | 141731 B / 0.9 MB/s | 141698 B / 1.2 MB/s | 141731 B / 0.7 MB/s |
| package-lock.json | 5 | 36588 B / 136.0 MB/s | 36784 B / 140.8 MB/s | 36784 B / 120.4 MB/s | 36784 B / 67.6 MB/s |
| package-lock.json | 6 | 36406 B / 125.1 MB/s | 36536 B / 124.6 MB/s | 36536 B / 106.5 MB/s | 36536 B / 64.0 MB/s |
| package-lock.json | 7 | 36314 B / 106.1 MB/s | 36343 B / 99.4 MB/s | 36343 B / 87.5 MB/s | 36343 B / 49.6 MB/s |
| package-lock.json | 9 | 36021 B / 84.9 MB/s | 36009 B / 71.3 MB/s | 36009 B / 51.1 MB/s | 36009 B / 35.0 MB/s |
| package-lock.json | 10 | 35109 B / 4.5 MB/s | 35151 B / 3.6 MB/s | 35151 B / 3.9 MB/s | 35151 B / 2.8 MB/s |
| package-lock.json | 11 | 34749 B / 2.0 MB/s | 34764 B / 1.2 MB/s | 34745 B / 1.4 MB/s | 34764 B / 1.1 MB/s |

### Decode

`native block` is `Decode`; `native stream` is `Reader`. All engines decode the same C-compressed fixture and verify output byte-for-byte.

| File | Q | native block | native stream | c | rust | upstream |
|---|---|---|---|---|---|---|
| Isaac.Newton-Opticks.txt | 5 | 164713 B / 792.6 MB/s | 164713 B / 753.4 MB/s | 164713 B / 621.2 MB/s | 164713 B / 845.4 MB/s | 164713 B / 297.6 MB/s |
| Isaac.Newton-Opticks.txt | 6 | 161164 B / 823.9 MB/s | 161164 B / 789.7 MB/s | 161164 B / 646.4 MB/s | 161164 B / 876.5 MB/s | 161164 B / 305.4 MB/s |
| Isaac.Newton-Opticks.txt | 9 | 155781 B / 877.2 MB/s | 155781 B / 833.6 MB/s | 155781 B / 700.2 MB/s | 155781 B / 873.9 MB/s | 155781 B / 323.2 MB/s |
| package-lock.json | 5 | 36784 B / 1622.0 MB/s | 36784 B / 1465.8 MB/s | 36784 B / 1125.1 MB/s | 36784 B / 1272.0 MB/s | 36784 B / 406.4 MB/s |
| package-lock.json | 6 | 36536 B / 1657.4 MB/s | 36536 B / 1582.5 MB/s | 36536 B / 1149.4 MB/s | 36536 B / 1250.6 MB/s | 36536 B / 425.2 MB/s |
| package-lock.json | 9 | 36009 B / 1692.6 MB/s | 36009 B / 1542.7 MB/s | 36009 B / 1109.5 MB/s | 36009 B / 1261.5 MB/s | 36009 B / 441.0 MB/s |

`peak_rss_bytes` in the CSV includes the Go runtime and retained codec workspaces for native rows, so native RSS is not directly comparable to C/Rust. Keep the full CSV for RSS and first-encode measurements; this snapshot records the current compression/speed tradeoffs and remaining gaps.
