---
name: earth-testing
description: >-
  Guides wide, high-signal testing in EarthBuild using Go 1.27 stdlib tools and project conventions:
  table-driven unit tests, fuzzing (`testing.F`), property-based invariants, deterministic concurrency
  (`testing/synctest`), `-race`, fault injection (`testing/iotest`, `testing/fstest`), differential
  testing, benchmarks (`b.Loop()`), shell-script tests, and Earthfile E2E tests (`./tests`). Use when
  designing, adding, expanding, or auditing tests in EarthBuild.
---

# EarthBuild Wide Testing Guide

Use stdlib-first testing techniques (no new Go dependencies) matched to the failure modes of the code you are changing. Copy-ready Go 1.27 + `testify` templates live in [patterns.md](./references/patterns.md).

## 1. Testing Strategy Matrix

Pick every layer that pays off for the code shape—do not stop at happy-path table tests:

| Code Shape | Recommended Test Layers | Why |
| :--- | :--- | :--- |
| Lexers, parsers, escapers, expanders, path normalizers, hashers | Table tests + **`testing.F` fuzz** + **property invariants** | Pure and fast (millions of execs/sec); catches panics, NULs, bare CR, UTF-8 splits, stray `\`, and edge-case bugs table tests miss. |
| Composite/structured property checks (structs, slices, maps) | **`testing.F` fuzz** *(primitive params or `[]byte` cursor)* | Pass struct fields directly to `f.Fuzz`, or decode variable-length slices/trees from a `[]byte` cursor—gives coverage guidance, shrinking, and `testdata/fuzz/` regression replay without `testing/quick`. |
| Optimized or custom algorithms replacing a simpler version | **Differential / oracle** checks inside `f.Fuzz` | Proves parity against a simple reference model across mutated inputs. |
| Goroutines, retries, backoff, timeouts, caches, cancellation | **`testing/synctest`** + **`-race`** | Replaces flaky `time.Sleep` with instant virtual clocks and deterministic `synctest.Wait()` synchronization. |
| Streaming I/O, readers/writers, temp files, HTTP clients | `t.TempDir()`, `httptest`, **`testing/iotest`**, **`testing/fstest`** | Exercises partial reads, mid-stream errors, timeouts, and permission/cleanup paths without mocks. |
| LLB lowering / converter / interpreter logic | Sociable unit tests with minimal inline fakes | Verifies real graph/op invariants without coupling to mock call sequences. |
| Hot paths (lexing, hashing, large-input loops) | **`for b.Loop()`** benchmarks (`-benchmem`) | Measures real ns/op and allocs/op before any optimization (and prevents quadratic regressions). |
| Earthfile syntax, CLI flags, caching, outputs, `WITH DOCKER`, `buildkitd` | E2E tests in `./tests/*.earth` | Covers end-to-end BuildKit behavior that unit tests cannot reproduce. |
| Embedded shell scripts (`buildkitd/*.sh`, `scripts/*.sh`) | `earth +unit-test-scripts` + `shellcheck` | Catches POSIX shell bugs and quoting defects. |

**Avoid:**
- Mock generators (`mockgen`, `gomock`, `testify/mock`) and third-party fuzz/property libraries.
- `testing/quick` (frozen and proposed for deprecation in `golang/go#70304`: no shrinking, no coverage guidance, legacy `math/rand`)—use `testing.F` instead.
- Wall-clock `time.Sleep` for goroutine coordination or timeout assertions.
- Heavy chaos testing on pure frontend/compiler logic (prefer deterministic fault injection and unit tests for temp-file/error paths).
- Asserting `want` with invented metrics or adding unmeasured micro-optimizations.

## 2. EarthBuild Conventions & Pitfalls

- **Go 1.27 (`go.mod`):** Use `t.Context()` / `f.Context()` / `b.Context()` and `for b.Loop()` (no `b.ResetTimer()`).
- **Assertions:** Use `github.com/stretchr/testify` (`require` for fatal checks/errors, `assert` for value checks) and name expected values `want` instead of `expected`. Do not add Go dependencies unless explicitly requested.
- **Parallelism & `synctest` panic guards:**
  - Call `t.Parallel()` on safe top-level tests (and I/O or `synctest` subtests).
  - **Never** call `t.Parallel()` or `t.Run()` on the inner `*testing.T` inside `synctest.Test(t, func(t *testing.T) { ... })`—call them on the outer `t` only.
  - **Never** call `t.Parallel()` in any test/ancestor that calls `t.Setenv`, `t.Chdir`, or mutates globals.
- **`Earthfile` `+fuzz-test` auto-discovery:** `earth +fuzz-test` auto-discovers every `Fuzz*` function across `--pkgname` (default `./...`) and runs each with `--fuzztime` (default `8s`, e.g., `earth +fuzz-test --fuzztime=1m`). When calling `go test -fuzz=` directly, remember Go allows only **one** matching fuzz function per package per invocation—anchor each with `-fuzz=^FuzzName$`.
- **`Earthfile` `+code` staging:** When adding a new package directory or `testdata/`, verify it is copied into `+code` in `Earthfile` so `earth +unit-test` and `earth +fuzz-test` include it.
- **ABNF & `buildkitd` guardrails:**
  - Parser tests must match [internal/earthfile/earthfile.abnf](../../../internal/earthfile/earthfile.abnf).
  - Local container-runtime E2E tests **must** run against a freshly built `earth ./buildkitd+buildkitd`, never stale published images.

## 3. Test Expansion Checklist

Before wrapping up a non-trivial feature or bug fix, check:
1. **Boundary inputs:** `nil`, zero value, empty string/slice, `\x00` NUL, `\r\n` vs bare `\r`, multibyte UTF-8, max/overflow integers, duplicate/conflicting paths.
2. **Property invariants:** Can any function be checked inside `f.Fuzz` for idempotency, round-trip, canonical form, bounds, or never-erroring output?
3. **Failure & cancellation paths:** Context cancellation (`ctx.Done()`), short/erroring reads (`iotest.ErrReader`), cleanup when an intermediate step fails.
4. **Concurrency safety:** Does `go test -race` pass? Are goroutines guaranteed to exit before the test returns?
5. **User-facing behavior:** Does it need a targeted E2E case in `./tests/*.earth` wired into `tests/Earthfile`?

## 4. Verification Commands

Run only what applies to the change:

```bash
# Unit tests with race detector (bypass cache)
go test -race -count=1 ./<pkg>/...

# Run a single fuzz target (regular `go test` only replays seeds)
go test -run=^$ -fuzz=^Fuzz<Name>$ -fuzztime=30s ./<pkg>

# Benchmarks with allocation stats
go test -run=^$ -bench=^Benchmark<Name>$ -benchmem ./<pkg>

# Project lifecycle targets
earth +unit-test --pkgname=./<pkg>/...
earth +fuzz-test
earth +unit-test-scripts
earth +lint
```

*(Any failing fuzz input saved under `<pkg>/testdata/fuzz/<FuzzName>/` is replayed automatically by normal `go test`—keep minimized regression seeds committed once fixed.)*
