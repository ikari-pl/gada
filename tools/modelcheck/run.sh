#!/bin/sh
# `make modelcheck`: model-check the scheduler's lock-free code under
# weak memory models. See README.md.
#
# Needs docker. The first run builds the image, which takes about ten
# minutes; later runs take seconds.
set -eu
HERE="$(cd "$(dirname "$0")" && pwd)"
ROOT="$(cd "$HERE/../.." && pwd)"
IMAGE="${GADA_MODELCHECK_IMAGE:-gada-modelcheck}"

if ! command -v docker > /dev/null 2>&1; then
    echo "modelcheck: docker is required (the check runs GNAT-LLVM and GenMC in a container)" >&2
    exit 1
fi
if ! docker image inspect "$IMAGE" > /dev/null 2>&1; then
    echo "modelcheck: building the $IMAGE image (about ten minutes, once)"
    docker build -t "$IMAGE" "$HERE"
fi
exec docker run --rm -v "$ROOT":/repo:ro "$IMAGE" /repo/tools/modelcheck/check.sh
