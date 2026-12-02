#!/usr/bin/env python3
"""Run benchmarks/goroutines with Go and with GADA and print a table.

Both build the same source. Runs alternate (Go, GADA, Go, ...) so that
load on the machine hits both alike; the table has the median wall time
and peak resident size of each side. Every run must print the same
output as Go's first run, or the script exits 1.

Usage: tools/bench_goroutines.py [-n RUNS] [-t SECONDS] [case ...]
Needs go, gprbuild and GNAT on PATH, as `make conformance` does, and
compiler/bin/gada (built here). GADA_RUNTIME selects another runtime.
"""
import argparse
import os
import shutil
import statistics
import subprocess
import sys
import tempfile
import threading
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SRC = ROOT / "benchmarks" / "goroutines"


def run(binary, limit):
    """Return (seconds, peak MiB, stdout, exit status or None on timeout)."""
    start = time.monotonic()
    proc = subprocess.Popen([str(binary)], stdout=subprocess.PIPE,
                            stderr=subprocess.DEVNULL, stdin=subprocess.DEVNULL)
    timer = threading.Timer(limit, proc.kill)
    timer.start()
    out = proc.stdout.read()
    _, status, usage = os.wait4(proc.pid, 0)
    elapsed = time.monotonic() - start
    timer.cancel()
    proc.returncode = os.waitstatus_to_exitcode(status)
    # ru_maxrss is bytes on macOS and KiB elsewhere.
    peak = usage.ru_maxrss / (1 << 20 if sys.platform == "darwin" else 1 << 10)
    return elapsed, peak, out, None if elapsed >= limit else proc.returncode


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("-n", type=int, default=5, help="runs per side")
    ap.add_argument("-t", type=float, default=120, help="seconds per run")
    ap.add_argument("cases", nargs="*")
    args = ap.parse_args()
    cases = args.cases or sorted(p.parent.name for p in SRC.glob("*/main.go"))
    env = dict(os.environ)
    env.setdefault("GADA_RUNTIME", str(ROOT / "runtime" / "gada_core.gpr"))
    gada = ROOT / "compiler" / "bin" / "gada"
    subprocess.run(["go", "build", "-o", str(gada), "./cmd/gada"],
                   cwd=ROOT / "compiler", check=True)
    bad = 0
    print(f"{'case':<12} {'go':>9} {'gada':>9} {'ratio':>6}   "
          f"{'go MiB':>7} {'gada MiB':>8}")
    with tempfile.TemporaryDirectory(prefix="gada-bench-") as tmp:
        work = Path(tmp) / "src"
        shutil.copytree(SRC, work)
        for c in cases:
            go_bin = Path(tmp) / f"{c}.go.bin"
            subprocess.run(["go", "build", "-o", str(go_bin), f"./{c}"],
                           cwd=work, check=True)
            b = subprocess.run([str(gada), "build", f"./{c}"], cwd=work, env=env,
                               capture_output=True, text=True)
            if b.returncode != 0:
                lines = [x for x in (b.stdout + b.stderr).splitlines()
                         if "error" in x or "gada build:" in x]
                print(f"{c:<12} gada build failed: {lines[:1]}")
                bad = 1
                continue
            want, res = None, {"go": [], "gada": []}
            failed = None
            for _ in range(args.n):
                for side, binary in (("go", go_bin), ("gada", work / c / c)):
                    secs, peak, out, rc = run(binary, args.t)
                    if want is None:
                        want = out
                    if rc != 0 or out != want:
                        failed = f"{side}: exit {rc}, output {out[:40]!r}, want {want[:40]!r}"
                        break
                    res[side].append((secs, peak))
                if failed:
                    break
            if failed:
                print(f"{c:<12} FAILED {failed}")
                bad = 1
                continue
            med = {s: [statistics.median(x[i] for x in v) for i in (0, 1)]
                   for s, v in res.items()}
            print(f"{c:<12} {med['go'][0]:>8.3f}s {med['gada'][0]:>8.3f}s "
                  f"{med['gada'][0] / med['go'][0]:>5.1f}x   "
                  f"{med['go'][1]:>7.1f} {med['gada'][1]:>8.1f}", flush=True)
    return bad


if __name__ == "__main__":
    sys.exit(main())
