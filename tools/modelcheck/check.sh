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
# Seconds allowed for one exploration. A harness that needs more has
# grown too large to be run on every change; make it smaller.
LIMIT=${GADA_MODELCHECK_LIMIT:-600}
FAILED=0

# compile <name> <search path> <harness> [unit...]
# The search path is a colon-separated list of directories under
# tools/modelcheck/src or absolute; runtime/src is always searched
# last. Directories before it hold either a mutated copy of a runtime
# file or a model: a body the checker can follow, standing in for
# calls to the kernel (src/model) or for code that has a harness of
# its own (src/model_lock).
# The units are the bodies of the runtime packages the harness uses
# (generic packages need none: their code is in the harness). Each is
# taken from the first directory on the path that has it.
compile() {
    local name=$1 path=$2 harness=$3 dir=$OUT/$1
    shift 3
    local units=("$HERE/src/$harness.adb" "$HERE/src/mc_platform.adb")
    local objects=("$harness.bc" mc_platform.bc)
    local includes=("-I$HERE/src")
    local dirs=() unit where
    IFS=: read -r -a dirs <<< "$path"
    for where in "${dirs[@]}"; do
        case $where in
            /*) includes+=("-I$where") ;;
            *) includes+=("-I$HERE/src/$where") ;;
        esac
    done
    includes+=("-I$REPO/runtime/src")
    for unit in "$@"; do
        for where in "${includes[@]}"; do
            if [ -f "${where#-I}/$unit.adb" ]; then
                units+=("${where#-I}/$unit.adb")
                objects+=("$unit.bc")
                break
            fi
        done
    done
    mkdir -p "$dir"
    (
        cd "$dir"
        for unit in "${units[@]}"; do
            # -gnatws: warnings belong to the runtime's own build; here
            # they would only be about what a mutation left behind.
            # -O0: optimised code is not what is checked anyway (GCC
            # compiles the shipped runtime), and on amd64 -O1 leaves
            # `freeze` instructions that crash GenMC's interpreter.
            llvm-gcc -c -emit-llvm -O0 -gnat2022 -gnatws \
                -gnatec="$HERE/gnat.adc" \
                "${includes[@]}" "$unit"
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
    if timeout "$LIMIT" genmc "-$model" -check-liveness --disable-estimation \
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
            echo "FAIL  $name under $model (limit ${LIMIT}s); GenMC said:"
            sed 's/^/      /' "$OUT/$name/$model.log" | head -60
            FAILED=1
        fi
    done
}

# must_fail <name> <models in which the bug must show>
# The failure has to be GenMC's own report: a violated property, or
# two threads storing to one word with nothing to order them, at which
# GenMC stops too. A crash of the tool, or anything else that merely
# is not a pass, does not count as finding the bug.
must_fail() {
    local name=$1 model what
    shift
    for model in "$@"; do
        if explore "$name" "$model" > /dev/null; then
            echo "FAIL  $name under $model: the planted bug was not found"
            FAILED=1
        elif what=$(grep -E -m1 "^(Error: |Warning: Unordered writes)" \
                        "$OUT/$name/$model.log"); then
            echo "ok    $name under $model: planted bug reported (${what#*: })"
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
compile ring "" ring_check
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

echo "== park word =="
compile park "" park_check gada-async-park_word
must_pass park

# The worker commits the park with a plain store: an Unpark that
# arrived during the switch is overwritten and the goroutine sleeps
# for ever.
mutate park-commit-store gada-async-park_word.adb \
    '/modelcheck: commit-cas/,/\)$/c\      Store_4 (W.State'"'"'Address, Parked, Seq_Cst); if True'
compile park-commit-store "$OUT/src-park-commit-store" park_check \
    gada-async-park_word
must_fail park-commit-store $MODELS

echo "== lock =="
compile lock model lock_check gada-async-locks gada-async-futex
must_pass lock

# Release does not wake: a thread that went to sleep on the lock
# stays asleep.
mutate lock-no-wake gada-async-locks.adb \
    's/Futex.Wake_One \(L.Word.Address\);  --  modelcheck: lock-wake/null;/'
compile lock-no-wake "$OUT/src-lock-no-wake:model" lock_check \
    gada-async-locks gada-async-futex
must_fail lock-no-wake $MODELS

echo "== idle protocol =="
compile idle model_lock:model idle_check \
    gada-async-idle gada-async-locks gada-async-futex
must_pass idle

# Without the barrier on either side, the thread that queues work can
# miss the worker going to sleep while the worker misses the work.
# Not under ARMv8: there a release store followed by an acquire load,
# which is what both sides do, is ordered by the architecture, and
# GenMC rightly finds nothing.
mutate idle-no-waker-fence gada-async-idle.adb \
    's/Fence \(Seq_Cst\);  --  modelcheck: waker-fence/null;/'
compile idle-no-waker-fence "$OUT/src-idle-no-waker-fence:model_lock:model" idle_check \
    gada-async-idle gada-async-locks gada-async-futex
must_fail idle-no-waker-fence rc11 imm

mutate idle-no-sleeper-fence gada-async-idle.adb \
    's/Fence \(Seq_Cst\);  --  modelcheck: sleeper-fence/null;/'
compile idle-no-sleeper-fence "$OUT/src-idle-no-sleeper-fence:model_lock:model" idle_check \
    gada-async-idle gada-async-locks gada-async-futex
must_fail idle-no-sleeper-fence rc11 imm

if [ $FAILED -ne 0 ]; then
    echo "modelcheck: FAILED"
    exit 1
fi
echo "modelcheck: all checks passed"
