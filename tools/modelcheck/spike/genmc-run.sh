#!/bin/sh
# Run a command inside the GenMC image with this shared folder mounted at /shared (cwd).
# Usage: ./genmc-run.sh genmc -rc11 /shared/path/to/file.ll
#        GENMC_IMAGE=genmc-spike:llvm22 ./genmc-run.sh genmc ...
HERE="$(cd "$(dirname "$0")" && pwd)"
exec docker run --rm -v "$HERE":/shared -w /shared "${GENMC_IMAGE:-genmc-spike:llvm21}" "$@"
