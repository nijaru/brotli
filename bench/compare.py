"""Compare fresh Brotli encoder and decoder implementations. CSV on stdout, build logs on stderr."""

import argparse
import csv
import hashlib
import io
import os
import random
import shlex
import statistics
import subprocess
import sys
import tarfile
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parent
BASE = "a751361d387e17bba2421261588d30c4c10b77aa"


def run(*cmd, cwd=ROOT, data=None):
    return subprocess.check_output(cmd, cwd=cwd, input=data)


def build(tmp, base):
    driver = HERE / "testdata/go.go"
    go = tmp / "go"
    run("go", "build", "-o", go, driver)
    engines = {"native": go, "upstream": go}
    if base:
        old = tmp / "old"
        archive = run("git", "archive", "--format=tar", base)
        with tarfile.open(fileobj=io.BytesIO(archive)) as tar:
            tar.extractall(old, filter="data")
        engines["baseline"] = tmp / "baseline"
        run("go", "build", "-o", engines["baseline"], driver, cwd=old)
    flags = run("pkg-config", "--cflags", "--libs", "libbrotlienc", "libbrotlidec").decode()
    engines["c"] = tmp / "c"
    run("cc", "-O3", HERE / "c.c", "-o", engines["c"], *shlex.split(flags))
    run("cargo", "build", "--release", "--locked", "--target-dir", tmp, cwd=HERE)
    engines["rust"] = tmp / "release/brotli-bench"
    return engines


def measure(binary, mode, name, q, count, payload, original):
    # File-backed stdio avoids pipe deadlocks while wait4 collects per-child RSS.
    with (
        tempfile.TemporaryFile() as source,
        tempfile.TemporaryFile() as output,
        tempfile.TemporaryFile() as log,
    ):
        source.write(payload)
        source.seek(0)
        with subprocess.Popen(
            [
                binary,
                mode,
                name,
                str(q),
                str(count),
                str(len(payload)),
                str(len(original)),
            ],
            stdin=source,
            stdout=output,
            stderr=log,
        ) as child:
            _, status, usage = os.wait4(child.pid, 0)
            child.returncode = os.waitstatus_to_exitcode(status)
        log.seek(0)
        if child.returncode:
            raise RuntimeError(f"{name} Q{q}: {log.read().decode(errors='replace')}")
        times = [int(t) for t in log]
        output.seek(0)
        encoded = output.read()
    rss = usage.ru_maxrss * (1 if sys.platform == "darwin" else 1024)
    if len(times) != count or min(times) <= 0:
        raise ValueError(f"invalid samples: {name} Q{q}")
    if mode == "encode":
        if run("brotli", "-dc", data=encoded) != original:
            raise ValueError(f"round trip failed: {name} Q{q}")
        return len(encoded), times, rss
    if encoded != original:
        raise ValueError(f"decode mismatch: {name} Q{q}")
    return len(payload), times, rss


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("files", type=Path, nargs="*")
    parser.add_argument(
        "-q", type=int, nargs="+", choices=range(12), default=[4, 5, 6, 7, 9]
    )
    parser.add_argument("-n", type=int, default=7, help="operations per process")
    parser.add_argument(
        "--rounds", type=int, default=3, help="interleaved processes per case"
    )
    parser.add_argument(
        "--base", default=BASE, help="local Git commit, or none to skip"
    )
    parser.add_argument(
        "--decode",
        action="store_true",
        help="compare decoders on brotli-CLI streams compressed at each -q",
    )
    parser.add_argument(
        "--apis", action="store_true",
        help="also compare block encoding, writer reuse and streaming without size hints",
    )
    args = parser.parse_args()
    if args.apis and args.decode:
        parser.error("--apis is for encoding only")
    if args.n < 2 or args.rounds < 1:
        parser.error("need at least two operations and one round")
    files = args.files or [ROOT / "testdata/Isaac.Newton-Opticks.txt"]
    base = (
        None
        if args.base == "none"
        else run(
            "git", "rev-parse", "--verify", "--end-of-options", args.base + "^{commit}"
        )
        .decode()
        .strip()
    )
    revision = run("git", "rev-parse", "HEAD").decode().strip()
    rng = random.Random(42)
    with tempfile.TemporaryDirectory() as tmp:
        engines = build(Path(tmp), base)
        if args.apis:
            engines.update({
                "native-block": engines["native"],
                "native-reset": engines["native"],
                "upstream-reset": engines["upstream"],
                "c-stream": engines["c"],
                "rust-nohint": engines["rust"],
            })
        if args.decode:
            decoders = {
                "native": engines["native"],
                "native-stream": engines["native"],
                "upstream": engines["upstream"],
                "c": engines["c"],
                "rust": engines["rust"],
            }
            if "baseline" in engines:
                decoders["baseline"] = engines["baseline"]
                decoders["baseline-stream"] = engines["baseline"]
            engines = decoders
        out = csv.writer(sys.stdout)
        out.writerow(
            [
                "revision",
                "baseline",
                "file",
                "sha256",
                "bytes",
                "engine",
                "q",
                "round",
                "compressed",
                "first_ns",
                "median_ns",
                "MB_s",
                "peak_rss_bytes",
            ]
        )
        for path in files:
            src = path.read_bytes()
            if not src:
                raise ValueError(f"empty corpus file: {path}")
            digest = hashlib.sha256(src).hexdigest()
            compressed = None
            if args.decode:
                compressed = {}
                for q in args.q:
                    data = run("brotli", "-q", str(q), "-c", data=src)
                    if run("brotli", "-dc", data=data) != src:
                        raise ValueError(f"failed to prepare compressed fixture: Q{q}")
                    compressed[q] = data
            cases = [(name, q) for name in engines for q in args.q]
            for r in range(args.rounds):
                rng.shuffle(cases)
                for name, q in cases:
                    if args.decode:
                        size, times, rss = measure(
                            engines[name], "decode", name, q, args.n, compressed[q], src
                        )
                    else:
                        size, times, rss = measure(
                            engines[name], "encode", name, q, args.n, src, src
                        )
                    median = statistics.median(times[1:])
                    out.writerow(
                        [
                            revision,
                            base,
                            path.name,
                            digest,
                            len(src),
                            name,
                            q,
                            r,
                            size,
                            times[0],
                            median,
                            round(len(src) * 1000 / median, 3),
                            rss,
                        ]
                    )
                    sys.stdout.flush()


if __name__ == "__main__":
    main()
