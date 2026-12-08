#!/bin/bash
# Run inside the gnat-llvm-spike:21 image, from the directory holding this script:
#   docker run --rm -v "$PWD":/work -w /work gnat-llvm-spike:21 ./build.sh
# Produces out/<variant>-O<n>.{genmc,posix}.{bc,ll} (whole program: harness + ring linked with llvm-link),
# native executables out/<variant>-O<n>.posix.exe, and out/undefined-<variant>-O<n>.txt.
set -euo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
OUT="$HERE/out"; rm -rf "$OUT"; mkdir -p "$OUT"
#            name               ring source dir   config dir
VARIANTS=("ring_ok              src_intrinsics    cfg_ok"
          "ring_ok_casacq       src_intrinsics    cfg_ok_casacq"
          "ring_std             src_std           cfg_ok"
          "ring_bug_publish     src_intrinsics    cfg_bug_publish"
          "ring_bug_relaxed     src_intrinsics    cfg_bug_relaxed")
for line in "${VARIANTS[@]}"; do
  read -r name rdir cdir <<<"$line"
  for opt in 0 1 2; do
    for os in genmc posix; do
      tag="$name-O$opt.$os"; tmp="$OUT/tmp-$tag"; mkdir -p "$tmp"
      flags=(-O$opt -gnat2022 -gnatec="$HERE/gnat.adc" -I"$HERE/src" -I"$HERE/$rdir" -I"$HERE/$cdir" -I"$HERE/os_$os")
      ( cd "$tmp"
        for src in "$HERE/src/harness.adb" "$HERE/$rdir/ring.adb" "$HERE/os_$os/platform.adb"; do
          llvm-gcc -c -emit-llvm "${flags[@]}" "$src"    # bitcode  (-S -emit-llvm gives .ll)
          [ $os = posix ] && llvm-gcc -c "${flags[@]}" "$src"   # native object
        done
        llvm-link harness.bc ring.bc platform.bc -o "$OUT/$tag.bc"
        llvm-dis "$OUT/$tag.bc" -o "$OUT/$tag.ll"
        llvm-nm --undefined-only "$OUT/$tag.bc" | awk '{print $NF}' | sort > "$OUT/undefined-$tag.txt"
        if [ $os = genmc ]; then
          # GNAT-LLVM emits __atomic model 0 (relaxed) as LLVM "unordered", which is weaker than
          # C/C++ relaxed ("monotonic"). "-mono" = same module with unordered rewritten to monotonic.
          sed -E 's/^(.*(load|store) atomic .*) unordered,/\1 monotonic,/' "$OUT/$tag.ll" > "$OUT/$tag-mono.ll"
          llvm-as "$OUT/$tag-mono.ll" -o "$OUT/$tag-mono.bc"
        else
          clang -pthread harness.o ring.o platform.o -o "$OUT/$tag.exe"   # no gnatbind, no libgnat
        fi
      )
      rm -rf "$tmp"
    done
  done
done
echo "== undefined symbols per module =="; (cd "$OUT" && for f in undefined-*.txt; do echo "$f: $(tr '\n' ' ' < $f)"; done)
