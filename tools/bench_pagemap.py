#!/usr/bin/env python3
"""Explain the memory of parked goroutines from the kernel's page map.

Builds benchmarks/memory/parked_hold with Go and with GADA, starts each,
and reads /proc/PID/smaps while its 10,000 goroutines are parked. For
both it prints resident memory per goroutine. For GADA it also finds
the goroutine stacks (the C library gives a block this large a mapping
of its own, so each stack is one line of smaps), adds up what is
resident in them, and prints which pages of one stack are resident.

Linux only: it needs /proc. Run it in the image from tools/bench:
  docker run --rm -v "$PWD":/src:ro gada-bench pagemap
"""
import os
import shutil
import struct
import subprocess
import sys
import tempfile
import time
from collections import Counter
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import bench_goroutines as bg  # noqa: E402

GOROUTINES = 10000
PAGE = os.sysconf("SC_PAGE_SIZE")


def mappings(pid):
    """Yield (start, end, name, {field: KiB}) for each mapping of pid."""
    cur = None
    for line in Path(f"/proc/{pid}/smaps").read_text().splitlines():
        head = line.split()
        if "-" in head[0] and not head[0].endswith(":"):
            if cur:
                yield cur
            lo, hi = (int(x, 16) for x in head[0].split("-"))
            cur = (lo, hi, head[5] if len(head) > 5 else "", {})
        elif cur and head[0].endswith(":") and head[-1] == "kB":
            cur[3][head[0][:-1]] = int(head[1])
    if cur:
        yield cur


def resident_pages(pid, lo, hi):
    """One character per page of [lo, hi): '#' resident, '.' not."""
    with open(f"/proc/{pid}/pagemap", "rb") as f:
        f.seek(lo // PAGE * 8)
        raw = f.read((hi - lo) // PAGE * 8)
    return "".join("#" if e >> 63 or (e >> 62) & 1 else "."
                   for (e,) in struct.iter_unpack("<Q", raw))


STACK_BYTES = 256 * 1024  # Goroutine stack size in the scheduler


def explain_stacks(pid, maps, rss):
    """Find the goroutine stacks and print what is resident in them.

    The C library gives each stack (a block over its mmap threshold) a
    mapping of its own, one page of bookkeeping longer than the stack,
    and the kernel joins neighbouring ones. So the stacks are the large
    anonymous mappings, laid out with a fixed period."""
    period = STACK_BYTES // PAGE + 1
    big = [m for m in maps
           if not m[2] and m[1] - m[0] >= 100 * period * PAGE]
    patterns, stack_pages, count = Counter(), 0, 0
    for lo, hi, _, _ in big:
        pages = resident_pages(pid, lo, hi)
        # Where the grid starts is not known (other blocks share the
        # mapping's ends), so take the offset at which most periods
        # have their first page resident (the stack's header) and
        # their last (its newest frames, as stacks grow down).
        def fit(first):
            return sum(pages[i] == "#" and pages[i + period - 1] == "#"
                       for i in range(first, len(pages) - period + 1, period))
        first = max(range(period), key=fit)
        for i in range(first, len(pages) - period + 1, period):
            chunk = pages[i:i + period]
            if "#" in chunk:
                patterns[chunk] += 1
                stack_pages += chunk.count("#")
                count += 1
    stack_rss = stack_pages * PAGE // 1024
    print(f"stacks: {count} of {period * PAGE // 1024} KiB with a resident "
          f"page, in {len(big)} mappings; resident {stack_rss / 1024:.1f} MiB, "
          f"{stack_rss / max(count, 1):.1f} KiB each")
    print(f"everything else: {(rss - stack_rss) / 1024:.1f} MiB, "
          f"{(rss - stack_rss) / GOROUTINES:.1f} KiB per goroutine")
    for pattern, n in patterns.most_common(3):
        print(f"pages of one stack mapping, low address first, # resident "
              f"({n} stacks):")
        print(f"  {pattern}")
    other = sorted(((m[3].get("Rss", 0), (m[1] - m[0]) // 1024,
                     m[2] or "anonymous")
                    for m in maps if m not in big), reverse=True)[:5]
    print("largest other mappings (resident KiB, size KiB, name):")
    for r, sz, name in other:
        print(f"  {r:>8} {sz:>9} {name}")


def measure(binary, side):
    proc = subprocess.Popen([str(binary)], stdout=subprocess.DEVNULL)
    time.sleep(5)
    if proc.poll() is not None:
        sys.exit(f"{side}: parked_hold ended early (exit {proc.returncode})")
    try:
        maps = list(mappings(proc.pid))
    except OSError:
        proc.kill()
        raise
    rss = sum(m[3].get("Rss", 0) for m in maps)
    print(f"--- {side}: resident {rss / 1024:.1f} MiB, "
          f"{rss / GOROUTINES:.1f} KiB per goroutine "
          f"(page size {PAGE // 1024} KiB)")
    if side == "gada":
        explain_stacks(proc.pid, maps, rss)
    proc.wait(timeout=120)


def main():
    if not Path("/proc/self/smaps").exists():
        sys.exit("bench_pagemap.py needs Linux's /proc")
    env = bg.default_env()
    gada = bg.ROOT / "compiler" / "bin" / "gada"
    subprocess.run(["go", "build", "-o", str(gada), "./cmd/gada"],
                   cwd=bg.ROOT / "compiler", check=True)
    with tempfile.TemporaryDirectory(prefix="gada-bench-") as tmp:
        work = Path(tmp) / "memory"
        shutil.copytree(bg.ROOT / "benchmarks" / "memory", work)
        built = bg.build(gada, work, "parked_hold", env, tmp)
        if isinstance(built, str):
            sys.exit(built)
        for side, binary in zip(("go", "gada"), built):
            measure(binary, side)


if __name__ == "__main__":
    main()
