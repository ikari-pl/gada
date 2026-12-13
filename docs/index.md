---
layout: home
title: GADA — Go on Ada
---

**GADA transpiles Go source to Ada source and runs it on the GCC Ada
toolchain.** The output executes against a Go-semantics-preserving
runtime library written in Ada: goroutines on an M:N scheduler over Ada
tasks, channels on protected objects, slices and maps as Ada generics,
GC via Boehm. The aim: a Go program that builds with `gprbuild` into a
single static executable for any GCC-Ada target, including platforms
the Go reference compiler doesn't support.

> **Status: early development.** The runtime is real and heavily
> tested; the transpiler accepts only a **restricted subset of Go**
> today, and the stdlib ports cover **about a fifth** of the APIs of the
> packages they name. Both gaps are measured below and are the active
> roadmap work ([Phase 9](https://github.com/ikari-pl/gada/blob/main/roadmap/09-language-completeness.md),
> [Phase 10](https://github.com/ikari-pl/gada/blob/main/roadmap/10-stdlib-completion.md)).

[Repo](https://github.com/ikari-pl/gada) ·
[Roadmap](https://github.com/ikari-pl/gada/tree/main/roadmap) ·
[ADRs](https://github.com/ikari-pl/gada/tree/main/docs/adr) ·
[Known differences](https://github.com/ikari-pl/gada/blob/main/docs/imperfections.md) ·
[CI](https://github.com/ikari-pl/gada/actions)

---

## Quick start

```sh
git clone https://github.com/ikari-pl/gada.git
cd gada
make ci                                  # lint + compiler tests + Ada runtime tests + coverage gate
make example HELLO=hello                 # transpile, gprbuild, run, diff against expected output
make example HELLO=crypto_suite          # sha256 + hmac + AES-GCM + hex, end to end
make stdlib-test PKG=crypto.aes          # one AUnit suite (FIPS-197 / SP 800-38A KATs)
```

Everything in *What works today* is backed by a command that exits 0
in CI. Everything under *Goals* is not built yet, and says so.

---

## What works today

*Last updated 2026-12-13 (work-stealing scheduler, `time.Sleep` parks the goroutine, benchmarks against Go).*

Roadmap phases 0–8 are `DONE` against the criteria they were given.
A 2026-11-30 audit found those criteria too weak to catch the gaps
listed below; Phases 9–10 now close them before any new feature work.
Progress is measured by the Go-vs-GADA conformance corpus: **123 of 180
cases** produce the same stdout and exit code as `go run` (Go 1.27). On
2026-11-30, 50 of 112 did.

### The pipeline

```
Go source ──► go/parser + go/types (typed AST) ──► GADA IR ──► Ada source ──► gprbuild ──► static binary
```

The front-end is the Go team's own tooling (`go/ast`, `go/types`,
`golang.org/x/tools/go/packages`); we never parse Go ourselves.

### Go language: a restricted subset

Works, end to end (each item has conformance cases diffed against `go run`):

- Functions, including **multi-value returns, named results** and `_`;
  calls to functions declared later in the file
- Structs with scalar fields, methods, interfaces with **compile-time
  structural dispatch**, type switches, type assertions (single-value
  and comma-ok)
- `x++`, `x += y`, `:=` anywhere in a function, package-level `var` and
  `const` (initialised in Go's dependency order), `func init()`
- **Go's integer types** (ADR-0012): `int` is word-sized and wraps on
  overflow like Go; sized and unsigned kinds, conversions, typed
  constants, rune and character literals, `string(r)`
- Slices and maps of scalar types (index, append, len/cap, make);
  `range` over slices, strings (by rune), maps, integers and channels;
  `if`, `for`, bare `break`/`continue`; `&&`/`||` short-circuit
- **Function literals that do not outlive their function** (ADR-0013):
  deferred, called immediately, or bound to a local that is only called.
  They capture enclosing variables by reference
- **Goroutines** (`go f(x)` on a named function, from any function) on
  an M:N scheduler; the garbage collector scans goroutine stacks and
  pending `go` arguments; **channels** (buffered and unbuffered; a receive from
  a closed channel yields the zero value), **`select`** (incl. comma-ok
  receive and `select {}`), `close`
- **`defer`, `panic`, `recover` with Go semantics**: panic values are
  `any`; `recover()` returns nil with no panic in flight and works only
  when called directly by a deferred function; panics inside deferred
  calls, runtime errors (index out of range, divide by
  zero) and re-panics behave as in Go; `defer func(){ … recover() … }()`
  can set named results; an unrecovered panic in any goroutine ends the
  program with exit code 2
- `reflect.TypeOf` / `reflect.ValueOf` and basic struct walking
- `(value, error)` results from **stdlib** calls (`data, err := os.ReadFile(p)`)

**Not yet supported** (each fails at `gada build` with a diagnostic,
never a wrong answer; tracked in
[Phase 9](https://github.com/ikari-pl/gada/blob/main/roadmap/09-language-completeness.md)):
expression `switch`, labelled `break`/`continue`; function literals that
escape (returned, stored, passed, `go func(){…}()`) and `defer` inside a
loop, both next in line now that the collector scans goroutines; arithmetic
on scalar `byte`/`uint8`; defined types over integer kinds; `float32`;
fixed-size arrays `[N]T`; `string` fields in structs; `map[string]V`;
`[]string{…}` and elided composite literals; direct (non-interface)
method calls and pointer receivers; `fmt` beyond `Println` of strings and
integers (`Sprintf`, `Printf`, `Errorf`, printing a `bool`); generics;
names that differ only in case. The shipped examples are written around
these limits.

### Runtime (`runtime/`: 100% line coverage net of documented exclusions)

| Layer | Provides |
|---|---|
| `GADA.Core` | slices, maps, defer, panic/recover, GC interface (Boehm-Demers-Weiser) |
| `GADA.Async` | M:N goroutine scheduler (libco, amd64 + arm64), bounded/unbounded channels, select, timers, race detector (best-effort) |
| `GADA.Reflect` | type metadata, interface registry, `TypeOf`/`ValueOf` |
| `GADA.Std` | the Go standard-library ports below |

### Stdlib packages: partial ports

**API** is the share of the package's exported Go funcs and methods
that exist in the Ada port (name-level audit, 2026-11-30). Reaching
them from Go source is narrower still, because of the compiler limits
above; the *Usable from Go* column lists what is proven end to end.

| Package | API | Usable from Go today (diffed against `go run`) |
|---|---|---|
| `strings` | 44% | `ToUpper`, `Split`, `ReplaceAll`, `Repeat`, `Contains`, `Fields` |
| `strconv` | 19% | `Itoa`, `Atoi`, `Quote` |
| `fmt` | 22% | `Println` of strings/ints (via the Phase 1 path) |
| `errors` | 67% | — |
| `bytes` | 22% | `Contains` |
| `io` | 31% | `ReadAll(resp.Body)` |
| `bufio` | 29% | — |
| `os` | 11% | `ReadFile`, `Args` |
| `sync` | 53% | package-level `Mutex` `Lock`/`Unlock` |
| `time` | 21% | `Sleep`, `After`, `Millisecond` |
| `runtime` | 8% | `NumGoroutine` |
| `net` | 17% | — |
| `net/http` | 9% | `Get`, `Post`, `HandleFunc`, `ListenAndServe` (the `http_echo` shape) |
| `encoding/json` | 4% | `Marshal`/`Unmarshal` of ints and of structs with scalar (int, bool, float) fields |
| `crypto/sha256`, `sha512`, `md5`, `sha1` | 25–100% | `Sum256`, `Sum512`, `md5.Sum`, `sha1.Sum` |
| `crypto/hmac`, `aes`, `cipher` | 43–100% | the `crypto_suite` sequence (`hmac.New/Write/Sum/Equal`, `aes.NewCipher`, `cipher.NewGCM` `Seal`/`Open`) |
| `encoding/hex` | 31% | `EncodeToString` |
| `hash/crc32`, `crc64`, `fnv`, `adler32` | 50–75% | `crc32.ChecksumIEEE`, `crc64.Checksum`, `adler32.Checksum` (`fnv` waits on stdlib-typed values) |
| `encoding/base64`, `binary`, `csv`, `xml` | 0–17% | — |

Where a function *is* ported, correctness is pinned against **real Go
1.27**: hash, HMAC and AES vectors come from NIST CAVS / FIPS-197 /
SP 800-38A and from `go run` on the same inputs, and the Ada ports must
match byte for byte.

### End-to-end examples (each diffed against expected output in CI)

`hello` · `collections` (slices/maps/defer/panic/recover) ·
`ping_pong` (1M-iteration 2-goroutine channel relay) ·
`iface_dispatch` (interface dispatch + type switch + reflection) ·
`wordcount` (os.ReadFile + strings) · `timer_pool` (timers + sync) ·
`http_echo` (HTTP server on a port) · `json_roundtrip` ·
`crypto_suite` (SHA-256, HMAC, AES-256-GCM, hex)

---

## How it works (and how we know)

- **Layered runtime**: `GADA.Std` → `GADA.Reflect` → `GADA.Async` →
  `GADA.Core`, each depending only on the layers below it. (The
  layers currently build as one static library, `gada_core`; linking a
  program without `GADA.Async` is a design goal, not yet a tested
  configuration.)
- **CI gates**: build + `go test` + golangci-lint + the Ada AUnit suites
  + a 100% line-coverage gate on `runtime/` (per-line exclusions only,
  each with rationale in `runtime/COVERAGE.md`) + per-example output
  diffs + the **Go-vs-GADA conformance corpus** (`make conformance`):
  every case under `tests/conformance/` is built with Go and with GADA
  and must produce the same stdout and exit code. Known gaps are listed
  in `tests/conformance/KNOWN_FAILURES`, which works as a ratchet: a new
  failure fails CI, and a case that starts passing must be removed from
  the list. Coming in Phase 10: a stdlib API-coverage gate.
- **Vectors, not vibes**: expected values are pinned from Go 1.27 via
  `go run`.

---

## Where GADA differs from stock Go today

Beyond the subset limits above (full list in
[docs/imperfections.md](https://github.com/ikari-pl/gada/blob/main/docs/imperfections.md)):

- **Strings are byte-oriented** in the stdlib ports: no rune decoding
  yet, so `ToUpper("café")` leaves `é` alone.
- **Map iteration order is deterministic**, not randomized as in Go.
- **Deadlock detection is conservative**: a true deadlock with
  goroutines still alive can hang instead of reporting.
- **v1 API deviations in ports**: `hmac.New` lowers to an explicit
  algorithm tag because the `hash.Hash` interface port lands later;
  `xml.Unmarshal` is single-root.
- **Error model**: Go's `(value, error)` stdlib results lower to Ada
  out-parameter procedures; the ports' `CONSTRAINT_ERROR` raises become
  the error half, so `if err != nil` works as written.
- **Main returning does not join goroutines** (matches Go; ADR-0011).
- **The timer service is not yet Ravenscar-compatible** (timed accept;
  ADR-0009).
- **Hosted amd64 and arm64 only** for now: libco's context switch is
  vendored for those two (ADR-0007).
- **Performance is not the goal**: we expect to be slower than `gc` on
  most workloads, and will report measured ratios against stock Go.
  On 15 benchmark programs on macOS, GADA is within twice Go's time
  on nine and faster than Go on three of those; five are 4 to 6
  times slower (spawning, many short goroutines, timers, a pipeline),
  and one that leans on `select` is about 40 times slower. Linux has
  not been measured since the scheduler changed (`runtime/PERF.md`,
  `tools/bench_goroutines.py`). Scheduler v2 (ADR-0014) sets a bar
  of twice Go's time and is in progress.
- **Programs are built at `-O2`.**
- **`time.Sleep` in a goroutine does not hold a thread**: the
  goroutine parks and its worker runs others, as in Go.
- **A goroutine may change OS thread** each time it blocks, as in Go.
  Ada code called from one must not keep per-thread state across a
  blocking call, or must pin the goroutine first
  (`Gada.Async.Scheduler.Pin`, the runtime side of
  `runtime.LockOSThread`).
- **Ada linked into a GADA program may not use `abort`** or
  `select ... then abort`: the binder refuses it
  (`runtime/gnat.adc`).
- **`GOMAXPROCS` in the environment sets the worker count**, as in Go.

---

## Roadmap

| Phase | Status | What lands |
|---|---|---|
| 9 — Go language completeness | **in progress** (118/175 conformance cases pass) | The constructs listed under *Not yet supported*, proven by the Go-vs-GADA conformance corpus |
| 10 — Stdlib completion | next | Every claimed package to 100% of its Go API, proven by the package's own Go tests transpiled through GADA |
| 11 — Verification: Go → SPARK | queued | `gada build -mode=spark` + `gnatprove` for the verifiable Go subset |
| 12 — Mixed Ada/Go codebases | queued | Transpiled Go packages `with`-able from Ada; Ada callable from Go via a `gada-import` directive |
| 13 — Real-world validation & 1.0 | queued | 3 real Go programs transpiled, built and run; measured performance vs stock Go |
| post-1.0 | sketched in `roadmap/future.md` | precise GC, cgo via `pragma Import`, WASM target, hot-reload |

---

## Goals: why build on GADA

None of these work yet; they are what the roadmap is building toward.

1. **Reach**: GCC's Ada frontend targets far more architecture/OS pairs
   than stock Go, so the aim is Go on AIX/POWER, Solaris/SPARC64,
   bare-metal ARM Cortex-M and similar. *Today: hosted amd64/arm64.*
2. **One static binary** per target, with no Go runtime install and no
   cgo toolchain. *Today: static runtime library; tested on macOS and
   Linux hosts only.*
3. **Concurrency with Ada's guarantees**: goroutine priorities,
   deadlines and ceiling locking; a Ravenscar-compatible scheduler for
   certification-track work. *Today: not implemented.*
4. **A verification path**: `gada build -mode=spark` + `gnatprove` to
   prove the SPARK-respecting subset of your Go code (Phase 11).
5. **Bidirectional interop**: Ada `with`s a transpiled Go package; Go
   calls Ada through a directive; one binary, no FFI (Phase 12).

---

*Status: early development. Phases 0–8 done to their original
criteria; Phase 9 in progress. License TBD.*
