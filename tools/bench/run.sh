#!/bin/sh
# Entry point of the gada-bench image; see the Dockerfile.
set -eu
mkdir -p /work
cp -R /src/benchmarks /src/compiler /src/runtime /src/tools /work/
find /work/runtime -type d \( -name obj -o -name lib \) -prune -exec rm -rf {} +
rm -f /work/compiler/bin/gada
cd /work
ARCH="$(uname -m)"
export ARCH GADA_GC_LDFLAGS="$(pkg-config --libs bdw-gc)"
gnat --version | head -1
go version
if [ "${1:-}" = pagemap ]; then
    shift
    exec python3 tools/bench_pagemap.py "$@"
fi
exec python3 tools/bench_goroutines.py "$@"
