# Contributing

## Code of Conduct

Please refer to [code-of-conduct.md](./code-of-conduct.md) for details.

## Using EarthBuild prerelease

To build EarthBuild from source, you need the same requirements as EarthBuild. We recommend that you use the prerelease version of EarthBuild for development purposes. To launch the prerelease EarthBuild, simply use the `./earth` script provided in the root of the earth repository. The prerelease EarthBuild tracks the version on main. You can use `./earth --version` to identify which Git hash was used to build it.

## Building from source

To build EarthBuild from source for your target system, use

- Linux and WSL

    ```bash
    ./earth +for-linux
    ```

- Mac

    ```bash
    ./earth +for-darwin
    ```

- Mac with M1 chip

    ```bash
    ./earth +for-darwin-m1
    ```

This builds the earth binary in `./build/*/*/earth`, typically one of:

- `./build/linux/amd64/earth`
- `./build/darwin/amd64/earth`
- `./build/darwin/arm64/earth`

It also builds the buildkitd image.

The buildkitd image is tagged with your current branch name and also the built binary defaults to using that built image. The built binary will always check on startup whether it has the latest buildkitd running for its configured image name and will restart buildkitd automatically to update. If during your development you end up making changes to just the buildkitd image, the binary will pick up the change on its next run.

For development purposes, you may use the built `earth` binary to rebuild itself. It's usually faster than switching between the built binary and the prerelease binary because it avoids constant buildkitd restarts. After the first initial build, you'll end up using:

- Linux and WSL

    ```bash
    ./build/linux/amd64/earth +for-linux
    ```

- Mac

    ```bash
    ./build/darwin/amd64/earth +for-darwin
    ```

- Mac with M1 chip

    ```bash
    ./build/darwin/arm64/earth +for-darwin-m1
    ```

## Delve

To use the [delve debugger](https://github.com/go-delve/delve) with the earth binary, you need to disable optimizations in the 'go build' command. This is done using the -GO_GCFLAGS arg:

```sh
./earth +for-own -GO_GCFLAGS='all=-N -l'
```

From there, you may use `dlv exec` against the binary, using `--` to separate dlv args from earth args:

```sh
dlv exec ./build/own/earth -- +base
Type 'help' for list of commands.

(dlv) break /earthly/earthfile2llb/interpreter.go:670
Breakpoint 1 set at 0x182866a for github.com/earthbuild/earthbuild/earthfile2llb.(*Interpreter).handleRun() /earthly/earthfile2llb/interpreter.go:670
(dlv) continue
 Init 🚀
————————————————————————————————————————————————————————————————————————————————

           buildkitd | Found buildkit daemon as podman container (earth-dev-buildkitd)

 Build 🔧
————————————————————————————————————————————————————————————————————————————————

golang:1.20-alpine3.17 | --> Load metadata golang:1.20-alpine3.17 linux/amd64
> github.com/earthbuild/earthbuild/earthfile2llb.(*Interpreter).handleRun() /earthly/earthfile2llb/interpreter.go:670 (hits goroutine(295):1 total:1) (PC: 0x182866a)
(dlv)
```

## Writing tests

Contributors are required to use [`stretchr/testify`](https://github.com/stretchr/testify) for assertions in Go tests:

- Use `github.com/stretchr/testify/require` for fatal checks that must stop the test on failure (such as unexpected errors or prerequisites).
- Use `github.com/stretchr/testify/assert` for standard test assertions.
- Do not write manual assertion checks with `t.Errorf`, `t.Fatalf`, `t.Fail`, or `t.FailNow` when an equivalent `testify` assertion exists, and do not introduce alternative assertion libraries.

Add E2E tests under [`./tests`](./tests) if needed (for example, when changing Earthfile commands, CLI flags, caching, outputs, or `buildkitd` interactions that unit tests alone cannot cover).

## Running tests

To run most tests you can issue

```bash
./build/*/*/earth -P \
  --secret DOCKERHUB_USER=<my-docker-username> \
  --secret DOCKERHUB_PASS=<my-docker-password-or-token> \
  +test --DOCKERHUB_AUTH=true
```

To run all test suites (unit, script, integration, fuzz, no-qemu, qemu, and experimental), you can run

```bash
./build/*/*/earth -P  \
  --secret DOCKERHUB_USER=<my-docker-username> \
  --secret DOCKERHUB_PASS=<my-docker-password-or-token> \
  +test-all --DOCKERHUB_AUTH=true
```

Example Earthfiles live in the separate [EarthBuild/examples](https://github.com/EarthBuild/examples) repository.

It is also possible to run tests without credentials. But running all of them, or running too frequently may incur rate limits. You could run a single test, without credentials like this:

```bash
./build/*/*/earth -P ./tests+env-test
```

If you don't want to specify these directly on the CLI, or don't want to type these each time, it's possible to store them in [.arg and .secret files](https://docs.earthbuild.dev/docs/earth-command#build-args) instead.
Here is a template to get you started:

```sh
# .arg file
DOCKERHUB_AUTH=true
```

```sh
# .secret file
DOCKERHUB_USER=<my-docker-username>
DOCKERHUB_PASS=<my-docker-password-or-token>
```

### Running tests with an insecure pull through cache

The [Insecure Docker Hub Cache Example](https://docs.earthbuild.dev/ci-integration/pull-through-cache#insecure-docker-hub-cache-example), provides a guide on both
running an insecure docker hub pull through cache as well as configuring EarthBuild to use that cache.

Since EarthBuild uses itself for running the tests (EarthBuild-in-EarthBuild), simply configuring `~/.earth/config.yml`[^dir] is insufficient -- one must also configure the
embedded version of EarthBuild to use the cache via build-args:

```bash
./build/*/*/earth -P ./tests+all --DOCKERHUB_MIRROR=<ip-address-or-hostname>:<port> --DOCKERHUB_MIRROR_INSECURE=true
```

or if you are using a plain http cache, use:

```bash
./build/*/*/earth -P ./tests+all --DOCKERHUB_MIRROR=<ip-address-or-hostname>:<port> --DOCKERHUB_MIRROR_HTTP=true
```

### Running tests with a mirror that requires authentication

To use a mirror that requires authentication, you can run:

```bash
./build/*/*/earth -P \
  --secret DOCKERHUB_MIRROR_USER=<my-mirror-username> \
  --secret DOCKERHUB_MIRROR_PASS=<my-mirror-password> \
  ./tests+all --DOCKERHUB_MIRROR=<ip-address-or-hostname>:<port> --DOCKERHUB_MIRROR_AUTH=true
```

You can alternatively store these settings in the `.arg` and `.secret` files:

```sh
# .arg file
DOCKERHUB_MIRROR=<ip-address-or-hostname>:<port>
DOCKERHUB_MIRROR_AUTH=true
```

```sh
# .secret file
DOCKERHUB_MIRROR_USER=<my-mirror-username>
DOCKERHUB_MIRROR_PASS=<my-mirror-password>
```

## Updates to buildkit

EarthBuild is built against a fork of [buildkit](https://github.com/EarthBuild/buildkit).

To work with changes to this fork, you can use `earth +for-linux --BUILDKIT_PROJECT=../buildkit`. This will use the local directory `../buildkit` for the buildkit code, when using buildkit in both `go.mod` and when building the buildkitd image.

For contributions that require updates to this fork, a PR must be opened in the EarthBuild fork of the repository, and a corresponding PR should
be opened in the EarthBuild repository -- please link the two PRs together, in order to show that EarthBuild's tests will continue to pass with the changes to buildkit.

The linked-PRs should be merged at the same time, in order to prevent EarthBuild's main branch from pointing to a non-main branch of buildkit.
This is because the buildkit tests in the EarthBuild fork of buildkit may not all pass -- this is a tech-debt trade-off -- instead of fixing (and extending these tests),
we instead rely on the EarthBuild integration tests to pass before merging in changes to our fork.

The EarthBuild fork of the buildkit repository does not automatically squash commits; if you are submitting a PR for a new feature, it must be squashed manually.
The buildkit github repo is only setup to explicitly create a new merge commit for all merges -- this means you will have to go update your PR in EarthBuild with a reference to
the new merge-commit (and wait for tests to run again); however, you may do a `git merge --ff-only <branch> && git push` using git on the command line, which will speed up the merge
process, since you will not have to edit your linked EarthBuild PR (since a fast-forward change will not create a new merge commit, therefore allowing you to keep the existing referenced git sha in the
EarthBuild PR).

If on the otherhand, you are pulling in upstream changes from moby, they should never be squashed.

To update EarthBuild's reference to buildkit, you may run `earth +update-buildkit --BUILDKIT_GIT_ORG=<git-user-or-org> --BUILDKIT_GIT_SHA=<40-char-git-reference-here>`.

## Running buildkit under debug mode

Buildkit's scheduler has a debug mode, which can be enabled with the following `~/.earth/config.yml`[^dir] config:

```yml
global:
  buildkit_additional_args: [ '-e', 'BUILDKIT_SCHEDULER_DEBUG=1' ]
```

then run `earth --debug +target`.

This will produce scheduler debug messages such as

```text
time="2022-10-27T18:18:06Z" level=debug msg="<< unpark [eyJzbCI6eyJmaWxlIjoiRWFydGhmaWxlIiwic3RhcnRMaW5lIjoyMSwic3RhcnRDb2x1bW4iOjQsImVuZExpbmUiOjIxLCJlbmRDb2x1bW4iOjI1fSwidGlkIjoiOTEyMWZkNzYtYjI5MS00YmQyLTg2MGUtNTZhYzJjZDVhMmY3IiwidG5tIjoiK3NsZWVwIiwicGx0IjoibGludXgvYW1kNjQifQ==] RUN --no-cache sleep 123\n"
time="2022-10-27T18:18:06Z" level=debug msg="> creating jzaxegge8eh5hjqe33jybv2ml [/bin/sh -c EARTHLY_LOCALLY=false PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin /usr/bin/earth_debugger /bin/sh -c 'sleep 123']" span="[eyJzbCI6eyJmaWxlIjoiRWFydGhmaWxlIiwic3RhcnRMaW5lIjoyMSwic3RhcnRDb2x1bW4iOjQsImVuZExpbmUiOjIxLCJlbmRDb2x1bW4iOjI1fSwidGlkIjoiOTEyMWZkNzYtYjI5MS00YmQyLTg2MGUtNTZhYzJjZDVhMmY3IiwidG5tIjoiK3NsZWVwIiwicGx0IjoibGludXgvYW1kNjQifQ==] RUN --no-cache sleep 123"
```

## Gotchas

### Auth

If you have issues with git-related features or with private docker registries, make sure you have configured auth correctly. See the [auth page](https://docs.earthbuild.dev/guides/auth) for more details.

You may need to adjust the docker login command in the `earthbuild-integration-test-base:` target by removing the EarthBuild repository and adjusting for your login credentials provider.

### Documentation

The published documentation is built from the [`docs-0.8`](https://github.com/EarthBuild/earthbuild/tree/docs-0.8) branch and served at [docs.earthbuild.dev](https://docs.earthbuild.dev/).

Documentation related to new unreleased features should be submitted in a PR to `main`, which we will merge into the `docs-0.8` branch when we perform a release.

To contribute improvements to documentation related to currently released features, please open a PR against the `docs-0.8` branch.

### Config

Starting with [v0.6.30](https://github.com/earthly/earthly/releases/tag/v0.6.30), the default location of the built binary's config file has
changed to `~/.earth-dev/config.yml`. The standard location is not used as a fallback; it is possible to `export EARTH_CONFIG=~/.earth/config.yml`, or create a symlink if required.

## Prereleases

In addition to the `./earth` prerelease script, we maintain a repository dedicated to [prereleases versions](https://github.com/earthbuild/earthbuild-staging/releases) of EarthBuild.

The prerelease versions follow a pseudo-semantic versioning scheme: `0.<epoch>.<decimal-git-sha>`; which is described in greater detail in the repository's [README](https://github.com/earthbuild/earthbuild-staging).

Additionally, prerelease docker images are pushed to GitHub Packages under [`ghcr.io/earthbuild/earthbuild`](https://github.com/earthbuild/earthbuild/pkgs/container/earthbuild) (with `buildkitd-staging-*` tags).

## CLA

### Individual

All contributions must indicate agreement to the [EarthBuild Contributor License Agreement](https://gist.github.com/vladaionescu/ed990fa149a38a53ac74b64155bc6766) by logging into GitHub via the CLA assistant and signing the provided CLA. The CLA assistant will automatically notify the PRs that require CLA signing.

### Entity

If you are an entity, please use the [EarthBuild Contributor License Agreement form](https://earthly.dev/cla-form) in addition to requiring your individual contributors to sign all contributions.

[^dir]: Depending on the point in time earth is being built the actual location [may be different](#config)
