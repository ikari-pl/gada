# Go-vs-GADA conformance corpus (seed)

Each directory is one `package main` Go program. A case **passes** when
`gada build` succeeds and the binary's output is byte-identical to
`go run` of the same source.

Run it with `make conformance` (every case) or
`make conformance CASE=a,b` (a subset); the driver is
[`tools/conformance.sh`](../../tools/conformance.sh). Per case it `go
build`s and runs the program (expected stdout + exit code), `gada build`s
the same source and runs that binary, and diffs the two — both produced
live, nothing expected is checked in. Each binary runs in a scratch copy
of its case directory with stdin from `/dev/null` and a timeout
(`CONFORMANCE_TIMEOUT`, default 60 s); logs, diffs and a `summary.tsv`
land under `build/conformance/`.

[`KNOWN_FAILURES`](KNOWN_FAILURES) is a ratchet: a listed case must
still fail (once it passes, delete its line), and any unlisted failure
fails the gate. Each line is tagged `lang:<area>` or `std:<pkg>` by the
first blocker the case hits, and records the stage the case fails at
(`build`, `run` for an exit-code mismatch or hang, `diff` for a stdout
mismatch); a listed case that starts failing at another stage also
fails the gate, so a build failure cannot turn into a silent miscompile
unnoticed.

The harness sets up the toolchain itself, identically locally and in CI:
it prefers the Alire `gnat_native`/`gprbuild` toolchains, pins
`MACOSX_DEPLOYMENT_TARGET=15.0` on macOS 26+ (the GNAT 15 driver rejects
newer version numbers), adds Homebrew's lib dir to `LIBRARY_PATH` when
libgc lives there, and sets `GADA_GC_LDFLAGS` from `pkg-config bdw-gc`.

The corpus was seeded from the 2026-11-30 stdlib/language audit.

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
