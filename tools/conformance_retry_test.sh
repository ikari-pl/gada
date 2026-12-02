#!/usr/bin/env bash
# tools/conformance_retry_test.sh: regression test for the re-run rule of
# tools/conformance.sh (a case whose exit code differs from Go's passes only
# if Go itself also gives GADA's stdout and exit code).
#
# Runs lang_goroutine_panic_wake, where GADA prints "start" and exits 2,
# against a `go` whose built binary is replaced by a script:
#   race    exits 0 three times, then 2   -> the gate must pass
#   fixed   always exits 0                -> the gate must fail
#   stdout  exits 2 with other output     -> the gate must fail
# Exits 0 when all three behave, 1 otherwise.
set -u

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CASE_NAME=lang_goroutine_panic_wake
REAL_GO="$(command -v go)" || { echo "conformance_retry_test: no go on PATH" >&2; exit 1; }
export REAL_GO
TMP="$(mktemp -d -t gada-retry.XXXXXX)" || exit 1
trap 'rm -rf "${TMP:?}"' EXIT

mkdir "$TMP/bin"
cat >"$TMP/bin/go" <<'SHIM'
#!/usr/bin/env bash
"$REAL_GO" "$@" || exit $?
case "${1:-} ${2:-} ${3:-}" in
"build -o "*/lang_goroutine_panic_wake)
    cat >"$3" <<'FAKE'
#!/usr/bin/env bash
n=$(($(cat "$0.n" 2>/dev/null || echo 0) + 1))
echo "$n" >"$0.n"
case "$RETRY_MODE" in
    race) echo start; [ "$n" -ge 4 ] && exit 2; exit 0 ;;
    fixed) echo start; exit 0 ;;
    stdout) echo other; exit 2 ;;
esac
FAKE
    chmod +x "$3" ;;
esac
SHIM
chmod +x "$TMP/bin/go"

bad=0
for mode in race fixed stdout; do
    RETRY_MODE=$mode CONFORMANCE_BUILD="$TMP/$mode" PATH="$TMP/bin:$PATH" \
        "$ROOT/tools/conformance.sh" "$CASE_NAME" >"$TMP/$mode.log" 2>&1
    rc=$?
    want=fail; [ "$mode" = race ] && want=pass
    got=fail; [ "$rc" -eq 0 ] && got=pass
    marker='NEW-FAIL'; [ "$mode" = race ] && marker='go is nondeterministic: exited 0, then 2 on retry 3'
    if [ "$got" = "$want" ] && grep -q "$marker" "$TMP/$mode.log"; then
        echo "conformance_retry_test: $mode: ok (gate: $got)"
    else
        echo "conformance_retry_test: $mode: FAIL (gate: $got, want $want with '$marker')" >&2
        cat "$TMP/$mode.log" >&2
        bad=1
    fi
done
exit $bad
