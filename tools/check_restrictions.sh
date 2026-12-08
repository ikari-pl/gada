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
# switch. The one variable allowed is the slot inside
# Gada.Async.Thread_Local, which is read through a barrier.
stray="$(grep -ln '^ *pragma Thread_Local_Storage' "$ROOT"/runtime/src/*.ad[sb] \
         | grep -v '/gada-async-thread_local\.adb$' || true)"
if [ -z "$stray" ]; then
    echo "OK   thread-local: only Gada.Async.Thread_Local declares one"
else
    echo "FAIL thread-local: pragma Thread_Local_Storage outside Gada.Async.Thread_Local:" >&2
    echo "$stray" | sed 's/^/    /' >&2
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
