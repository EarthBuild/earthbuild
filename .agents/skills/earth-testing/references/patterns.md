# EarthBuild Testing Patterns (Go 1.27 + `testify`)

Copy-ready templates using only Go 1.27 stdlib and `github.com/stretchr/testify` (`require` / `assert`, `want` naming). No extra dependencies.

## 1. Fuzz + Property-Based Testing (`testing.F`)

Regular `go test` replays `f.Add(...)` seeds and any regression files in `testdata/fuzz/<FuzzName>/`; `-fuzz=^FuzzName$` explores mutated inputs. Combine fuzzing with algebraic invariants so every valid input checks meaningful properties.

```go
func FuzzChompHeredocContent(f *testing.F) {
	for _, seed := range []string{
		"",
		"\tline1\n\t\tline2\n",
		"  spaces kept\n\ttab stripped\r\n",
		"no-trailing-newline\t",
		"\x00\t\r\xff",
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, in string) {
		out := ChompHeredocContent(in)

		// Property 1: idempotent.
		assert.Equal(t, out, ChompHeredocContent(out), "want idempotent chomp")
		// Property 2: never grows and preserves newline count.
		assert.LessOrEqual(t, len(out), len(in))
		assert.Equal(t, strings.Count(in, "\n"), strings.Count(out, "\n"))
		// Property 3: no output line starts with TAB.
		for line := range strings.Lines(out) {
			assert.False(t, strings.HasPrefix(line, "\t"), "line still starts with tab: %q", line)
		}
	})
}
```

Good property ideas for EarthBuild:
- **Path normalizers:** non-error output starts with `/`, equals `path.Clean(out)`, contains no `\x00` or `..` segments.
- **Wildcard escapers:** output never returns `path.ErrBadPattern` from `path.Match`; literal paths match themselves after escaping.
- **Parsers:** never panic; AST invariants hold on every successful parse; source locations stay non-negative.
- **Hashers:** distinct inputs produce distinct hashes (or identical inputs hash identically across runs).

### Structured Inputs with `testing/quick` (Secondary)

Prefer `testing.F` for strings, bytes, and primitives (coverage-guided exploration, shrinking, and `testdata/fuzz/` regression replay). Because `testing/quick` is frozen (no shrinking, no coverage guidance, legacy `math/rand`), limit it to composite inputs (slices, maps, structs) where decoding from `[]byte` in `f.Fuzz` is awkward—and **always** supply a fixed-seed `rand.Rand` so CI tests remain deterministic:

```go
func TestSliceProperty_Quick(t *testing.T) {
	t.Parallel()

	cfg := &quick.Config{
		Rand:     rand.New(rand.NewSource(42)), // fixed seed avoids CI flake
		MaxCount: 200,
	}

	err := quick.Check(func(xs []string) bool {
		// Replace with the real invariant (e.g. round-trip, deduplication, ordering).
		return len(slices.Clone(xs)) == len(xs)
	}, cfg)
	require.NoError(t, err)
}
```

*(For differential checks on structured inputs, `quick.CheckEqual(fast, oracle, cfg)` compares two functions across the same generated arguments.)*

## 2. Deterministic Concurrency & Virtual Clocks (`testing/synctest`)

Use `synctest.Test` for timeouts, tickers, retries, and goroutine coordination. Never call `t.Parallel()` or `t.Run()` on the inner `t` inside `synctest.Test`, and avoid real OS network sockets inside the bubble (use `net.Pipe()` or in-memory channels).

```go
func TestRetry_TimeoutCancellation(t *testing.T) {
	t.Parallel() // Outer t only — never inside synctest.Test.

	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		done := make(chan error, 1)
		go func() {
			done <- waitUntilCanceled(ctx)
		}()

		time.Sleep(5*time.Second - time.Nanosecond)
		synctest.Wait()
		require.NoError(t, ctx.Err())

		select {
		case err := <-done:
			t.Fatalf("exited early with %v, want still waiting", err)
		default:
		}

		time.Sleep(time.Nanosecond)
		synctest.Wait()
		require.ErrorIs(t, <-done, context.DeadlineExceeded)
	})
}
```

Always ensure every goroutine started inside the bubble exits before `synctest.Test` returns—`synctest` fails the test if a goroutine leaks.

## 3. Stdlib Fault Injection (`testing/iotest`, `testing/fstest`, `net.Pipe`)

Exercise partial reads, mid-stream I/O failures, and timeouts without mocking `io.Reader` or `os`:

```go
func TestHashReader_Faults(t *testing.T) {
	t.Parallel()

	wantErr := errors.New("boom")

	t.Run("partial one-byte reads match full read", func(t *testing.T) {
		payload := []byte("earthbuild-heredoc-payload")
		full, err := hashStream(t.Context(), bytes.NewReader(payload))
		require.NoError(t, err)

		trickle, err := hashStream(t.Context(), iotest.OneByteReader(bytes.NewReader(payload)))
		require.NoError(t, err)
		assert.Equal(t, full, trickle)
	})

	t.Run("mid-stream error propagates", func(t *testing.T) {
		r := io.MultiReader(bytes.NewReader([]byte("prefix")), iotest.ErrReader(wantErr))
		_, err := hashStream(t.Context(), r)
		require.ErrorIs(t, err, wantErr)
	})
}
```

Other useful stdlib helpers:
- `iotest.HalfReader`, `iotest.DataErrReader`, `iotest.TimeoutReader`
- `fstest.MapFS` + `fstest.TestFS` for `fs.FS` implementations
- `net.Pipe()` for synchronous, socket-free stream tests (works inside `synctest`)
- `t.TempDir()` + `t.Cleanup()` for real filesystem behavior and leak checks

## 4. Differential / Oracle Testing

When optimizing or replacing straightforward logic, assert equivalence against a minimal reference implementation inside `f.Fuzz`:

```go
func FuzzFastPathMatchesOracle(f *testing.F) {
	f.Add("sample")
	f.Fuzz(func(t *testing.T, input string) {
		got, gotErr := fastImpl(input)
		want, wantErr := simpleOracle(input)
		assert.Equal(t, wantErr != nil, gotErr != nil)
		if wantErr == nil {
			assert.Equal(t, want, got)
		}
	})
}
```

## 5. Modern Benchmarks (`for b.Loop()`)

Setup before `for b.Loop()` is excluded automatically, and the compiler prevents dead-code elimination of work inside the loop.

```go
func BenchmarkHashCommand(b *testing.B) {
	cmd := sampleCommand()
	b.ReportAllocs()

	for b.Loop() {
		hashCommand(cmd)
	}
}
```

Run with `go test -run=^$ -bench=^BenchmarkHashCommand$ -benchmem ./<pkg>` (add `-count=10` and `benchstat` when comparing before/after numbers).

## 6. Earthfile E2E Tests (`tests/*.earth`)

Use E2E tests when behavior depends on Earthfile parsing + LLB + `buildkitd` + container execution:

1. Add `tests/<feature>.earth` with focused targets (one behavior per target, explicit `set -e` in `RUN <<EOF` scripts).
2. Wire it into the appropriate group in `tests/Earthfile` (following the pattern of `tests/heredoc.earth` and `BUILD +heredoc`).
3. When testing locally against a container runtime, rebuild the daemon first:
   ```bash
   earth ./buildkitd+buildkitd
   ```
   Never test against a stale published `buildkitd` image.
