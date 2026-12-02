#!/usr/bin/env bash
# tools/conformance.sh — Go-vs-GADA differential conformance gate.
#
# Usage:
#   tools/conformance.sh                 # every case under tests/conformance/
#   tools/conformance.sh lang_ptr,std_x  # a comma-separated subset
#   make conformance [CASE=a,b]          # the same, via the Makefile
#
# For each case directory tests/conformance/<case>/ (one `package main`):
#   1. `go build` the case and run it -> expected stdout + exit code.
#   2. `gada build` the same source and run the binary -> actual stdout +
#      exit code.
#   3. The case PASSES when both stdout (byte-for-byte) and exit code match.
#      If only the exit code differs, Go is re-run (up to 20 times) and the
#      case passes when Go itself also gives GADA's stdout and exit code.
# Both sides are produced live on every run; nothing expected is checked in.
#
# Ratchet (roadmap/09-language-completeness.md, "Conformance harness"):
#   tests/conformance/KNOWN_FAILURES lists cases that are expected to fail,
#   one per line: `<case> <tag> <stage> <reason...>`, tag = lang:<area> |
#   std:<pkg>, stage = the step the case is expected to fail at:
#     build  `gada build` fails (compiler diagnostic or GNAT error)
#     run    the binary's exit code differs from Go's, or it times out
#     diff   same exit code, but stdout differs
#   - a listed case that FAILS at its stage    -> ok ("known")
#   - a listed case that fails at ANOTHER stage -> gate fails ("STAGE"):
#     the failure changed (e.g. a build failure became a silent
#     miscompile); fix it or update the line
#   - a listed case that PASSES       -> gate fails: remove its line
#   - an unlisted case that FAILS     -> gate fails: fix it (or list it)
#   - the Go reference itself fails   -> gate fails (the case is broken)
#
# Toolchain setup is done here, identically for local runs and CI:
#   - gprbuild/gnat: the newest Alire-managed toolchain under
#     ~/.local/share/alire/toolchains is prepended to PATH when present
#     (CONFORMANCE_TOOLCHAIN=path uses PATH as-is).
#   - macOS 26+: MACOSX_DEPLOYMENT_TARGET=15.0 unless already set (the
#     GNAT 15 driver rejects macOS 26+ version numbers).
#   - Homebrew libgc: LIBRARY_PATH gains <brew prefix>/lib when libgc lives
#     there (a bare `-lgc` link otherwise misses it).
#   - GADA_GC_LDFLAGS defaults to `pkg-config --libs bdw-gc` when available.
#
# Environment knobs:
#   CONFORMANCE_JOBS     parallel cases (default: CPU count)
#   CONFORMANCE_TIMEOUT  per-binary run timeout in seconds (default: 60)
#   CONFORMANCE_BUILD    build/log dir (default: <repo>/build/conformance)
#
# Portable to bash 3.2 (macOS /bin/bash) and GNU/BSD userlands.

set -u

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CORPUS="$ROOT/tests/conformance"
KNOWN="$CORPUS/KNOWN_FAILURES"
BUILD="${CONFORMANCE_BUILD:-$ROOT/build/conformance}"
TIMEOUT="${CONFORMANCE_TIMEOUT:-60}"
GADA="$ROOT/compiler/bin/gada"

die() { echo "conformance: $*" >&2; exit 2; }

# ---------------------------------------------------------------- toolchain
setup_toolchain() {
    # Prefer the real bin dirs of Alire-installed toolchains (the newest
    # gnat_native + gprbuild) over whatever is on PATH: a gprbuild reached
    # through a symlink shim dir cannot find its Ada compiler (gprconfig
    # walks gprbuild's real bindir), which is exactly what `make`'s PATH
    # augmentation can surface. CI's `alr toolchain --select` installs to
    # the same place, so both environments resolve the same way.
    # CONFORMANCE_TOOLCHAIN=path keeps PATH untouched.
    if [ "${CONFORMANCE_TOOLCHAIN:-alire}" != path ]; then
        local tc="$HOME/.local/share/alire/toolchains" kind d newest
        for kind in gprbuild gnat_native; do
            newest=""
            for d in "$tc"/"$kind"_*/bin; do   # glob order is sorted
                [ -d "$d" ] && newest="$d"
            done
            [ -n "$newest" ] && PATH="$newest:$PATH"
        done
        export PATH
    fi
    if [ "$(uname -s)" = "Darwin" ]; then
        local major
        major="$(sw_vers -productVersion 2>/dev/null | cut -d. -f1)"
        if [ -z "${MACOSX_DEPLOYMENT_TARGET:-}" ] && [ -n "$major" ] && [ "$major" -ge 26 ]; then
            export MACOSX_DEPLOYMENT_TARGET=15.0
        fi
        local prefix=""
        if command -v brew >/dev/null 2>&1; then
            prefix="$(brew --prefix 2>/dev/null)"
        elif [ -d /opt/homebrew/lib ]; then
            prefix=/opt/homebrew
        elif [ -d /usr/local/lib ]; then
            prefix=/usr/local
        fi
        if [ -n "$prefix" ] && ls "$prefix"/lib/libgc.* >/dev/null 2>&1; then
            case ":${LIBRARY_PATH:-}:" in
                *":$prefix/lib:"*) ;;
                *) export LIBRARY_PATH="$prefix/lib${LIBRARY_PATH:+:$LIBRARY_PATH}" ;;
            esac
        fi
    fi
    if [ -z "${GADA_GC_LDFLAGS:-}" ] && command -v pkg-config >/dev/null 2>&1 \
        && pkg-config --exists bdw-gc 2>/dev/null; then
        GADA_GC_LDFLAGS="$(pkg-config --libs bdw-gc)"
        export GADA_GC_LDFLAGS
    fi
    export GADA_RUNTIME="${GADA_RUNTIME:-$ROOT/runtime/gada_core.gpr}"
    # std_os_Getenv reads this; set it so the case checks a real value.
    export GADA_PROBE="gada-probe-value"
    command -v go >/dev/null 2>&1 || die "'go' not on PATH"
    command -v gprbuild >/dev/null 2>&1 || die "'gprbuild' not on PATH (install GNAT + gprbuild, e.g. via Alire)"
}

gpr_arch() {
    case "$(uname -m)" in
        x86_64|amd64) echo amd64 ;;
        arm64|aarch64) echo aarch64 ;;
        *) echo amd64 ;;
    esac
}

# run_capped <seconds> <out> <cmd...>: run with stdin=/dev/null, stdout to
# <out>, stderr to <out>.stderr; echo the exit code (124 on timeout).
# perl's alarm is the portable timeout (macOS has no timeout(1)).
run_capped() {
    local secs="$1" out="$2"; shift 2
    perl -e '
        my $secs = shift;
        my $pid = fork();
        die "fork: $!" unless defined $pid;
        if ($pid == 0) { setpgrp(0, 0); exec @ARGV or exit 127; }
        local $SIG{ALRM} = sub { kill "KILL", -$pid; waitpid($pid, 0); exit 124; };
        alarm $secs;
        waitpid($pid, 0);
        my $st = $?;
        exit(($st & 127) ? 128 + ($st & 127) : $st >> 8);
    ' "$secs" "$@" </dev/null >"$out" 2>"$out.stderr"
    echo $?
}

# first_diag <log>: the first line that looks like a diagnostic.
first_diag() {
    local line
    line="$(grep -m1 -E 'error:|gada build:|cannot|undefined' "$1" 2>/dev/null)"
    [ -n "$line" ] || line="$(grep -m1 -v '^[[:space:]]*$' "$1" 2>/dev/null)"
    printf '%s' "$line" | tr '\t' ' ' | cut -c1-160
}

# ---------------------------------------------------------------- one case
# Writes $BUILD/<case>/result as "<STATUS>\t<detail>" where STATUS is one of
# PASS, BUILD_FAIL, MISMATCH, TIMEOUT, GO_FAIL.
run_one() {
    local c="$1" dir="$BUILD/$1"
    rm -rf "$dir"
    mkdir -p "$dir/go" "$dir/mod/$c" "$dir/run-go" "$dir/run-gada" "$dir/tmp"
    local res="$dir/result"

    # Reference: go build + run in a scratch copy of the case dir.
    cp -R "$CORPUS/$c/." "$dir/run-go/"
    if ! (cd "$CORPUS" && go build -o "$dir/go/$c" "./$c") >"$dir/go-build.log" 2>&1; then
        printf 'GO_FAIL\tgo build: %s\n' "$(first_diag "$dir/go-build.log")" >"$res"
        return
    fi
    local go_rc
    go_rc="$(cd "$dir/run-go" && run_capped "$TIMEOUT" "$dir/go.stdout" "$dir/go/$c")"
    echo "$go_rc" >"$dir/go.exit"
    if [ "$go_rc" = 124 ]; then
        printf 'GO_FAIL\tgo binary timed out after %ss\n' "$TIMEOUT" >"$res"
        return
    fi

    # GADA: build from a private module copy so the source tree stays clean
    # (gada build drops its binary next to the source) and failed builds'
    # temp dirs land under $dir/tmp.
    cp "$CORPUS/go.mod" "$dir/mod/go.mod"
    cp -R "$CORPUS/$c/." "$dir/mod/$c/"
    if ! (cd "$dir/mod" && TMPDIR="$dir/tmp" "$GADA" build "./$c") >"$dir/gada-build.log" 2>&1; then
        printf 'BUILD_FAIL\t%s\n' "$(first_diag "$dir/gada-build.log")" >"$res"
        return
    fi
    cp -R "$CORPUS/$c/." "$dir/run-gada/"
    local ga_rc
    ga_rc="$(cd "$dir/run-gada" && run_capped "$TIMEOUT" "$dir/gada.stdout" "$dir/mod/$c/$c")"
    echo "$ga_rc" >"$dir/gada.exit"
    if [ "$ga_rc" = 124 ]; then
        printf 'TIMEOUT\tgada binary timed out after %ss\n' "$TIMEOUT" >"$res"
        return
    fi
    diff -u "$dir/go.stdout" "$dir/gada.stdout" >"$dir/stdout.diff" 2>&1
    local same=$?
    # Some programs have more than one legal outcome in Go: main may return
    # while a goroutine is still unwinding a panic, so `go` exits 0 or 2. If
    # only the exit code differs, run the Go binary again and accept GADA's
    # result only when Go produces exactly that stdout and exit code too. A
    # deterministic program never does, so its mismatch still fails.
    local try rc2 note=""
    if [ "$same" -eq 0 ] && [ "$go_rc" != "$ga_rc" ]; then
        for try in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do
            rc2="$(cd "$dir/run-go" && run_capped "$TIMEOUT" "$dir/go.stdout.retry" "$dir/go/$c")"
            if [ "$rc2" = "$ga_rc" ] && cmp -s "$dir/go.stdout.retry" "$dir/gada.stdout"; then
                note="go is nondeterministic: exited $go_rc, then $rc2 on retry $try"
                go_rc="$rc2"
                break
            fi
            [ "$rc2" = 124 ] && break
        done
    fi
    if [ "$same" -eq 0 ] && [ "$go_rc" = "$ga_rc" ]; then
        printf 'PASS\t%s\n' "$note" >"$res"
        rm -rf "$dir/tmp"
    elif [ "$same" -ne 0 ]; then
        printf 'MISMATCH\tstdout differs (exit go=%s gada=%s); see %s\n' \
            "$go_rc" "$ga_rc" "${dir#"$ROOT"/}/stdout.diff" >"$res"
    else
        printf 'MISMATCH\texit code go=%s gada=%s (go re-run %sx); stderr: %s\n' \
            "$go_rc" "$ga_rc" "$try" "$(head -c 120 "$dir/gada.stdout.stderr" | tr '\n\t' '  ')" >"$res"
    fi
}

if [ "${1:-}" = "--one" ]; then
    setup_toolchain
    run_one "$2"
    exit 0
fi

# ---------------------------------------------------------------- driver
setup_toolchain

all_cases() {
    local d
    for d in "$CORPUS"/*/; do
        [ -f "$d/main.go" ] && basename "$d"
    done
}

SEL="${1:-${CASE:-}}"
CASES_FILE="$(mktemp -t gada-conf.XXXXXX)"
trap 'rm -f "$CASES_FILE"' EXIT
if [ -n "$SEL" ]; then
    echo "$SEL" | tr ',' '\n' | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//' | grep -v '^$' >"$CASES_FILE"
    while read -r c; do
        [ -f "$CORPUS/$c/main.go" ] || die "no such case: $c (expected $CORPUS/$c/main.go)"
    done <"$CASES_FILE"
else
    all_cases >"$CASES_FILE"
fi
NCASES="$(wc -l <"$CASES_FILE" | tr -d ' ')"
[ "$NCASES" -gt 0 ] || die "no cases selected"

# Validate KNOWN_FAILURES: format, tag, and that every entry names a case.
[ -f "$KNOWN" ] || die "$KNOWN missing"
KNOWN_BAD=0
while read -r kc ktag kstage krest; do
    case "$kc" in ''|'#'*) continue ;; esac
    if ! echo "$ktag" | grep -Eq '^(lang|std):[a-z0-9_./-]+$'; then
        echo "conformance: KNOWN_FAILURES: '$kc' has bad tag '$ktag' (want lang:<area> or std:<pkg>)" >&2
        KNOWN_BAD=1
    fi
    case "$kstage" in
        build|run|diff) ;;
        *)
            echo "conformance: KNOWN_FAILURES: '$kc' has bad stage '$kstage' (want build, run or diff)" >&2
            KNOWN_BAD=1 ;;
    esac
    if [ -z "$krest" ]; then
        echo "conformance: KNOWN_FAILURES: '$kc' has no reason" >&2
        KNOWN_BAD=1
    fi
    if [ ! -f "$CORPUS/$kc/main.go" ]; then
        echo "conformance: KNOWN_FAILURES: '$kc' is not a case in tests/conformance/" >&2
        KNOWN_BAD=1
    fi
done <"$KNOWN"
DUPS="$(grep -Ev '^[[:space:]]*(#|$)' "$KNOWN" | awk '{print $1}' | sort | uniq -d)"
if [ -n "$DUPS" ]; then
    echo "conformance: KNOWN_FAILURES lists these cases twice: $DUPS" >&2
    KNOWN_BAD=1
fi
[ "$KNOWN_BAD" -eq 0 ] || exit 1

known_tag() {
    awk -v c="$1" '$1 == c { print $2; exit }' "$KNOWN"
}

known_stage() {
    awk -v c="$1" '$1 == c { print $3; exit }' "$KNOWN"
}

# fail_stage <case> <status>: the stage a failing case failed at.
fail_stage() {
    case "$2" in
        BUILD_FAIL) echo build ;;
        TIMEOUT) echo run ;;
        MISMATCH)
            if [ "$(cat "$BUILD/$1/go.exit" 2>/dev/null)" != "$(cat "$BUILD/$1/gada.exit" 2>/dev/null)" ]; then
                echo run
            else
                echo diff
            fi ;;
        *) echo - ;;
    esac
}

# Compiler: always rebuild (cheap, and stale binaries would lie).
echo "=== conformance: building compiler/bin/gada ==="
(cd "$ROOT/compiler" && go build -o ./bin/gada ./cmd/gada) || die "compiler build failed"

# Runtime: build gada_core once, serially, so the parallel per-case
# gprbuilds below find it up to date instead of racing on runtime/obj.
echo "=== conformance: building runtime (gada_core.gpr) ==="
mkdir -p "$BUILD"
if ! gprbuild -q -p -P "$GADA_RUNTIME" -XARCH="$(gpr_arch)" >"$BUILD/runtime-build.log" 2>&1; then
    cat "$BUILD/runtime-build.log" >&2
    die "runtime build failed (log: $BUILD/runtime-build.log)"
fi

JOBS="${CONFORMANCE_JOBS:-$(getconf _NPROCESSORS_ONLN 2>/dev/null || sysctl -n hw.ncpu 2>/dev/null || echo 4)}"
echo "=== conformance: $NCASES case(s), $JOBS parallel, timeout ${TIMEOUT}s, logs in ${BUILD#"$ROOT"/}/ ==="
xargs -n1 -P "$JOBS" "$ROOT/tools/conformance.sh" --one <"$CASES_FILE"

# ---------------------------------------------------------------- summary
pass=0; known=0; fixed=0; newfail=0; broken=0; restaged=0
SUMMARY="$BUILD/summary.tsv"
printf 'case\tresult\tverdict\ttag\tdetail\tstage\n' >"$SUMMARY"
printf '%-30s %-10s %-11s %-18s %s\n' CASE RESULT VERDICT TAG DETAIL
while read -r c; do
    r="$BUILD/$c/result"
    if [ -f "$r" ]; then
        status="$(cut -f1 "$r")"; detail="$(cut -f2- "$r")"
    else
        status="NO_RESULT"; detail="harness produced no result (see $BUILD/$c/)"
    fi
    tag="$(known_tag "$c")"
    stage="$(fail_stage "$c" "$status")"
    if [ "$status" = GO_FAIL ] || [ "$status" = NO_RESULT ]; then
        verdict="BROKEN"; broken=$((broken + 1))
    elif [ "$status" = PASS ]; then
        if [ -n "$tag" ]; then verdict="UNLISTME"; fixed=$((fixed + 1))
        else verdict="ok"; pass=$((pass + 1)); fi
    else
        if [ -z "$tag" ]; then verdict="NEW-FAIL"; newfail=$((newfail + 1))
        elif [ "$stage" != "$(known_stage "$c")" ]; then
            verdict="STAGE"; restaged=$((restaged + 1))
            detail="fails at $stage, KNOWN_FAILURES says $(known_stage "$c"): $detail"
        else verdict="known"; known=$((known + 1)); fi
    fi
    printf '%s\t%s\t%s\t%s\t%s\t%s\n' "$c" "$status" "$verdict" "${tag:--}" "$detail" "$stage" >>"$SUMMARY"
    printf '%-30s %-10s %-11s %-18s %s\n' "$c" "$status" "$verdict" "${tag:--}" "$(echo "$detail" | cut -c1-90)"
done <"$CASES_FILE"

echo
echo "conformance: $NCASES case(s): $pass pass, $known known failure(s), $fixed newly passing, $newfail new failure(s), $restaged changed stage, $broken broken"
echo "conformance: table at ${SUMMARY#"$ROOT"/}"
rc=0
if [ "$fixed" -gt 0 ]; then
    echo "conformance: FAIL — these KNOWN_FAILURES cases now pass; remove their lines from tests/conformance/KNOWN_FAILURES:" >&2
    awk -F'\t' '$3 == "UNLISTME" { print "  " $1 }' "$SUMMARY" >&2
    rc=1
fi
if [ "$newfail" -gt 0 ]; then
    echo "conformance: FAIL — these cases fail and are not in KNOWN_FAILURES (fix them; logs under ${BUILD#"$ROOT"/}/<case>/):" >&2
    awk -F'\t' '$3 == "NEW-FAIL" { print "  " $1 ": " $5 }' "$SUMMARY" >&2
    rc=1
fi
if [ "$restaged" -gt 0 ]; then
    echo "conformance: FAIL — these KNOWN_FAILURES cases now fail at a different stage than listed (fix the regression, or update the stage column):" >&2
    awk -F'\t' '$3 == "STAGE" { print "  " $1 ": " $5 }' "$SUMMARY" >&2
    rc=1
fi
if [ "$broken" -gt 0 ]; then
    echo "conformance: FAIL — the Go reference build/run failed for these cases (the case program is broken):" >&2
    awk -F'\t' '$3 == "BROKEN" { print "  " $1 ": " $5 }' "$SUMMARY" >&2
    rc=1
fi
[ "$rc" -eq 0 ] && echo "conformance: OK"
exit "$rc"
