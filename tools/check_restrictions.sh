#!/usr/bin/env bash
#
# tools/check_restrictions.sh
#
# Check that the abort restrictions in runtime/gnat.adc hold for a whole
# program, not only for the units compiled under that file (ADR-0014,
# item 1; roadmap/09-language-completeness.md, scheduler v2, step 1).
#
# Also checks that the runtime declares no thread-local variable outside
# Gada.Async.Thread_Local.
#
# Builds three small programs against the runtime:
#   clean      no abort; must build (shows the harness itself works)
#   abort      an abort statement in a unit compiled WITHOUT gnat.adc,
#              as hand-written Ada linked into a GADA program would be;
#              the binder must refuse it
#   select     `select ... then abort`, likewise; the binder must
#              refuse it
#
# Exit codes: 0 all three behaved; 1 one did not; 2 setup error.
# Needs alr, or gprbuild and GNAT, on PATH, as `make test` does.
# `make -C runtime restrictions` sets that up.

set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# As runtime/tests/run_tests.sh does: through Alire when it is there,
# so that the toolchain it selected is the one used.
if command -v alr >/dev/null; then
    build() { (cd "$ROOT/runtime" && alr exec -- gprbuild "$@"); }
elif command -v gprbuild >/dev/null; then
    build() { gprbuild "$@"; }
else
    echo "ERROR: neither alr nor gprbuild on PATH" >&2
    exit 2
fi

case "$(uname -m)" in
    x86_64) ARCH=amd64 ;;
    arm64|aarch64) ARCH=aarch64 ;;
    *) echo "ERROR: unsupported machine $(uname -m)" >&2; exit 2 ;;
esac
export ARCH
export GADA_GC_LDFLAGS="${GADA_GC_LDFLAGS:-$(pkg-config --libs bdw-gc 2>/dev/null || true)}"

WORK="$(mktemp -d "${TMPDIR:-/tmp}/gada-abortcheck.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT

write_project() { # dir
    cat > "$1/check.gpr" <<GPR
with "$ROOT/runtime/gada_core";
project Check is
   for Source_Dirs use (".");
   for Object_Dir use "obj";
   for Main use ("main.adb");
   package Compiler is
      for Default_Switches ("Ada") use ("-gnat2022");
   end Compiler;
   package Linker is
      for Default_Switches ("Ada") use
        external_as_list ("GADA_GC_LDFLAGS", " ") & ("-lgc");
   end Linker;
end Check;
GPR
}

mkdir -p "$WORK/clean" "$WORK/abort" "$WORK/select"

cat > "$WORK/clean/main.adb" <<'ADA'
with Gada.Async.Scheduler;
procedure Main is
begin
   Gada.Async.Scheduler.Init (1);
   Gada.Async.Scheduler.Shutdown;
end Main;
ADA

cat > "$WORK/abort/main.adb" <<'ADA'
with Gada.Async.Scheduler;
procedure Main is
   task T is
      entry Stop;
   end T;
   task body T is
   begin
      accept Stop;
   end T;
begin
   Gada.Async.Scheduler.Init (1);
   Gada.Async.Scheduler.Shutdown;
   abort T;
end Main;
ADA

cat > "$WORK/select/main.adb" <<'ADA'
with Gada.Async.Scheduler;
procedure Main is
begin
   Gada.Async.Scheduler.Init (1);
   select
      delay 0.01;
   then abort
      delay 1.0;
   end select;
   Gada.Async.Scheduler.Shutdown;
end Main;
ADA

fail=0

# Thread-local variables. A goroutine can resume on another thread, and
# at -O2 the compiler keeps a thread-local variable's address across the
# switch. In Ada the one variable allowed is the slot inside
# Gada.Async.Thread_Local, which is read through a barrier; the scan
# takes the pragma and the aspect spelling, in any letter case, and
# skips comments. In C the two variables in gada_core_memory_roots.c
# are allowed: `ts` is read only before the switch in switch_inner and
# `init_secondary` only inside one call. Vendored libco keeps its own.
thread_local_scan() { # prints offending "file:line:text"
    grep -HinE 'Thread_Local_Storage' "$1"/*.ad[sb] 2>/dev/null \
        | grep -vE '^[^:]*:[0-9]+:[[:space:]]*--' \
        | grep -v '/gada-async-thread_local\.adb:' || true
    grep -HnE '(^|[^[:alnum:]_])(__thread|_Thread_local|thread_local)([^[:alnum:]_]|$)' \
        "$1"/*.[ch] 2>/dev/null \
        | grep -vE '^[^:]*:[0-9]+:[[:space:]]*(/\*|\*|//)' \
        | grep -vE '/gada_core_memory_roots\.c:[0-9]+:static __thread (gada_thread_state ts|void \*init_secondary);' \
        || true
}

stray="$(thread_local_scan "$ROOT/runtime/src")"
if [ -z "$stray" ]; then
    echo "OK   thread-local: none outside Gada.Async.Thread_Local and the two allowed in C"
else
    echo "FAIL thread-local: a thread-local variable the scheduler does not expect:" >&2
    echo "$stray" | sed 's/^/    /' >&2
    fail=1
fi

# The scan checks itself: it must flag each spelling in a scratch tree.
mkdir -p "$WORK/scan"
printf '   X : Integer := 0 with Thread_Local_Storage;\n' > "$WORK/scan/aspect.ads"
printf '   pragma thread_local_storage (Y);\n' > "$WORK/scan/lower.adb"
printf '   --  pragma Thread_Local_Storage (Z);\n' > "$WORK/scan/comment.adb"
printf 'static __thread int counter;\n' > "$WORK/scan/stray.c"
found="$(thread_local_scan "$WORK/scan" | sed 's/:.*//' | sed 's|.*/||' | sort | tr '\n' ' ')"
if [ "$found" = "aspect.ads lower.adb stray.c " ]; then
    echo "OK   thread-local scan: flags the aspect, the pragma in lower case and C, not a comment"
else
    echo "FAIL thread-local scan: flagged '$found', expected 'aspect.ads lower.adb stray.c '" >&2
    fail=1
fi

for case in clean abort select; do
    write_project "$WORK/$case"
    if build -q -P "$WORK/$case/check.gpr" > "$WORK/$case/log" 2>&1; then
        built=yes
    else
        built=no
    fi
    if [ "$case" = clean ]; then
        if [ "$built" = yes ]; then
            echo "OK   clean: builds"
        else
            echo "FAIL clean: a program without abort did not build:" >&2
            sed 's/^/    /' "$WORK/$case/log" >&2
            fail=1
        fi
    elif [ "$built" = no ] && grep -q "has restriction" "$WORK/$case/log"; then
        echo "OK   $case: refused ($(grep -m1 "has restriction" "$WORK/$case/log" | sed 's/^ *//'))"
    else
        echo "FAIL $case: built=$built, and no restriction error in the log:" >&2
        sed 's/^/    /' "$WORK/$case/log" >&2
        fail=1
    fi
done
exit $fail
