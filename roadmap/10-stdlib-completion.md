# Phase 10 — Stdlib completion: every claimed package to 100% of its Go API

[← Phase 9](09-language-completeness.md) · [Index](README.md) · Next: [Phase 11 →](11-verification-spark.md)

**Status:** `NOT_STARTED`
**Prerequisites:** [Phase 9](09-language-completeness.md) `DONE`
**Goal:** Take each of the 30 packages that Phases 5–8 shipped
(`errors` … `encoding/xml`) from a partial port to **100% of its
exported Go API, usable from Go source**, proven by the package's own Go
tests transpiled through GADA.

**What "100%" means here.** Every exported func, type, method, const
and var of the package, at the Go version the vectors are pinned to
(1.27), is implemented *and* reachable from Go source, minus entries in
`runtime/STDLIB_EXCLUSIONS.md`. An exclusion needs a one-line rationale
(e.g. "Go 1.27 json/v2 legacy-semantics option; no v1 caller exists",
"`os.Chown`: no ownership model on target X") and **owner approval** —
same discipline as `runtime/COVERAGE.md` line exclusions. Exclusions are
the exception, not the plan.

**Baseline (2026-11-30, name-level audit, `tools/stdlib_api_audit`).**
261 of 1,234 exported funcs+methods across the 30 packages exist in the
Ada specs (21%). Per package: `crypto/hmac`, `crypto/md5`, `crypto/sha1`
100%; `hash/crc64` 75%; `errors`, `hash/crc32`, `hash/fnv` 67%; `sync`
53%; `crypto/aes`, `crypto/sha256`, `hash/adler32` 50%; `strings` 44%;
`crypto/cipher` 43%; `encoding/hex`, `io` 31%; `bufio` 29%;
`crypto/sha512` 25%; `bytes`, `fmt` 22%; `time` 21%; `strconv` 19%;
`encoding/csv`, `net` 17%; `encoding/binary` 16%; `os` 11%;
`net/http` 9%; `encoding/xml`, `runtime` 8%; `encoding/json` 4%;
`encoding/base64` ~0% of the Go surface (the codec exists as
`Encode_Std` etc. but `base64.StdEncoding.…` is unreachable). Name
presence over-counts reachability: of 40 single-call Go probes (one
stdlib API each), 15 matched `go run`.

**Why this is a new phase rather than reopened Phases 5–8.** Those
phases met the criteria they were given (hand-picked function lists,
AUnit suites, one example each). The criteria were too weak to detect a
partial port; their done-notes stay as history, each now carrying a
scope note pointing here.

**Exit criterion:**

```sh
make stdlib-api-gate && \
for p in $(tools/stdlib_packages.sh); do make stdlib-go-test PKG=$p || exit 1; done && \
make conformance
```

`stdlib-api-gate` reports 100% (net of approved exclusions) for every
claimed package; every package's adapted Go test suite passes 100% of
its non-excluded tests; the conformance corpus has no `std:` known
failures.

## Items

- [ ] **Stdlib API gate (CI)**
      *Files:* `tools/stdlib_api_audit/` (Go module; seeded from the
      2026-11-30 audit tool), `runtime/STDLIB_API_BASELINE.txt`,
      `runtime/STDLIB_EXCLUSIONS.md`, `Makefile` (`stdlib-api-gate`),
      `.github/workflows/ci.yml`
      *Verify:* `make stdlib-api-gate`
      *Done when:* the gate lists Go's exported API per package via
      `go/types` and checks each symbol against the Ada spec using the
      emitter's own Go→Ada name mapping (shared code, not a copy). It
      fails if any package drops below its committed baseline, prints the
      new figure when one rises (the PR must bump the baseline), and
      emits the per-package table that the homepage's stdlib section is
      generated from (CI fails if `docs/index.md` disagrees).

- [ ] **`testing` support + adapted Go stdlib test corpus** (moved here
      from [Phase 13](13-validation-1.0.md); originally Phase 5's exit
      criterion, never run — see [05-stdlib-wave1.md](05-stdlib-wave1.md))
      *Files:* `compiler/` (`testing` lowering: `func TestX(t *testing.T)`
      discovery + driver, `t.Errorf`/`Fatalf`/`Run`/`Helper`), `runtime/src/gada-std-testing.*`,
      `stdlib/go-tests/<pkg>/` (Go 1.27 `*_test.go`, adapted only where
      a test depends on `internal/*` or `unsafe`; each adaptation
      commented), `tools/stdlib_go_test.sh`, `Makefile` (`stdlib-go-test`)
      *Verify:* `make stdlib-go-test PKG=strings` (runs; reports pass/fail/excluded counts)
      *Done when:* any package's adapted suite transpiles, builds and
      runs, printing per-test PASS/FAIL like `go test -v`; excluded tests
      are listed in `stdlib/go-tests/<pkg>/EXCLUDED` with rationale.

- [ ] **`unicode/utf8` + `unicode` ports** (prerequisite for rune-correct `strings`/`bytes`/`strconv`/`fmt`)
      *Files:* `runtime/src/gada-std-unicode*.{ads,adb}`, `compiler/internal/ir/stdlib.go`
      *Verify:* `make stdlib-api-gate PKG=unicode/utf8,unicode && make stdlib-go-test PKG=unicode/utf8 && make stdlib-go-test PKG=unicode`
      *Done when:* 100% API and tests; closes the "Stdlib wave 1 is
      byte-oriented: no rune decoding" imperfection once the wave-1
      packages below consume it.

- [ ] **Wave 1 to 100%: `errors`, `io`, `strings`, `bytes`, `strconv`, `bufio`, `fmt`** — one sub-item per package, in that order (each depends on the ones before it)
      *Files:* `runtime/src/gada-std-{errors,io,strings,bytes,strconv,bufio,fmt}.*`, matching AUnit suites
      *Verify (per package):* `make stdlib-api-gate PKG=$p && make stdlib-go-test PKG=$p && make stdlib-test PKG=$p`
      *Done when:* each package is 100% (net of exclusions) on both
      gates with runtime line coverage at 100%; `strings.Builder`,
      `strings.Reader`, `bytes.Buffer`, `bufio.Scanner`/`Reader`/`Writer`,
      `strconv.Parse*`/`Format*`/`Append*`, and `fmt`'s full verb set and
      `Scan*` family are present; `strconv.ParseFloat`'s subnormal
      misrounding imperfection is closed.

- [ ] **Wave 2 to 100%: `os`, `time`, `sync` (+ `sync/atomic` as its dependency), `runtime`**
      *Files:* `runtime/src/gada-std-{os,time,sync,runtime}.*`
      *Verify (per package):* `make stdlib-api-gate PKG=$p && make stdlib-go-test PKG=$p && make stdlib-test PKG=$p`
      *Done when:* 100% on both gates per package. Covers `os` env,
      process, file-mode, directory and `File` methods; `time.Format`/
      `Parse`/locations; `sync.Map`/`Pool`/`OnceValue`; `runtime` with
      per-target exclusions approved.

- [ ] **Wave 3 to 100%: `net`, `net/http`, `encoding/json`**
      *Files:* `runtime/src/gada-std-{net,http,json}.*`
      *Verify (per package):* `make stdlib-api-gate PKG=$p && make stdlib-go-test PKG=$p && make stdlib-test PKG=$p`
      *Done when:* 100% on both gates; includes IPv6 sockets (today
      v1 is IPv4-only), `http.Client`/`Server`/`ServeMux`/`Header`/
      cookies, and `json.Encoder`/`Decoder`/`MarshalIndent`/`RawMessage`/
      `Number` with reflection-driven Marshal for arbitrary types.

- [ ] **`hash.Hash` interface port; retire the v1 API deviations**
      *Files:* `runtime/src/gada-std-hash.*`, `runtime/src/gada-std-crypto-hmac.*`, `compiler/internal/translate/stdlib.go` (delete the `hmac.New` algorithm-tag rewrite), `runtime/src/gada-std-encoding-xml.*`
      *Verify:* `make conformance CASE=std_hmac_hash_iface,std_xml_multiroot`
      *Done when:* `hmac.New(sha256.New, key)` takes a real
      `func() hash.Hash`, every hash type satisfies `hash.Hash`/
      `Hash32`/`Hash64`, `xml.Unmarshal` handles more than a single root,
      and the special cases in `translate/stdlib.go` (`ListenAndServe`
      nil-handler, `Unmarshal` `&`-stripping, `Post` `bytes.NewReader`
      unwrapping, `hmac.New` tag) are replaced by general lowering.

- [ ] **Wave 4 to 100%: `hash/*`, `crypto/*`, `encoding/*`**
      *Files:* `runtime/src/gada-std-{hash,crypto,encoding}-*.*`
      *Verify (per package):* `make stdlib-api-gate PKG=$p && make stdlib-go-test PKG=$p && make stdlib-test PKG=$p`
      *Done when:* 100% on both gates per package (`sha256.New224`,
      `sha512` variants, `cipher` stream/AEAD modes, `base64`/`hex`/
      `binary`/`csv`/`xml` full surfaces incl. Encoder/Decoder types).

- [ ] **Docs reflect measured reality**
      *Files:* `docs/index.md`, `docs/imperfections.md`, `README.md`
      *Verify:* `make stdlib-api-gate` (includes the homepage-table check)
      *Done when:* the homepage stdlib table is generated from the gate,
      every closed imperfection moves to *Resolved*, and no page claims
      an API the gates do not prove.
