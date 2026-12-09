# Conventions

## Naming

The project is being renamed from Earthly to EarthBuild. When writing new code,
comments, docs or commit messages:

* Use `earth` for the CLI / build tool (not `earthly`).
* Use `EarthBuild` for the project name (not `Earthly`).
* Leave existing `earthly` identifiers alone where they are literal: Earthfile
  target names (`+earthly-docker`) and published image/repo names. Those change
  only as part of the rename itself.
* Already renamed, do not reintroduce: the installed binary is `/usr/bin/earth`
  and the image entrypoint is `/usr/bin/earth-entrypoint.sh` (each with an
  `earthly`-spelled symlink kept for one deprecation cycle), the in-image config
  lives at `/etc/.<installation name>/config.yml` (the old
  `/etc/.earthly/config.yml` is still honoured if mounted), and the env var
  prefix is `EARTH_*` (the `EARTHLY_*` spelling is still read, with a warning).

## Golang

* Use the concepts and capabilities of Go version declared in `go.mod`. Read more here: <https://go.dev/blog/go1.26>
* Prefer std packages over 3rd party packages, where possible.
* Ensure all exposed interfaces and types are documented.
* **JSON Serialization:** Use standard library `encoding/json/v2`. Only pass `jsonv1.DefaultOptionsV1()` (accompanied by an explanatory comment) when marshaling or unmarshaling structs where we have no control over field tags (such as external types from BuildKit, Moby, or OCI).
* **Testing:** Use [`stretchr/testify`](https://github.com/stretchr/testify) (`require` for fatal checks and `assert` for standard assertions) in Go tests instead of manual `t.Errorf`/`t.Fatalf` assertion checks or other assertion libraries. Use `want` instead of `expected` in tests. Add E2E tests under `./tests` if needed (for example, when changing Earthfile commands, CLI flags, caching, outputs, or `buildkitd` interactions that unit tests alone cannot cover).

## Naming & Terminology

* The `earthly` naming is deprecated and being systematically eliminated.
* Use `earth` when referring to the CLI command.
* Use `EarthBuild` when referring to organization or project context.

## Earthfile Parser

* When making changes to the parser, it is critical to keep [earthfile.abnf](internal/earthfile/earthfile.abnf) up to date. And ensure the parser's implementation matches the ABNF grammar.

## Definition of Done

After making changes to the codebase, verify the following and rectify any issues reported:

* All linting passes (`earth +lint`)

## Repository Layout

```text
<workspace>/
├── cmd/           # CLI commands
├── internal/      # All internal packages (slowly refactored and migrated from the root dir)
├── examples/      # Examples in different languages
└── tests/         # End-to-end (E2E) tests
```

## Tooling

The primary development lifecycle tool is `earth`.

* `earth +lint` lints the project code quality.
* `earth +test` runs the tests.
* `earth +for-darwin-m1` builds the project for macOS (darwin-arm64).
* `earth ./buildkitd+buildkitd` builds the buildkit daemon image for local container runtime testing.
* `earth doc` shows all other targets and a description of what they do.
* Agent skills live in `.agents/skills/` (`.claude/skills` symlinks there). `earth-release` prepares RC and final releases.

## Diagnosing a CI failure

**Run it locally. Do not wait on GitHub Actions.** The suites CI runs are
Earthfile targets, so `earth` runs them on your machine. A local run answers in
minutes and can be re-asked with one variable changed; a CI round takes about an
hour behind `Fast Check & Build` and its queue.

A CI job named `+test-no-qemu-group4` is `BUILD ./tests+ga-no-qemu-group4`, which
is a list of `BUILD +<name>-test` lines in `tests/Earthfile`. Run one directly:

```bash
go build -o /tmp/earth ./cmd/earth
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o /tmp/guestd ./cmd/earth-guestd

EARTH_GUESTD=/tmp/guestd /tmp/earth -P --engine=native ./tests+copy-tilde-test

EARTH_BUILDKIT_IMAGE=ghcr.io/earthbuild/earthbuild:buildkitd-v0.8.17-fix.1 \
  /tmp/earth -P --engine=buildkit ./tests+copy-tilde-test
```

Run both engines. A difference between them is the finding; a failure in one
alone says nothing until you know what the other does.

One limit: a target whose *inner* build starts its own buildkitd cannot run
under `--engine=native`, because starting a daemon inside a step needs a
privilege this engine declines by design. Run those under `--engine=buildkit`.
And a single red run is not a result - a cold cache produced one false failure
in this suite; re-run before believing it.

And a green group locally does not predict a green job in CI. An inner `earth`
picks its engine from its environment: here it may find no container frontend
and fall back to native, which needs no daemon, where a runner reaches for
buildkit and finds none. Comparing two engines on one machine is sound; claiming
a CI job will pass because the group passed here is not (E861).

Four symptoms that each cost an hour before being understood:

| Symptom                                       | Cause                                                     |
| --------------------------------------------- | --------------------------------------------------------- |
| `unknown request <name>`                      | stale `earth-guestd`; rebuild it and set `$EARTH_GUESTD`  |
| `RUN --privileged ... refused by design`      | pass `-P`; the harness uses `RUN --privileged`            |
| `docker: manifest unknown` starting buildkitd | set `EARTH_BUILDKIT_IMAGE` to the ghcr image above        |
| a queued CI run vanishing                     | pushing cancels it; batch commits while awaiting a result |

Reading habits this branch has paid for:

* Read a job to **its own fatal error**, not its most frequent one. The frequent
  line is usually the harness reacting; the cause is upstream of it.
* A fix that removes an error message has not necessarily fixed anything.
  Compare which jobs *pass* before and after, by name.
* Filter job selectors by suite. Every suite has a `+test-no-qemu-group4`, so a
  substring match silently answers about a different one.
* `grep` is a hypothesis generator, not evidence: most messages here are built
  with a format verb, so the literal never appears in the source. Confirm by
  running the case.

## Guardrails

* Testing against container runtimes (Apple Container, Docker, Podman, etc.) MUST be done with a re-compiled buildkit daemon (`earth ./buildkitd+buildkitd`). Testing against stale or uncompiled older buildkit images (such as published `v0.8.18`) is pointless, distracting, and introduces false bugs or unwanted workarounds.
* When making changes involving EarthBuild's customized buildkit fork (`EarthBuild/buildkit`, forked from `moby/buildkit`)—whether in EarthBuild or BuildKit code—read [../buildkit/AGENTS.md](../buildkit/AGENTS.md) (or <https://raw.githubusercontent.com/EarthBuild/buildkit/refs/heads/main/AGENTS.md>) and [AGENTS.md](AGENTS.md) (or <https://raw.githubusercontent.com/EarthBuild/earthbuild/refs/heads/main/AGENTS.md>) before modifying the code.
* Do not add golang dependencies unless asked by user explicitly.
