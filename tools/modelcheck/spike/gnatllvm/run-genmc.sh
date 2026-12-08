#!/bin/sh
# Run GenMC (RC11) over the Ada-originated bitcode. Run from the shared folder: ./gnatllvm/run-genmc.sh
cd "$(dirname "$0")/.." || exit 1
for v in ring_ok ring_ok_casacq ring_std ring_bug_publish ring_bug_relaxed; do
  for o in O0 O1 O2; do
    for m in "" "-mono"; do
      f=gnatllvm/ir/$v-$o.genmc$m.bc
      out=$(timeout 300 ./genmc-run.sh genmc -rc11 --disable-estimation /shared/$f 2>&1)
      res=$(echo "$out" | grep -E "Error|ERROR|BUG|No errors|Number of complete|Assertion|race|violation|Cannot" | tr '\n' ';' | cut -c1-230)
      echo "$v-$o$m: $res"
    done
  done
done
