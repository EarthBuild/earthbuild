# Earthly → EarthBuild / `earth` rename: remaining work

Status: planning document. No code or docs have been changed by this plan.
Baseline: `origin/main` at `8f57f2612`.

## 1. Scope and ground rules

The project is renamed from Earthly to EarthBuild. The CLI is `earth`. The
rules come from `AGENTS.md`:

- Use `earth` for the CLI and `EarthBuild` for the project name in new code,
  comments, docs and commit messages.
- Leave literal `earthly` identifiers alone where they are part of a contract:
  Earthfile target names (`+earthly-docker`, `+earthly-linux-amd64`, ...) and
  published image or repository names. They change only as part of the rename
  itself.
- Already renamed, do not reintroduce: the `earth` binary, the
  `earth-entrypoint.sh` image entrypoint, the `EARTH_*` env vars (the
  `EARTHLY_*` spelling is still read with a warning), the `/etc/.<name>/config.yml`
  in-image config, and the `earthly` symlinks kept for one deprecation cycle.

### Snapshot

A case-insensitive search for `earthly` on `origin/main` finds **2,544
occurrences in 314 files**. The count is an upper bound: it includes prose
such as "Earthly was renamed" and historical references. Distribution by
top-level directory:

| Area | Files | Notes |
|---|---:|---|
| `tests/` | 77 | Many are deliberate compatibility fixtures; many are not |
| `examples/` | 57 | Tutorials and READMEs use `earthly +target` commands |
| `.github/` | 25 | CI invocations, workflow names, count tracker |
| `docs/` | 24 | 175 mentions outside `migrating-from-earthly.md` |
| `release/` | 20 | Package names, download URLs, signing key id |
| `scripts/` | 19 | Test harnesses and helpers |
| `internal/` | 13 | Mostly parser test fixtures and env helpers |
| `cmd/` | 12 | Mostly intentional compatibility code |
| `buildkitd/` | 9 | Entrypoint, cert names, labels |
| Other Go packages | ~40 | Mix of user-facing strings, internal names, labels |
| Root files (`Earthfile`, `earth`, `CONTRIBUTING.md`, `README.md`, `.buildkite/`, `.circleci/`) | ~25 | Mixed |

Use `scripts/count` (or the `earthly-count` workflow) to track progress as the
rename proceeds.

## 2. Keep as-is (intentional, do not change)

These are compatibility or deprecation shims, or they are protected by a
contract. Changing them breaks users.

| Location | Why it stays |
|---|---|
| `cmd/earth/app/before.go:259` (`deprecatedCmdName`), `cmd/earth/app/before.go` `warnDeprecatedEarthlyEnvVars` | Deprecation shim for the `earthly` symlink and `EARTHLY_*` env vars |
| `cmd/earth/subcmd/bootstrap_cmds.go:387,447` | Recognises the `earthly` install name for symlink handling |
| `cmd/earth/subcmd/docker_earth_cmds.go:33` (`docker2earthly`) | Deprecated command alias |
| `config/config.go:128-134` | `"earth"` and `"earthly"` both map to port offset 0; buildkitd and the entrypoint hard-code this |
| `util/cliutil/earthdir.go` | Reads and warns about legacy `~/.earthly`; `ErrBothEarthDirsExist` message is intentional |
| `buildcontext/excludes.go:15` (`.earthlyignore`) | Legacy ignore file, still honoured alongside `.earthignore` |
| `internal/env/env.go`, `internal/env/env_test.go` | `EARTHLY_*` fallback logic |
| `variables/reserved/deprecated.go`, `variables/reserved/names.go` | `EARTHLY_` → `EARTH_` built-in ARG mapping |
| `tests/Earthfile:1369-1376`, `tests/autocompletion/install/Earthfile`, `scripts/tests/earth-image.sh:66-67`, `tests/cli/earth_env_deprecation_test.go`, `tests/cli/cli_integration_test.go:528` | Tests that exercise the deprecated names on purpose |
| `Earthfile` `+earthly*` target names (`+earthly`, `+earthly-docker`, `+earthly-linux-amd64`, `+earthly-all`, ...) | Target names are a contract (AGENTS.md) |
| `Earthfile:632-634`, `Earthfile:642-644` | Installs the `earthly` / `earthly-entrypoint.sh` symlinks |
| `docs/migrating-from-earthly.md`, `docs/guides/secrets.md:115` | Explicitly about the old name |
| `docs/earth-command/earth-command.md:8,20` | Explicitly about the old name |
| `internal/earthfile/earthfile.abnf` and parser tests that use the deprecated `VERSION` flags | Grammar and fixtures (verify when touched) |

## 3. Missing: user-facing Go code

These are strings and flags a user sees at runtime. They should use `earth`
and `EarthBuild`, unless marked as a decision in section 6.

- `builder/builder.go:772`: `"To enable pushing use earthly --push\n"`. Change to `earth --push`.
- `cmd/earth/subcmd/build_cmd.go:346`: `"this will become an error in a future version of earthly."`. Change to EarthBuild/earth.
- `buildcontext/gitlookup.go:411`: `"failed to match earthly reference %s ..."` (verbose log). Change to "earth reference".
- `cmd/earth/helper/autocomplete.go:29-34`: doc comment shows `earthly` as the binary. Change to `earth`.
- `buildkitd/certificates.go:29` (`earthly = "earthly"`) and `buildkitd/buildkitd.go` log/help text: verify whether the value is user-visible before changing.
- `earthfile2llb/interpreter.go:1426-1427`: error text refers to `--allow-without-earthly-labels`. Depends on the flag decision in section 6.
- `earthfile2llb/converter.go:319`, `buildcontext/gitlookup.go:411`, `conslogging/prefix_formatter.go:15`, `buildcontext/gitlookup.go:690-692`: comments. Update the prose; leave the repo-URL examples where the matching logic depends on them.

## 4. Missing: CLI invocations in scripts, CI and examples

These run the `earthly` binary by name. The symlink keeps them working, so
this is cleanup, not a fix, and it should be done before the symlink is
removed.

### CI and automation

- `.circleci/config.yml:15-19`: `earthly --use-inline-cache +for-linux`, plus step names "Install released earthly" / "Build latest earthly".
- `.github/workflows/docs-checks-links.yml:45`: `earthly --ci --secret ... +check-broken-links-pr`.
- `.github/workflows/reusable-repo-auth-tests.yml:78`: comment `run earthly ./scripts/tests/auth+generate-github-tasks`.
- `.github/workflows/reusable-misc-tests-1.yml:70,101`, `reusable-misc-tests-2.yml:82`, `ci-scheduled-podman-mac.yml:70,72`, `reusable-race-test.yml:75`, `ci-staging-deploy.yml:244`, `build-earthly.yml:128`: step names and comments.
- `.github/actions/stage2-setup/action.yml:5`: input description.
- `.buildkite/tests.sh:85,109-118,169`: `$earthly` variable and step text. **Do not** change `--org earthly-technologies --project core` in lines 109-112. That is the secret-store org name, an external identifier.
- `.buildkite/brew-upgrade-test.sh:12` (`brew upgrade earthly`): depends on the Homebrew formula name (section 6).
- `scripts/tests/auth/test-self-hosted.sh:121-146`, `scripts/tests/auth/setup.sh:5`, `scripts/tests/docker-build/integration.sh:34,43` (the expected output string `Try earthly docker-build <path>` must change together with the CLI code), `scripts/tests/export.sh`, `scripts/tests/backwards-compatibility.sh:26`: variable names and messages. Keep `backwards-compatibility.sh` pointing at old binaries; it is testing old versions.
- `scripts/tests/interactive-debugger/**/*.py` (`--earthly` argument, default `earthly`, output messages): rename the argument with a deprecated alias, or keep both.
- `scripts/install-all-versions.sh:3`: installs `~/bin/earthly-v<X.Y.Z>`. Change the install name once the backwards-compat tests can find it.
- `tests/docker2earth/test.sh:11-29`: `$earthly docker2earth` and `docker2earthly`. Keep the deprecated `docker2earthly` call as a test case; change the rest.
- `tests/bootstrap/test-bootstrap.sh:140-226`: messages such as "earthly directory is not owned by the user". Update messages; keep the `earthly`→`earth` symlink test.
- `internal/earthfile/tests/Earthfile:137,146`: `RUN earthly debug ast ...`. Change to `earth`. This also needs the `*.ast.json` fixtures checked; they may contain the word in content.

### Root and build files

- `earth` (root dev wrapper), see section 5 for the detailed list.
- `Earthfile:127` (`copy an earthly binary`), `Earthfile:393`, `:440-551` (comments on `earthly-linux-amd64` etc.), `:588`, `:596`, `:716`, `:729`, `:737-817`: comments and descriptions. Update prose; keep target names.
- `Earthfile:438,651-655`: `SAVE IMAGE --cache-from=earthly/earthly:main`. Depends on the image decision (section 6).
- `Earthfile:1053,1124,1157`: `git_repo="earthly/earthly"` and `gh pr checks ... --repo earthly/earthly`. Depends on GitHub repo status (section 6).
- `release/Earthfile:181-184`: `ARG EARTHLY_GIT_SHORT_HASH`. This is a **deprecated built-in** (it still works with a warning). Change to `EARTH_GIT_SHORT_HASH`.
- `.github/scripts/count-earthly.sh`, `.github/scripts/test-earthly-count.sh`, `.github/workflows/earthly-count.yml`: the rename tracker. Retire at the end (section 7 phase 6).

### Examples

- `examples/tutorial/**/README.md` (18 files, `earthly +target` commands) and `examples/tutorial/Earthfile:71` (`ARG earthly=earthly`). User-facing; update.
- `examples/aws-sso/Earthfile:42,44` and `examples/aws-sso/.github/workflows/aws.yaml:25`: `earthly +dev.login`, `earthly --secret ...`. Update.
- `examples/README.md`, `examples/cache-command/README.md`, `examples/go-monorepo/README.md`, `examples/multirepo/README.md`: update CLI usage.
- Sample project identifiers (`examples/clojure/earthly-example`, `examples/dotnet/src/HelloEarthly`, `examples/elixir/lib/earthly/*`, `examples/integration-test/build.sbt`, `examples/scala/build.sbt`, `examples/typescript-node/package.json`, `examples/rust`, `examples/ruby`, `examples/python`): these are language package names, not CLI calls. Low priority; see section 6.

## 5. Missing: deprecated built-in ARGs and env vars in active use

These still work because of the shim, but each one logs a deprecation warning
and will break when the shim is removed. Change them to `EARTH_*`.

- `earth` (root wrapper), `EARTHLY_GLOBAL_WAIT_END` (line 4), `EARTHLY_USE_REMOTE_REGISTRY` (line 5), `EARTHLY_DISABLE_FRONTEND_DETECTION` (line 56). Check whether `EARTH_*` names are read by the CLI; if they are, switch.
- `earth`, `bindir="$HOME/.earthly"` (line 7). This is the **legacy** directory (`util/cliutil/earthdir.go` says `~/.earthly` is deprecated). Change to `$HOME/.earth`, and check the install path matches `cliutil`.
- `earth`, container and image names `earthly_binary`, `earthly-buildkitd`, `ghcr.io/earthbuild/earthbuild:earthlybinaries-*` (lines 61-89). The container names are internal. The image tag `earthlybinaries` is published; see section 6.
- `earth`, temp file names `/tmp/last-earthly-*` (lines 34-35) and binary copies `earthly-${bintag}` (lines 78-89). Internal; rename with the rest.
- `release/Earthfile:181-184`: see section 4.
- `tests/**/*.earth` and `tests/**/Earthfile`: run `grep -rn 'EARTHLY_' tests` and check each use. Keep the ones that test deprecation (`tests/cli/earth_env_deprecation_test.go`); switch the rest.
- `examples/**`: check for `EARTHLY_*` built-ins (`EARTHLY_LOCALLY`, `EARTHLY_GIT_*`, `EARTHLY_VERSION`, `EARTHLY_TARGET*`). Switch to `EARTH_*`. The examples are documentation, so they should show the current name.
- `buildkitd/entrypoint.sh:9` and `buildkitd/earth-env.sh:8-26`: the `EARTHLY_` fallback is intentional. Keep until the shim is removed.

## 6. Decisions needed before changing these

Each of these changes something outside the repo or breaks existing users if
changed without a migration. Recommended default is in bold.

1. **`VERSION` feature flags.** `features/features.go:38-40,75` define `--earthly-git-author-args`, `--earthly-locally-arg`, `--earthly-version-arg`, `--allow-without-earthly-labels`, and the flag `--without-earthly-labels` (`earthfile2llb/cmdopts/opts.go:98`). Users write these in their Earthfiles' `VERSION` line. Renaming breaks every Earthfile. **Recommended: keep the names; add `--earth-*` aliases later, documented in the migration guide.**
2. **Image labels `dev.earthly.*`** (`earthfile2llb/interpreter.go:1432-1439,1955-1956`, `buildkitd/buildkitd.go:587,1233,1592`). These appear in produced images and in running buildkitd containers. Renaming changes image digests and orphans running daemons. **Recommended: keep; document as a stable identifier.**
3. **Cert file names and paths** (`config/config.go:48,51` `earthly_cert.pem`/`earthly_key.pem`, `buildkitd/buildkitd.go:1646-1647`). Existing user cert setups use these paths. **Recommended: keep, or rename with a fallback that reads the old names.**
4. **Debugger and save-file socket names** (`debugger/common/settings.go:5,8,12`: `earthly_debugger_settings`, `/var/run/earthly_interactive`, `/var/run/earthly_save`; `earthfile2llb/converter.go:2746-2747`). These are a wire protocol between the CLI and the in-container frontend. **Recommended: rename in one commit with the BuildKit fork change, or keep.** Read `../buildkit/AGENTS.md` before deciding (required by the guardrails for `EarthBuild/buildkit` changes).
5. **Published package names and download URLs.** Debian, RPM, Chocolatey and MSI packages (`release/apt-repo/earthly.control`, `release/yum-repo/earthly.repo`, `release/yum-repo/earthly.spec`, `release/choco-repo/earthly.nuspec.template`, `release/msi/earthly.wxs`, `release/apt-repo/Earthfile:16-27`), the GPG key id `earthly-apt` (`release/Earthfile:133`), the release artifact names `earthly-linux-amd64` etc., and the Homebrew formula `earthly`. Users install these by name. **Recommended: keep until a new package name is published and a migration path exists for each channel.**
6. **Container image names.** `earthly/earthly`, `earthly/buildkitd`, `earthly/earthly:main` (cache-from in `Earthfile:438,651-655`), and the `earthly/*` image references in `docs/`. Depends on the Docker Hub and GHCR publishing plans. **Recommended: follow the publishing decision; do not change in code alone.**
7. **GitHub repository references.** `github.com/earthly/earthly` appears in links, issue references, `Earthfile:1053,1124,1157` (`git_repo`/`--repo`), `release/choco-repo/Earthfile:38`, `release/apt-repo/Earthfile:22`, and the matcher examples in `buildcontext/gitlookup.go:690-692`. **Recommended: confirm the repo's current location. Update links only after the repo itself is moved or a redirect is confirmed. The gitlookup matcher must keep matching the real remote URL.**
8. **Secret-store identifiers.** `--org earthly-technologies --project core` in `.buildkite/tests.sh:109-112`. These are external. **Recommended: keep.**
9. **Sample project identifiers** in `examples/` (section 4). **Recommended: rename only the ones that appear in user-visible docs; leave language package names alone.**
10. **Earthfile target names** (`+earthly*`). AGENTS.md says keep. **Recommended: keep.** Confirm this is still the rule before the `earth-release` workflow uses them.
11. **Removal date for shims.** When `EARTHLY_*` env vars, the `earthly` symlink, `earthly-entrypoint.sh`, `~/.earthly` and `.earthlyignore` support are removed. This needs a release-note entry and a version number.

## 7. Phased plan

**Phase 0: decisions.** Settle section 6. Record the answers here so later
phases do not revisit them.

**Phase 1: user-facing strings and docs.**
- Go strings and comments (section 3).
- `docs/` CLI usage (about 170 lines outside the migration guide). Triage each
  hit: CLI usage → change; prose about the history → keep.
- `README.md`, `CONTRIBUTING.md`, `examples/README.md` and example READMEs.
- Acceptance: `scripts/count` drops in the docs and Go buckets. `earth +lint`
  passes. `earth +test` passes for the touched packages.

**Phase 2: CI, scripts and tests.**
- `.github/workflows/*`, `.circleci/config.yml`, `.buildkite/*`, `scripts/*`,
  `tests/**`, `internal/earthfile/tests/Earthfile`.
- Keep `earthly` as a symlink in the backwards-compatibility and deprecation
  tests (section 2).
- Acceptance: `earth +test` and the E2E suite under `./tests` pass. Check the
  Earthfile changes with `earth ./buildkitd+buildkitd` and a local run, not
  against the published `v0.8.x` images (AGENTS.md guardrail).

**Phase 3: deprecated built-ins and env vars in active code.**
- Section 5 list. Each change must keep the `EARTHLY_*` shim working.
- Acceptance: no `EARTHLY_*` built-in is used outside tests that exercise the
  deprecation path.

**Phase 4: internal identifiers (optional).**
- Temp dir names (`earthly-cache`, `earthly-docker-load`, `earthlyexitcode`,
  `earthlyexproutput`), container names (`earthly-darwin-proxy`), buildkitd
  log text, `internal.earthly.version` cache marker in `buildkitd/entrypoint.sh:68`.
- Renaming the buildkitd cache marker invalidates existing caches. Treat it as
  a cache-version bump.
- Do this only after the decisions in section 6.

**Phase 5: external and publishing.** Depends on section 6 items 5-8: package
names, images, repo links, release artifact names. Coordinate with the
`earth-release` skill (`.agents/skills/earth-release`), which already contains
`earthly` references in `references/release-notes.md`.

**Phase 6: cleanup.** Once the deprecation cycle is over:
- Remove the `earthly` symlinks, `earthly-entrypoint.sh`, `EARTHLY_*` shims,
  `deprecatedCmdName`, and the `~/.earthly` detection.
- Remove the rename tracker (`earthly-count.yml`, `count-earthly.sh`,
  `test-earthly-count.sh`).
- Re-run the full count. Remaining hits should be only the items in section 2
  and section 6.

## 8. Verification checklist

- `earth +lint` passes (AGENTS.md definition of done).
- `earth +test` passes.
- E2E tests under `./tests` pass for every changed CLI or flag behaviour.
- `scripts/count` (or the `earthly-count` workflow on the PR) shows the
  expected drop per bucket.
- Each deprecated name still produces the expected warning (covered by
  `tests/cli/earth_env_deprecation_test.go`).
- Parser changes, if any, keep `internal/earthfile/earthfile.abnf` in sync
  (AGENTS.md). This plan does not expect parser changes.
- Any change touching `EarthBuild/buildkit` code is preceded by reading
  `../buildkit/AGENTS.md`.
