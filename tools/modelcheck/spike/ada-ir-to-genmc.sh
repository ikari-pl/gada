#!/bin/bash
# Make a GNAT-LLVM whole-program module digestible by GenMC's interpreter.
#   ada-ir-to-genmc.sh in.ll|in.bc out.bc [entry,and,thread,function,names]
# Why: GNAT-LLVM returns `out` scalars / small records as LLVM struct values built from struct
# CONSTANTS (`insertvalue %T { i8 0, i32 undef }, ...`); GenMC's interpreter (LLVM ExecutionEngine
# getConstantValue) aborts on them: "Constant unimplemented for type: %ring__get_RET".
# Inlining the callee into its callers + instcombine folds the insertvalue/extractvalue pairs away;
# internalize + globaldce then drops the now-unused out-of-line copies.
# Only inlining/scalar cleanups are run (no vectoriser, no store merging) to avoid mixed-size accesses.
set -euo pipefail
in="$1"; out="$2"; keep="${3:-main}"
tmp="$(mktemp --suffix=.ll)"
llvm-dis < "$in" 2>/dev/null > "$tmp" || cp "$in" "$tmp"
sed -E -i 's/ (noinline|optnone)//g' "$tmp"
opt -inline-threshold=1000000 -internalize-public-api-list="$keep" \
    -passes='internalize,cgscc(inline),function(instcombine<no-verify-fixpoint>,sroa,instcombine<no-verify-fixpoint>),globaldce' \
    "$tmp" -o "$out"
rm -f "$tmp"
