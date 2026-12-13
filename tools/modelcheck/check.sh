#!/bin/bash
# The model check itself. Runs inside the gada-modelcheck image, with
# the repository mounted read-only at /repo; `run.sh` starts it.
#
# For each harness: compile it and the runtime package under test with
# GNAT-LLVM, make sure the result calls nothing but GenMC's own
# functions, and explore it with GenMC under each memory model. Then
# plant each known bug in a copy of the source and require GenMC to
# report it, so that a pass means something.
set -euo pipefail

REPO=/repo
HERE=$REPO/tools/modelcheck
OUT=$(mktemp -d)
MODELS="rc11 imm arm8"
FAILED=0

# compile <name> <dir with runtime sources to prefer> <harness> [unit...]
# The units are the bodies of the runtime packages the harness uses
# (generic packages need none: their code is in the harness). Each is
# taken from the first of: the preferred directory, src/model (bodies
# the checker can follow, standing in for calls to the kernel), and
# runtime/src.
compile() {
    local name=$1 src=$2 harness=$3 dir=$OUT/$1
    shift 3
    local units=("$HERE/src/$harness.adb" "$HERE/src/mc_platform.adb")
    local objects=("$harness.bc" mc_platform.bc)
    local unit where
    for unit in "$@"; do
        for where in "$src" "$HERE/src/model" "$REPO/runtime/src"; do
            if [ -f "$where/$unit.adb" ]; then
                units+=("$where/$unit.adb")
                objects+=("$unit.bc")
                break
            fi
        done
    done
    mkdir -p "$dir"
    (
        cd "$dir"
        for unit in "${units[@]}"; do
            llvm-gcc -c -emit-llvm -O1 -gnat2022 -gnatec="$HERE/gnat.adc" \
                -I"$HERE/src" -I"$src" -I"$HERE/src/model" \
                -I"$REPO/runtime/src" "$unit"
        done
        llvm-link "${objects[@]}" -o prog.bc
        # Anything undefined other than GenMC's intrinsics is a call
        # into the Ada runtime or libc, which GenMC cannot follow.
        local foreign
        foreign=$(llvm-nm --undefined-only prog.bc | awk '{print $NF}' \
                  | grep -v '^__VERIFIER_' || true)
        if [ -n "$foreign" ]; then
            echo "modelcheck: $name calls outside the checked code:" >&2
            echo "$foreign" >&2
            exit 1
        fi
    )
}

# explore <name> <model>: prints GenMC's verdict line, returns its status
explore() {
    local name=$1 model=$2 log=$OUT/$1/$2.log
    if genmc "-$model" -check-liveness --disable-estimation \
        "$OUT/$name/prog.bc" > "$log" 2>&1
    then
        grep -E "Number of complete executions" "$log" | head -1
        grep -q "No errors were detected" "$log"
    else
        return 1
    fi
}

must_pass() {
    local name=$1 model verdict
    for model in $MODELS; do
        if verdict=$(explore "$name" "$model"); then
            echo "ok    $name under $model: $verdict"
        else
            echo "FAIL  $name under $model; GenMC said:"
            sed 's/^/      /' "$OUT/$name/$model.log" | head -60
            FAILED=1
        fi
    done
}

# must_fail <name> <models in which the bug must show>
# The failure has to be GenMC's own report of a violated property; a
# crash of the tool, or anything else that merely is not a pass, does
# not count as finding the bug.
must_fail() {
    local name=$1 model what
    shift
    for model in "$@"; do
        if explore "$name" "$model" > /dev/null; then
            echo "FAIL  $name under $model: the planted bug was not found"
            FAILED=1
        elif what=$(grep -E -m1 "^Error: " "$OUT/$name/$model.log"); then
            echo "ok    $name under $model: planted bug reported (${what#Error: })"
        else
            echo "FAIL  $name under $model: GenMC did not report a violation; it said:"
            sed 's/^/      /' "$OUT/$name/$model.log" | head -40
            FAILED=1
        fi
    done
}

# mutate <name> <file under runtime/src> <sed expression>
# Copies the file with one line changed; fails if nothing changed, so
# that a mutation cannot quietly stop applying.
mutate() {
    local name=$1 file=$2 expr=$3 dir=$OUT/src-$1
    mkdir -p "$dir"
    sed -E "$expr" "$REPO/runtime/src/$file" > "$dir/$file"
    if cmp -s "$REPO/runtime/src/$file" "$dir/$file"; then
        echo "modelcheck: mutation $name no longer matches $file" >&2
        exit 1
    fi
}

echo "== run ring =="
compile ring "$REPO/runtime/src" ring_check
must_pass ring

# The owner publishes the tail without Release: a thief may see the
# new tail and not yet the slot's value. Wrong only under weak memory.
mutate ring-tail-relaxed gada-async-run_ring.adb \
    's/Release\);  --  modelcheck: tail-store/Relaxed);/'
compile ring-tail-relaxed "$OUT/src-ring-tail-relaxed" ring_check
must_fail ring-tail-relaxed $MODELS

# The thief reads the tail without Acquire: same hole from its side.
mutate ring-thief-relaxed gada-async-run_ring.adb \
    's/Acquire\);  --  modelcheck: thief-tail/Relaxed);/'
compile ring-thief-relaxed "$OUT/src-ring-thief-relaxed" ring_check
must_fail ring-thief-relaxed $MODELS

if [ $FAILED -ne 0 ]; then
    echo "modelcheck: FAILED"
    exit 1
fi
echo "modelcheck: all checks passed"
