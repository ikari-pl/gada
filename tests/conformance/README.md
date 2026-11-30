# Go-vs-GADA conformance corpus (seed)

Each directory is one `package main` Go program. A case **passes** when
`gada build` succeeds and the binary's output is byte-identical to
`go run` of the same source.

This is the seed corpus from the 2026-11-30 stdlib/language audit. The
harness that runs it in CI (`make conformance`, a ratcheting
`KNOWN_FAILURES` list, toolchain setup) is the first item of
[Phase 9](../../roadmap/09-language-completeness.md) and does not exist
yet.

- `lang_*`: core Go language constructs.
- `std_<pkg>_<API>`: one stdlib API call each, written in the Go subset
  GADA already accepts, so a failure points at the stdlib, not the syntax.
- `std_idiom_*`: short idiomatic programs that use a package the way Go
  code usually does.

[`BASELINE-2026-11-30.tsv`](BASELINE-2026-11-30.tsv) records the result
of every case on that date: **16 of 82 pass, 0 produce wrong output, 66
fail to build** (first diagnostic included). It was produced on macOS
arm64 with the Alire GNAT 15.1 toolchain, `GADA_RUNTIME` set to
`runtime/gada_core.gpr`, `MACOSX_DEPLOYMENT_TARGET=15.0` (the GNAT 15
driver rejects macOS 26+ version numbers) and
`LIBRARY_PATH=/opt/homebrew/lib` (for `-lgc`).
