#!/bin/bash
# Run inside the GenMC image:  ../genmc-run.sh bash c-ring/run-all.sh
# Prints one line per (variant, config, model): verdict | executions | blocked | time
cd "$(dirname "$0")"
run() {
	local label="$1"; shift
	local out; out=$(genmc --disable-estimation "$@" ring.c 2>&1); local rc=$?
	local verdict; verdict=$(echo "$out" | grep -m1 -E "^Error: |^Warning: |No errors were detected" | sed 's/No errors were detected./OK/')
	local detail; detail=$(echo "$out" | grep -m1 -E "Assertion violation" )
	local ex; ex=$(echo "$out" | sed -n 's/Number of complete executions explored: //p')
	local bl; bl=$(echo "$out" | sed -n 's/Number of blocked executions seen: //p')
	local tm; tm=$(echo "$out" | sed -n 's/Total wall-clock time: //p')
	printf "%-34s rc=%-2s exec=%-6s blocked=%-6s time=%-7s %s %s\n" "$label" "$rc" "$ex" "${bl:-0}" "$tm" "$verdict" "$detail"
}
MODELS="${MODELS:-rc11 imm arm8 tso sc}"
echo "## correct baseline"
for m in $MODELS; do
	run "base T1 I3 C2 $m" -$m
	run "base T2 I3 C2 $m" -$m -- -DNTHIEVES=2
	run "base T2 I4 C2 P2 $m" -$m -- -DNTHIEVES=2 -DNITEMS=4 -DOWNER_POPS=2
	run "base T2 I4 C4 P2 $m" -$m -- -DNTHIEVES=2 -DNITEMS=4 -DCAP=4 -DOWNER_POPS=2
done
run "base T3 I4 C4 P2 rc11" -rc11 -- -DNTHIEVES=3 -DNITEMS=4 -DCAP=4 -DOWNER_POPS=2
run "base T3 I4 C4 P2 rc11 no-SR" -rc11 -disable-sr -- -DNTHIEVES=3 -DNITEMS=4 -DCAP=4 -DOWNER_POPS=2
echo "## buggy variants (1 thief, 3 items, cap 2)"
for b in BUG_TAIL_FIRST BUG_TAIL_RELAXED BUG_POP_NO_CAS BUG_GRAB_NO_RECHECK PLAIN_SLOTS; do
	for m in $MODELS; do run "$b $m" -$m -- -D$b; done
done
echo "## BUG_GRAB_NO_RECHECK with -disable-ipr (turns the unordered-writes stop into the real assertion)"
for m in rc11 sc; do run "BUG_GRAB_NO_RECHECK $m no-ipr" -$m -disable-ipr -- -DBUG_GRAB_NO_RECHECK; done
