#!/usr/bin/env python3
"""Run benchmarks/goroutines with Go and with GADA and compare them.

Both sides build the same source. Runs alternate (Go, GADA, Go, ...) so
that load on the machine hits both alike. Every run must print what
Go's first run printed, or the case fails and the script exits 1.

The table has the median wall time of each side with the fastest and
slowest run, the ratio of the medians, CPU time (user plus system) and
peak resident size. With -o DIR the script also writes DIR/go.txt and
DIR/gada.txt in Go's benchmark text format, one line per run, so that
`benchstat DIR/go.txt DIR/gada.txt` gives intervals and significance.

Each run is a whole process, so every time includes process start-up
(about 2 ms for Go and 5 ms for GADA on the machines used so far).

Usage: tools/bench_goroutines.py [options] [case ...]
  -n RUNS          runs per side (default 10)
  -t SECONDS       limit per run (default 120)
  -o DIR           write go.txt and gada.txt there
  --workers LIST   comma-separated GOMAXPROCS values; each case runs
                   once per value (default: unset, one worker per CPU)
  --max-ratio X    exit 1 if a median GADA/Go wall-time ratio exceeds X
  --latency        run benchmarks/latency instead: one run per side,
                   output printed and not compared

Needs go, gprbuild and GNAT on PATH, and compiler/bin/gada (built
here). GADA_RUNTIME selects another runtime. GADA_GC_LDFLAGS is taken
from `pkg-config --libs bdw-gc` when it is not set. `gada build` passes
the target architecture itself. On macOS 26 the toolchain also needs
MACOSX_DEPLOYMENT_TARGET=15.0 and LIBRARY_PATH=/opt/homebrew/lib, as
tools/conformance.sh sets them. `benchstat` is
`go install golang.org/x/perf/cmd/benchstat@latest`.
"""
import argparse
import os
import platform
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
LATENCY = ROOT / "benchmarks" / "latency"


def run(binary, limit, env):
    """Return (wall s, cpu s, peak bytes, stdout, exit status or None on timeout)."""
    start = time.monotonic()
    proc = subprocess.Popen([str(binary)], stdout=subprocess.PIPE, env=env,
                            stderr=subprocess.DEVNULL, stdin=subprocess.DEVNULL)
    timer = threading.Timer(limit, proc.kill)
    timer.start()
    high_water = [0]
    if sys.platform != "darwin":
        watcher = threading.Thread(target=watch_peak,
                                   args=(proc.pid, high_water), daemon=True)
        watcher.start()
    out = proc.stdout.read()
    _, status, usage = os.wait4(proc.pid, 0)
    elapsed = time.monotonic() - start
    timer.cancel()
    proc.returncode = os.waitstatus_to_exitcode(status)
    # macOS reports the peak in bytes. Linux's ru_maxrss cannot be used:
    # it starts from the resident size of the process that forked, so it
    # never reads lower than this script's own size.
    peak = usage.ru_maxrss if sys.platform == "darwin" else high_water[0]
    cpu = usage.ru_utime + usage.ru_stime
    return elapsed, cpu, peak, out, None if elapsed >= limit else proc.returncode


def watch_peak(pid, high_water):
    """Keep the last VmHWM (peak resident bytes) the kernel reported for pid.

    Read every 2 ms until the process is gone, so growth in the last 2 ms
    of a run can be missed. Readings before the exec belong to this
    script's image and are skipped."""
    exe = f"/proc/{pid}/exe"
    status = f"/proc/{pid}/status"
    while True:
        try:
            if os.readlink(exe) != os.path.realpath(sys.executable):
                with open(status) as f:
                    for line in f:
                        if line.startswith("VmHWM:"):
                            high_water[0] = int(line.split()[1]) * 1024
                            break
        except OSError:
            return
        time.sleep(0.002)


def bench_name(case, workers):
    """Go's benchmark naming: BenchmarkChanSync-8."""
    camel = "".join(part.capitalize() for part in case.split("_"))
    return f"Benchmark{camel}-{workers or os.cpu_count()}"


def cpu_model():
    if sys.platform == "darwin":
        r = subprocess.run(["sysctl", "-n", "machdep.cpu.brand_string"],
                           capture_output=True, text=True)
        return r.stdout.strip()
    try:
        for line in Path("/proc/cpuinfo").read_text().splitlines():
            if line.startswith("model name"):
                return line.split(":", 1)[1].strip()
    except OSError:
        pass
    return platform.processor()


def build(gada, work, case, env, tmp):
    """Build one case with both compilers; return (go binary, gada binary) or an error string."""
    go_bin = Path(tmp) / f"{case}.go.bin"
    subprocess.run(["go", "build", "-o", str(go_bin), f"./{case}"],
                   cwd=work, check=True)
    b = subprocess.run([str(gada), "build", f"./{case}"], cwd=work, env=env,
                       capture_output=True, text=True)
    if b.returncode != 0:
        lines = [x for x in (b.stdout + b.stderr).splitlines()
                 if "error" in x or "gada build:" in x]
        return f"gada build failed: {lines[:1]}"
    return go_bin, work / case / case


def default_env():
    """The caller's environment plus what `gada build` needs."""
    env = dict(os.environ)
    env.setdefault("GADA_RUNTIME", str(ROOT / "runtime" / "gada_core.gpr"))
    if "GADA_GC_LDFLAGS" not in env:
        try:
            env["GADA_GC_LDFLAGS"] = subprocess.run(
                ["pkg-config", "--libs", "bdw-gc"], capture_output=True,
                text=True, check=True).stdout.strip()
        except (OSError, subprocess.CalledProcessError):
            pass  # the project files fall back to plain -lgc
    return env


def latency(gada, env, tmp, limit):
    work = Path(tmp) / "latency"
    shutil.copytree(LATENCY, work)
    bad = 0
    for case in sorted(p.parent.name for p in work.glob("*/main.go")):
        built = build(gada, work, case, env, tmp)
        if isinstance(built, str):
            print(f"{case}: {built}")
            bad = 1
            continue
        for side, binary in zip(("go", "gada"), built):
            try:
                r = subprocess.run([str(binary)], capture_output=True,
                                   text=True, env=env, timeout=limit)
            except subprocess.TimeoutExpired:
                print(f"--- {case}, {side}: no result in {limit:g} s")
                bad = 1
                continue
            print(f"--- {case}, {side} (exit {r.returncode})")
            print(r.stdout, end="")
            bad |= r.returncode != 0
    return bad


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("-n", type=int, default=10, help="runs per side")
    ap.add_argument("-t", type=float, default=120, help="seconds per run")
    ap.add_argument("-o", metavar="DIR", help="write go.txt and gada.txt")
    ap.add_argument("--workers", default="", help="GOMAXPROCS values")
    ap.add_argument("--max-ratio", type=float)
    ap.add_argument("--latency", action="store_true")
    ap.add_argument("cases", nargs="*")
    args = ap.parse_args()
    cases = args.cases or sorted(p.parent.name for p in SRC.glob("*/main.go"))
    worker_counts = [int(w) for w in args.workers.split(",") if w] or [None]
    env = default_env()
    gada = ROOT / "compiler" / "bin" / "gada"
    subprocess.run(["go", "build", "-o", str(gada), "./cmd/gada"],
                   cwd=ROOT / "compiler", check=True)
    if args.latency:
        with tempfile.TemporaryDirectory(prefix="gada-bench-") as tmp:
            return int(latency(gada, env, tmp, args.t))
    files = {}
    if args.o:
        out_dir = Path(args.o)
        out_dir.mkdir(parents=True, exist_ok=True)
        for side in ("go", "gada"):
            files[side] = open(out_dir / f"{side}.txt", "w")
            files[side].write(f"goos: {sys.platform}\n"
                              f"goarch: {platform.machine()}\n"
                              f"cpu: {cpu_model()}\n")
    bad = 0
    print(f"{'case':<20} {'go':>8} {'(fastest-slowest)':>19} "
          f"{'gada':>8} {'(fastest-slowest)':>19} {'ratio':>6}   "
          f"{'cpu s go/gada':>15}   {'MiB go/gada':>13}")
    with tempfile.TemporaryDirectory(prefix="gada-bench-") as tmp:
        work = Path(tmp) / "src"
        shutil.copytree(SRC, work)
        for c in cases:
            built = build(gada, work, c, env, tmp)
            if isinstance(built, str):
                print(f"{c:<20} {built}")
                bad = 1
                continue
            binaries = dict(zip(("go", "gada"), built))
            for workers in worker_counts:
                label = c if workers is None else f"{c}/{workers}"
                run_env = dict(env)
                if workers is not None:
                    run_env["GOMAXPROCS"] = str(workers)
                want, res = None, {"go": [], "gada": []}
                rows = {"go": [], "gada": []}
                failed = None
                for _ in range(args.n):
                    for side in ("go", "gada"):
                        secs, cpu, peak, out, rc = run(binaries[side], args.t,
                                                       run_env)
                        if want is None:
                            want = out
                        if rc is None:
                            failed = f"{side}: no result in {args.t:g} s"
                        elif rc != 0 or out != want:
                            failed = (f"{side}: exit {rc}, output {out[:40]!r},"
                                      f" want {want[:40]!r}")
                        if failed:
                            break
                        res[side].append((secs, cpu, peak))
                        rows[side].append(
                            f"{bench_name(c, workers)}\t1\t"
                            f"{secs * 1e9:.0f} ns/op\t"
                            f"{cpu * 1e9:.0f} cpu-ns/op\t"
                            f"{peak} peak-B\n")
                    if failed:
                        break
                if failed:
                    print(f"{label:<20} FAILED {failed}", flush=True)
                    bad = 1
                    continue
                # Only a case that finished on both sides goes to the
                # files, so benchstat never compares unequal samples.
                for side, f in files.items():
                    f.writelines(rows[side])
                    f.flush()
                med = {s: [statistics.median(x[i] for x in v) for i in range(3)]
                       for s, v in res.items()}
                spread = {s: f"({min(x[0] for x in v):.3f}-"
                             f"{max(x[0] for x in v):.3f})"
                          for s, v in res.items()}
                ratio = med["gada"][0] / med["go"][0]
                over = args.max_ratio is not None and ratio > args.max_ratio
                bad |= over
                cpu_cell = f"{med['go'][1]:.2f}/{med['gada'][1]:.2f}"
                mem_cell = (f"{med['go'][2] / 2**20:.1f}/"
                            f"{med['gada'][2] / 2**20:.1f}")
                print(f"{label:<20} {med['go'][0]:>7.3f}s {spread['go']:>19} "
                      f"{med['gada'][0]:>7.3f}s {spread['gada']:>19} "
                      f"{ratio:>5.1f}x   {cpu_cell:>15}   {mem_cell:>13}"
                      f"{'   over the limit' if over else ''}", flush=True)
    for f in files.values():
        f.close()
    return int(bad)


if __name__ == "__main__":
    sys.exit(main())
