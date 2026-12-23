VERSION 0.8

ARG --description="Container registry organization that publishes images" CR_ORG="earthbuild"
ARG --description="Container registry repository that publishes images" CR_REPO="earthbuild"
ARG --description="Container registry host used as the base for image names" REGISTRY_BASE="ghcr.io"

ARG --description="Fully qualified image prefix (registry/org/repo) for published images" --global IMAGE_REGISTRY=$REGISTRY_BASE/$CR_ORG/$CR_REPO

go:
    FROM golang:1.27.5-alpine3.25@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa
    RUN apk add --no-cache git
    # Go writes a counter under /root/.config/go/telemetry and mutates it on
    # every build, under a name carrying the date. Nothing observed reads it
    # today - measured, this changes no cache outcome - but it is a file in the
    # tree that changes for reasons no build caused, which is the shape that
    # costs a hit the day something does read it. Off, so it cannot. See E698.
    RUN go telemetry off
    WORKDIR /earth

node:
    FROM node:26.13.1-alpine3.24@sha256:6bd9ab43c0ec0190ca7b2d193906cb8b7edf6e7f4afa43ddeccd6452710bffb5
    # renovate: datasource=npm packageName=npm
    LET npm_version=12.2.3
    RUN \
        --mount type=cache,target=/root/.npm,id=npm \
        npm install -g npm@$npm_version

# deps downloads and caches all dependencies for earthbuild. When called directly,
# go.mod and go.sum will be updated locally.
deps:
    FROM +go
    COPY go.mod go.sum ./
    RUN \
        --mount type=cache,target=/go/pkg/mod,sharing=shared,id=go-mod \
        go mod download
    SAVE ARTIFACT go.mod AS LOCAL go.mod
    SAVE ARTIFACT go.sum AS LOCAL go.sum

# code downloads and caches all dependencies for earthbuild and then copies the go code
# directories into the image.
# If BUILDKIT_PROJECT environment variable is set it will also update the go mods
# for the local versions
code:
    FROM +deps
    ARG --description="Buildkit source to build against (local path such as ../buildkit or github.com/EarthBuild/buildkit:<git-ref>)" BUILDKIT_PROJECT
    IF [ "$BUILDKIT_PROJECT" != "" ]
        COPY --dir "$BUILDKIT_PROJECT"+code/buildkit /buildkit
        RUN go mod edit -replace github.com/moby/buildkit=/buildkit
        RUN \
            --mount type=cache,target=/go/pkg/mod,sharing=shared,id=go-mod \
            go mod download
    END
    COPY --dir autocomplete buildcontext builder cleanup cmd config conslogging debugger  \
        docker2earth dockertar domain earthfile2llb engine features internal logbus logstream regproxy states slog tools util variables ./
    # docs-internals holds one Go package: a guard that every `§` citation in
    # the code names a section the specification or the plan actually has. It
    # needs the documents themselves, not only its own source, which is why the
    # whole directory comes in rather than the `.go` file alone.
    COPY --dir docs-internals ./
    # The reference for the language this engine implements. `engine/interp`
    # asserts that every flag it refuses by name is described from this file, so
    # the test needs the document as well as the code - without it the guard
    # fails in CI for want of a file rather than for want of an explanation.
    COPY docs/earthfile/earthfile.md docs/earthfile/earthfile.md
    # The corpus the engine's sweep builds, and the Earthfile it reaches up to.
    #
    # `engine/cli` asserts that the sweep runs in a *copy* - a full sweep once
    # produced 58,000 lines of build output in the working tree - and that the
    # copy holds both the corpus and what the corpus refers to, because an
    # Earthfile in a monorepo says `FROM ../..+base`. Without these the test
    # fails in CI for want of the files, which it had been doing.
    #
    # 2.5 MB tracked. The 958 MB in a developer's `examples/` is build output,
    # untracked, and is exactly what that test exists to keep out.
    COPY --dir examples ./
    COPY Earthfile ./
    # Glob rather than naming each file: buildkitd/ also holds shell scripts and
    # templates that must stay out of the Go image, but an allowlist silently
    # omits every new .go file - which hid buildkitd's tests from CI entirely.
    COPY --dir buildkitd/*.go buildkitd/
    COPY --dir inputgraph/*.go inputgraph/testdata inputgraph/
    SAVE ARTIFACT /earth

# update-buildkit updates earthbuild's buildkit dependency.
update-buildkit:
    FROM +code # if we use deps, go mod tidy will remove a bunch of requirements since it won't have access to our codebase.
    ARG --description="Buildkit fork commit SHA to pin (looked up from the branch when empty)" BUILDKIT_GIT_SHA
    ARG --description="Buildkit branch used to resolve the commit SHA when none is given" BUILDKIT_GIT_BRANCH=main
    ARG --description="GitHub organization hosting the buildkit fork" BUILDKIT_GIT_ORG=EarthBuild
    ARG --description="GitHub repository name of the buildkit fork" BUILDKIT_GIT_REPO=buildkit
    COPY (./buildkitd+buildkit-sha/buildkit_sha --BUILDKIT_GIT_ORG="$BUILDKIT_GIT_ORG" --BUILDKIT_GIT_SHA="$BUILDKIT_GIT_SHA" --BUILDKIT_GIT_BRANCH="$BUILDKIT_GIT_BRANCH") buildkit_sha
    BUILD  ./buildkitd+update-buildkit-earthfile --BUILDKIT_GIT_ORG="$BUILDKIT_GIT_ORG" --BUILDKIT_GIT_SHA="$(cat buildkit_sha)" --BUILDKIT_GIT_REPO="$BUILDKIT_GIT_REPO"
    RUN --no-cache go mod edit -replace "github.com/moby/buildkit=github.com/$BUILDKIT_GIT_ORG/$BUILDKIT_GIT_REPO@$(cat buildkit_sha)"
    RUN --no-cache go mod tidy
    SAVE ARTIFACT go.mod AS LOCAL go.mod
    SAVE ARTIFACT go.sum AS LOCAL go.sum

lint-scripts-base:
    FROM alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
    RUN apk add --no-cache shellcheck
    WORKDIR /shell_scripts

lint-scripts-misc:
    FROM +lint-scripts-base
    COPY ./earth ./scripts/install-all-versions.sh ./buildkitd/earth-env.sh ./buildkitd/earth-env-test.sh ./buildkitd/entrypoint.sh ./earth-entrypoint.sh \
        ./buildkitd/dockerd-wrapper.sh ./buildkitd/docker-auto-install.sh ./buildkitd/oom-adjust.sh.template \
        ./.buildkite/*.sh \
        ./scripts/tests/*.sh \
        ./scripts/tests/docker-build/*.sh \
        ./scripts/ci/*.sh \
        ./scripts/*.sh \
        ./shell_scripts/
    # some scripts need to source /etc/os-release for operating system release information,
    # so -x is needed to let shellcheck read that file.
    RUN shellcheck -x shell_scripts/*

lint-scripts-auth-test:
    FROM +lint-scripts-base
    COPY ./scripts/tests/auth/*.sh ./
    # the auth test script make use of a common setup.sh which contain unused variables
    # when run directly; so we must exclude checking this directly, and make use of the -x
    # flag to source setup.sh during analysis.
    RUN shellcheck -x test-*.sh

# lint-scripts runs the shellcheck package to detect potential errors in shell scripts
lint-scripts:
    BUILD +lint-scripts-auth-test
    BUILD +lint-scripts-misc

# lint-workflows audits GitHub Actions workflows and composite actions with zizmor (https://docs.zizmor.sh).
lint-workflows:
    FROM ghcr.io/zizmorcore/zizmor:1.33.1@sha256:ecd3ffe6158de1322e05a044ed43749bee12b1dccb7e1a7859bc6ac4b2a1c516
    WORKDIR /audit
    COPY --dir .github .
    # --no-online-audits: no GITHUB_TOKEN here, and the online audits reach out
    # to the GitHub API, which would make this target non-hermetic.
    # --strict-collection: a workflow zizmor cannot parse is a failure, not a
    # warning -- otherwise a typo silently drops a file from the audit.
    RUN zizmor --no-online-audits --strict-collection .github

# earthbuild-script-no-stdout validates the ./earth script doesn't print anything to stdout (stderr only)
# This is to ensure commands such as: MYSECRET="$(./earth secrets get -n /user/my-secret)" work
earthbuild-script-no-stdout:
    # This validates the ./earth script doesn't print anything to stdout (it should print to stderr)
    # This is to ensure commands such as: MYSECRET="$(./earth secrets get -n /user/my-secret)" work
    FROM earthbuild/dind:alpine-3.25-docker-29.10.2-r0@sha256:c58ddb1fa066428c19dbe076b200ae27fa4ad8a9202aa1c5af111963b66444f2
    RUN apk add --no-cache bash
    COPY earth .earth_version_flag_overrides .

    # This script performs an explicit "docker pull earthlybinaries:prerelease" which can cause rate-limiting
    # to work-around this, we will copy an earthly binary in, and disable auto-updating (and therefore don't require a WITH DOCKER)
    COPY +earthly/earthly /root/.earthly/earthly-prerelease
    RUN EARTHLY_DISABLE_FRONTEND_DETECTION=true EARTHLY_DISABLE_AUTO_UPDATE=true ./earth --version > earth-version-output

    RUN test "$(cat earth-version-output | wc -l)" = "1"
    RUN grep '^earth version.*$' earth-version-output # only --version info should go to stdout

# golangci-lint-install installs golangci-lint at the pinned version onto a
# +go base image. Shared by +lint-deps and +fmt-go so the version is defined
# in exactly one place.
golangci-lint-install:
    FROM +go
    RUN apk add --no-cache curl
    # renovate: datasource=github-releases packageName=golangci/golangci-lint
    LET golangci_lint_version=2.16.0
    RUN curl -sSfL --retry 7 --retry-all-errors -o /tmp/golangci-install.sh https://raw.githubusercontent.com/golangci/golangci-lint/main/install.sh && \
        sh /tmp/golangci-install.sh -b $(go env GOPATH)/bin v$golangci_lint_version && \
        rm /tmp/golangci-install.sh

# lint-deps installs golangci-lint at the pinned version and copies the source
# tree. Both +lint and +lint-fix build FROM this target.
lint-deps:
    FROM +golangci-lint-install
    COPY ./.golangci.yaml .
    COPY --dir +code/earth /

# lint-fix runs golangci-lint --fix inside a container using the pinned version,
# then saves the auto-corrected source tree back to the local working directory.
# Intended for use in developer workflows: earth +lint-fix
# +lint-deps only copies the curated subset of Go source that +code needs for
# caching (see +code's COPY --dir list). Each path below is saved back
# individually, mirroring that same list, rather than a wildcard
# `SAVE ARTIFACT ./* AS LOCAL ./` -- a wildcard would mirror the whole
# workdir and delete local files that were never copied into the image (e.g.
# buildkitd's non-Go templates and scripts, since only a few of its .go files
# are copied in).
lint-fix:
    FROM +lint-deps
    # The module list is +lint's, which says why it is spelt this way.
    FOR mod_path IN $(find . -name go.mod -not -path './examples/*' -print0 | xargs -0 -n1 dirname)
        RUN \
            --mount type=cache,target=/go/pkg/mod,sharing=shared,id=go-mod \
            --mount type=cache,target=/root/.cache/go-build,sharing=shared,id=go-build \
            --mount type=cache,target=/root/.cache/golangci_lint \
            cd $mod_path && golangci-lint run --fix --config=/earth/.golangci.yaml
    END
    SAVE ARTIFACT autocomplete AS LOCAL autocomplete
    SAVE ARTIFACT buildcontext AS LOCAL buildcontext
    SAVE ARTIFACT builder AS LOCAL builder
    SAVE ARTIFACT cleanup AS LOCAL cleanup
    SAVE ARTIFACT cmd AS LOCAL cmd
    SAVE ARTIFACT config AS LOCAL config
    SAVE ARTIFACT conslogging AS LOCAL conslogging
    SAVE ARTIFACT debugger AS LOCAL debugger
    SAVE ARTIFACT docker2earth AS LOCAL docker2earth
    SAVE ARTIFACT dockertar AS LOCAL dockertar
    SAVE ARTIFACT domain AS LOCAL domain
    SAVE ARTIFACT earthfile2llb AS LOCAL earthfile2llb
    SAVE ARTIFACT features AS LOCAL features
    SAVE ARTIFACT internal AS LOCAL internal
    SAVE ARTIFACT logbus AS LOCAL logbus
    SAVE ARTIFACT logstream AS LOCAL logstream
    SAVE ARTIFACT regproxy AS LOCAL regproxy
    SAVE ARTIFACT states AS LOCAL states
    SAVE ARTIFACT slog AS LOCAL slog
    SAVE ARTIFACT util AS LOCAL util
    SAVE ARTIFACT variables AS LOCAL variables
    SAVE ARTIFACT buildkitd/*.go AS LOCAL buildkitd/
    SAVE ARTIFACT inputgraph/*.go AS LOCAL inputgraph/
    # Not saved back: engine, tools and docs-internals, which +code adds on this
    # branch. A directory saved AS LOCAL replaces the local one, and engine/
    # holds earthignored testdata/bigtree-* fixtures that would be deleted.
    # Fixes there come from a local `golangci-lint run --fix`.

# lint runs basic go linters against the earthbuild project.
lint:
    FROM +lint-deps
    # `-n1` because `dirname` in this image is busybox's, which takes exactly one
    # argument. With several modules `xargs` passed them all at once, dirname
    # printed its usage and exited 1, and the reference engine iterated over the
    # *words of the error message* - `Usage:`, `dirname`, `FILENAME`, ... - as
    # module paths. It worked only while this image happened to hold a single
    # go.mod, which stopped being true the moment `examples/` was added to
    # `+code` for the corpus tests.
    #
    # `examples/` is excluded because it never was linted: those modules are
    # sample code, they are here so the engine's corpus tests can see them, and
    # linting them now would be a new policy rather than a fix.
    FOR mod_path IN $(find . -name go.mod -not -path './examples/*' -print0 | xargs -0 -n1 dirname)
        ENV mod_name="$(cd $mod_path && go list -m -f '{{.Path}}')"
        RUN \
            --mount type=cache,target=/go/pkg/mod,sharing=shared,id=go-mod \
            --mount type=cache,target=/root/.cache/go-build,sharing=shared,id=go-build \
            --mount type=cache,target=/root/.cache/golangci_lint \
            echo "🧹 lint go module \"$mod_name\"" && cd $mod_path && golangci-lint run --config=/earth/.golangci.yaml
    END

fmt:
  BUILD +fmt-go

# fmt-go formats Go source files using golangci-lint's configured formatters
# (see .golangci.yaml's formatters.enable). Runs in a container so no
# formatter binaries need to be installed locally.
# Unlike +lint-deps, this copies the whole repo rather than +code's curated
# subset, since staged files can come from any module (tests/, examples/),
# not just the one +code targets. Pass --files to format specific files
# instead of the whole repo, e.g. for use from a pre-commit hook:
# earth +fmt-go --files="$(printf '%s\n' a.go 'b c.go')"
# --files is a newline-separated list, so filenames containing spaces keep
# their boundaries (filenames containing newlines are not supported).
# Only the Go files whose contents were actually changed by the formatter are
# exported back to the checkout, one at a time. Never export a directory (such
# as `.`) with SAVE ARTIFACT ... AS LOCAL: that replaces the local destination
# instead of merging it, which would delete paths excluded by .earthignore
# (.git, build, earthfile2llb/parser/*.go) from the checkout.
fmt-go:
    FROM +golangci-lint-install
    COPY . .
    ARG --description="Newline-separated paths to format with golangci-lint fmt" files="."
    RUN find . -type f -name '*.go' -exec sha256sum {} + | sort > /tmp/fmt-before.sha
    RUN printf '%s\n' "$files" | tr '\n' '\0' | xargs -0 golangci-lint fmt --config=.golangci.yaml --
    RUN find . -type f -name '*.go' -exec sha256sum {} + | sort > /tmp/fmt-after.sha && \
        comm -13 /tmp/fmt-before.sha /tmp/fmt-after.sha | sed 's/^[0-9a-f]*  //' > /tmp/fmt-changed
    # FOR splits on whitespace by default, so iterate over line numbers and
    # look each path up by line, which keeps paths containing spaces intact.
    LET f=""
    FOR n IN $(seq 1 $(wc -l < /tmp/fmt-changed))
        SET f="$(sed -n "${n}p" /tmp/fmt-changed)"
        SAVE ARTIFACT $f AS LOCAL $f
    END

# govulncheck runs govulncheck against the earthbuild project.
govulncheck:
    FROM +go
    # renovate: datasource=go packageName=golang.org/x/vuln/cmd/govulncheck
    ENV govulncheck_version=1.11.0
    RUN go install golang.org/x/vuln/cmd/govulncheck@v$govulncheck_version
    COPY --dir +code/earth /
    FOR mod_path IN $(find . -name go.mod -print0 | xargs -0 dirname)
        ENV mod_name="$(cd $mod_path && go list -m -f '{{.Path}}')"
        RUN \
            --mount type=cache,target=/go/pkg/mod,sharing=shared,id=go-mod \
            --mount type=cache,target=/root/.cache/go-build,sharing=shared,id=go-build \
            --mount type=cache,target=/root/.cache/golangci_lint \

            echo "🛡️ vulnerability check in go module \"$mod_name\"" && \
            cd $mod_path && \
            govulncheck ./... >> /tmp/govulncheck_output || touch /tmp/govulncheck_failed
    END
    # print output for all modules and fail if any vulnerabilities were found
    RUN \
        if [ -f /tmp/govulncheck_failed ]; then \
            cat /tmp/govulncheck_output; \
            exit 1; \
        fi

# markdown-spellcheck runs vale against md files
markdown-spellcheck:
    # renovate: datasource=docker packageName=jdkato/vale
    ARG --description="Vale version used for markdown spellcheck" vale_version=3.32.0
    FROM jdkato/vale:v$vale_version
    COPY .vale/ /etc/vale
    WORKDIR /everything
    COPY . .
    # TODO figure out a way to ignore this pattern in vale (doesn't seem to be working under spelling's filter option)
    RUN find . -type f -iname '*.md' | xargs -n 1 sed -i 's/{[^}]*}//g'
    # TODO remove the greps once the corresponding markdown files have spelling fixed (or techterms added to .vale/styles/HouseStyle/tech-terms/...
    RUN find . -type f -iname '*.md' | xargs vale --config /etc/vale/vale.ini --output line --minAlertLevel error

unit-test-parser:
    FROM +deps
    COPY scripts/unit-test-parser/main.go .
    RUN \
        --mount type=cache,target=/go/pkg/mod,sharing=shared,id=go-mod \
        --mount type=cache,target=/root/.cache/go-build,sharing=shared,id=go-build \
        go build -o testparser main.go
    SAVE ARTIFACT testparser

# unit-test runs unit tests
unit-test:
    FROM +go
    COPY --dir +code/earth /
    COPY +unit-test-parser/testparser .

    ARG --description="Specific unit test name to run (runs all if omitted)" testname

    ARG --description="Go package pattern to test (submodules must be listed explicitly)" pkgname=./...

    RUN \
        --mount type=cache,target=/go/pkg/mod,sharing=shared,id=go-mod \
        --mount type=cache,target=/root/.cache/go-build,sharing=shared,id=go-build \
        testarg=""; \
        if [ -n "$testname" ]; then testarg="-run $testname"; fi; \
        go test -timeout 5m -json $testarg $pkgname | ./testparser

# engine-race runs the engine's own tests under the race detector, shuffled.
#
# Separate from +unit-test because `-race` needs cgo and a C toolchain, and the
# rest of this build deliberately does without one - every other Go target sets
# CGO_ENABLED=0.
#
# Two sweeps in one run, answering different questions: `-race` finds
# unsynchronised access, `-shuffle` finds a test that only passes because
# another ran first. Both were clean when this target was written (E158), which
# is exactly why it exists - a sweep whose findings arrive only when somebody
# remembers to look is not coverage, and the engine has already shipped one
# concurrent-map crash and one test that passed on macOS and failed on Linux.
#
# Longer timeout than +unit-test: the race detector costs roughly four times the
# wall clock on this suite.
engine-race:
    FROM +go
    # -race needs a C compiler; the base image has none.
    RUN apk add --no-cache build-base
    COPY --dir +code/earth /
    ENV CGO_ENABLED=1
    # How many tests may skip here before the run stops being evidence.
    #
    # Measured: 112 of 1466 skip in this container against 76 of 1474 on a Linux
    # developer machine, so CI verifies 97% of what a developer does. The
    # difference is the tests needing a user namespace, an overlay mount or a
    # device node, each of which now asks whether the operation works (E160).
    #
    # A ceiling rather than an equality - tests come and go - but a low one. The
    # failure it exists to catch is a change that makes half the suite skip in
    # the container and leaves the target green, which is what "green" would
    # then mean.
    # **170 rather than 130, and the increase is an accounting change.** The
    # thirty-one tests between those numbers did not stop running here; they
    # stopped *failing* here. Each needed something a hosted runner does not
    # grant - CAP_SYS_ADMIN for a mount namespace, a complete checkout for a
    # fixture, a filesystem whose blocks it had assumed - and each reported that
    # as a defect until it was taught to say "this machine will not" instead
    # (E604, E605, E606, E607).
    #
    # So the same tests run and the same tests do not; what moved is which
    # column they are counted in. Raising the ceiling to cover a genuine
    # reduction in coverage would be this guard's exact failure mode, which is
    # why the number is justified per cause above rather than fitted to the run.
    # **172 rather than 170, and the two are named.** `engine/trace` gained two
    # measurements - what a traced call costs with its path read, and how many
    # calls a build makes (E681, E693) - and both call `SkipIfAlreadyFiltered`,
    # as every filtering test in that package does: a filter installed by an
    # earlier test is process-wide, so whichever runs first is the only one that
    # can. That is a pre-existing property of the package and not coverage these
    # two gave up.
    #
    # A third was avoided rather than counted: the stat loop those two exec is
    # not a test, and as a `TestXxx` that skipped unless its parent started it
    # would have been a permanent skip. It runs from `TestMain` instead and is
    # never collected.
    #
    # 173: `TestCopyingADirectoryMergesIntoTheOneThere` (E704) needs a registry
    # and a sandbox, so like every other end-to-end test here it skips unless
    # `EARTH_TEST_NETWORK` is set, and this container does not set it. The
    # ceiling caught it at 173 > 172 on the commit that added it, which is what
    # it is for - a test that only ever skips is a test nobody runs.
    #
    # 174: `TestAStepsProcIsItsOwn` (E705) is the same shape - a registry and a
    # sandbox - and skips here for the same reason.
    #
    # 175: `TestTheThreadAStepIsStartedFromIsNotFiltered` (E723) asks whether the
    # thread a step is started from is carrying a seccomp filter, because a
    # filter live across `os/exec`'s `CLONE_VFORK` is the deadlock it exists to
    # prevent. `Seccomp:` in /proc is a *mode* and not a count, so under this
    # container's own profile a thread reads 2 whether the filter is the guest's
    # or the container's, and the question cannot be answered here.
    #
    # Not coverage given up. It is answered on any machine that does not filter
    # the test process, which is where it was developed and where it fails if
    # the guest ever installs before the clone again. The alternative was an
    # assertion that reported the runner's filter as the engine's - it did,
    # exactly once, on the first CI run this branch ever had.
    # 176: two arrived together and one left, so the number moves by one.
    #
    # `TestSaveArtifactIfExistsFollowsWhatIsThere` (E788) is the shape of 173 and
    # 174 - it needs a registry and a sandbox, so it skips unless
    # `EARTH_TEST_NETWORK` is set, and this container does not set it.
    #
    # `TestNoCaseAdviceWhenTheGuestUnpacks` (E806) asks whether the case note is
    # withheld when the guest unpacks. There is no note to withhold on a
    # case-sensitive filesystem and Linux is one, so the question cannot be put
    # here at all - it is answered on the machine the note exists for.
    #
    # Verified rather than deduced: the target was run in this container at
    # `62860ec71`, where it reports 175 of 2970 and passes, and at HEAD, where it
    # reports 176 of 3172. Diffing the two skip lists names those two as new and
    # one other as no longer skipping. CI could not have shown this - it prints
    # the top forty and there are a hundred and sixty-three (E824).
    #
    # 177 since the microVM sandbox: `TestAMicroVMBootsAndItsAgentAnswers` needs
    # `/dev/kvm`, a hosted runner has none, and Firecracker cannot emulate what
    # it needs - so that one is skipped here for as long as CI runs on hosted
    # runners, and is run on a machine with hardware virtualisation instead. The
    # number came from CI's own count (177 of 3478), not from a dev box, because
    # a ceiling raised from the other machine's total is a ceiling that turns CI
    # red.
    #
    # 177, and the microVM tests are discounted by their own reason rather than
    # counted - see the `vmskips` line below. It went 176 -> 177 -> 178 -> 181
    # in a day as those tests were written, and a ceiling raised once per new
    # test is a ratchet that only loosens: each raise silently admits whatever
    # *else* has started skipping.
    #
    # Which had already happened. Diffing the skip lists of two runs against the
    # four microVM tests left one over - `TestTheNamespaceBackendIsTheDefault`,
    # which skips because this container cannot make a namespace sandbox at all,
    # a different cause with a different reason. It is the one this is raised
    # for, and it is the only one: 176 + 1, verified against the run's own list
    # rather than deduced.
    # 177 -> 189, and this raise is the one the paragraph above is suspicious
    # of, so here is the evidence rather than the number alone.
    #
    # CI's own counts, which is the only series that may set this: 177 of 3518
    # on 2026-09-07, 188 of 4457 on 2026-09-21 before anything was changed for
    # it, 189 of 4458 after. So eleven of the twelve arrived with the branch's
    # own work over that fortnight - 939 tests were added in it - and one is
    # `TestAnActionMayNameTheImageItsStepStandsOn`, which previously *failed*
    # here for want of a mount and now skips saying so. That one is coverage
    # gained, not lost: a red test verified nothing either.
    #
    # Checked the way the paragraph above asks, against the run's own output
    # rather than deduced. Every skip resolves to an environment capability -
    # 52 no user namespace, 38 no network, then cgroups, skopeo,
    # case-sensitivity and the rest - and the newly skipping tests are all
    # tests that did not exist in the 177 run: the action service, namespace
    # lifetime, a worker's microVM store, a real module cache.
    #
    # It was also being exceeded silently. The ceiling is only checked when the
    # suite passes, and this job had been failing for other reasons, so 188 went
    # unreported until the last of those was fixed.
    #
    # 191 of 4630 on 2026-12-09, the first run since 2026-12-01 (the branch
    # conflicted with main, so the suite did not start). Both new skips are
    # tests from 2026-12-08 that skip for a capability counted above, and both
    # pass in a privileged container with seccomp unconfined:
    # TestAReleasedHandleLeavesNothing (overlay) and
    # TestProcessesTrappingAtOnceAreAllSeen (already under a seccomp filter).
    ARG SKIP_CEILING=191
    # Nothing is excluded. Every test needing a privilege this container does
    # not grant - a user namespace, an overlay mount, a device node - now skips
    # with the reason, because each asks whether the *operation* works rather
    # than whether the uid is zero (E160). The portable tests are swept; the
    # rest say out loud what this machine will not do.
    # **The failure branch grepped for skip reasons too.** `^ *[a-z_]+\.go:`
    # matches "casenote_test.go:102: this machine's temporary directory is
    # case-sensitive" exactly as well as it matches a failure, and this suite
    # skips 161 tests - so `head -40` printed forty skips and stopped, and a run
    # that failed reported nothing about why. Twice, before anybody noticed the
    # diagnostic was the thing that was broken (E609).
    RUN \
        --mount type=cache,target=/go/pkg/mod,sharing=shared,id=go-mod \
        --mount type=cache,target=/root/.cache/go-build,sharing=shared,id=go-build \
        go test -race -shuffle=on -timeout 20m -v ./engine/... > /tmp/t.log 2>&1; \
        rc=$?; \
        grep -E "^ *--- (FAIL|SKIP)" /tmp/t.log | sort | uniq -c | sort -rn | head -40; \
        skipped=$(grep -cE "^ *--- SKIP" /tmp/t.log || true); \
        # **The microVM tests are discounted, not counted.** They need
        # /dev/kvm, a hosted runner has none, and Firecracker cannot emulate
        # what it needs - so every one of them skips here for as long as CI runs
        # on hosted runners. Counting them made the ceiling a number that had to
        # be raised each time one was written, which is a ratchet that only ever
        # loosens: 176 to 177 to 178 to 181 in a day, and each raise silently
        # admitted whatever else had started skipping. Discounting them by their
        # own reason keeps the ceiling about the skips it was written for.
        vmskips=$(grep -c "no microVM on this machine" /tmp/t.log || true); \
        skipped=$((skipped - vmskips)); \
        echo "skipped here: $skipped of $(grep -cE "^ *--- (PASS|SKIP|FAIL)" /tmp/t.log)" \
            "($vmskips microVM tests discounted: this runner has no /dev/kvm)"; \
        if [ "$rc" -ne 0 ]; then \
            echo "--- what failed:"; \
            grep -E "^ *--- FAIL" /tmp/t.log | head -20 || echo "(no test reported FAIL)"; \
            # The package line as well as the test line, because a package can fail
            # without any test failing - a binary that will not build, a TestMain
            # that exits, a panic outside a test - and then every diagnostic above
            # is empty. That happened, and the run reported a bare "FAIL" with
            # nothing anywhere naming which of the twenty-odd packages it was.
            echo "--- packages that failed:"; \
            grep -E "^FAIL[[:space:]]" /tmp/t.log | head -20 || echo "(none named)"; \
            echo "--- with context:"; \
            grep -E -B 8 -A 1 "^ *--- FAIL" /tmp/t.log | head -80; \
            # **`tail` shows the wrong package.** `go test` buffers each
            # package's output and emits it as one block when that package
            # finishes, so the end of the log belongs to whichever package
            # finished *last* - not to the one that failed. engine/fleet was
            # diagnosed three times from twenty lines of a different package's
            # passing output, which is worse than no diagnostic: it looks like
            # evidence (E869).
            #
            # The same mistake made the seed useless. `-shuffle=on` gives every
            # package its own seed, and printing them as an unlabelled list of
            # twenty-two numbers attributes none of them - two were replayed
            # against the wrong package before anyone noticed (E869).
            #
            # Both are fixed by the same move. `go test` emits each package's
            # output as one block terminated by that package's own `ok`/`FAIL`
            # line, so the awk keeps only the block that ends in `FAIL` - which
            # holds that package's seed and the last test it started.
            awk '{b[n++]=$0} /^ok[[:space:]]/{n=0} /^FAIL[[:space:]]/{for(i=0;i<n;i++)print b[i]; n=0}' \
                /tmp/t.log > /tmp/failed.log; \
            echo "--- the seed for the package that failed (not the other twenty-one):"; \
            grep -E "^-test.shuffle" /tmp/failed.log || echo "(no seed line; -shuffle may be off)"; \
            echo "--- and the end of that package's own output:"; \
            tail -120 /tmp/failed.log; \
            # **And what a timeout was doing.** Go prints `panic: test timed out`
            # followed by a goroutine dump naming the running test, which is the
            # only thing that says *which* test hung. None of the greps above
            # match it, so a package that timed out reported a bare package name
            # and nothing else.
            if grep -qE "^panic: test timed out" /tmp/t.log; then \
                echo "--- a test timed out; the goroutine that was running:"; \
                grep -A 12 "panic: test timed out" /tmp/t.log | head -30; \
            fi; \
            exit "$rc"; \
        fi; \
        if [ "$skipped" -gt "$SKIP_CEILING" ]; then \
            echo "more tests skipped than this container should need ($skipped > $SKIP_CEILING):"; \
            echo "a green run that verified less is the failure this ceiling exists to catch"; \
            # **The reason, not just the count.** The count is here and the
            # reasons are in the tree, so the first time this tripped nobody
            # could say which skip had moved: two runs of log archaeology, a
            # diff against a partial log, and the answer in the end was a test
            # that skipped on a *timeout* and so flapped under load (E770).
            # go's -v prints "  file_test.go:12: reason" immediately above each
            # "--- SKIP", so the pairing is free and the grouping says which
            # kind of skip moved - a privilege this container lacks, an opt-in
            # switch, or a machine more capable than the test needs.
            echo "--- every skip, by reason:"; \
            grep -B1 -E "^ *--- SKIP: " /tmp/t.log \
                | grep -E "^ *[a-z0-9_]+\.go:[0-9]+: " \
                | sed -E "s/^ *[a-z0-9_]+\.go:[0-9]+: //" \
                | cut -c1-90 | sort | uniq -c | sort -rn | head -30; \
            # **And the names, all of them, sorted.** The grouping above says
            # which *kind* of skip moved; it cannot say which test, and a new
            # skip that shares a reason with an existing one is invisible in it.
            # Naming them costs a hundred and sixty-odd lines of a log nobody
            # reads unless this trips, and saves reproducing this container to
            # get the same list - which is what finding the last one took: the
            # top forty were printed, there were a hundred and sixty-three, and
            # the two that moved were not among them (E824).
            #
            # Sorted, so the way to use it is `diff` against the last green run.
            echo "--- every skipped test, sorted (diff against a green run):"; \
            grep -E "^ *--- SKIP: " /tmp/t.log \
                | sed -E "s/^ *--- SKIP: //; s/ \([0-9.]+s\)$//" \
                | sort; \
            exit 1; \
        fi

# engine-daemon runs the tests that need a real docker daemon.
#
# Behind the `integration` build tag and therefore skipped by every other
# target, because they take a `dockerd`, a privileged container and several
# seconds each. They are also the only tests that exercise what a `WITH DOCKER`
# step actually gets: a daemon started for it, or one inherited from the step it
# is running inside (E364-E387).
#
# **Privileged, and that is a requirement rather than a convenience.** The daemon
# runs in a mount namespace with a private `/run`, which needs CAP_SYS_ADMIN; a
# plain container fails at `clone` before anything starts. Measured both ways
# before this target was written, so the flag is here because the alternative was
# tried (E387).
#
# `CGO_ENABLED=0` for the same reason every other Go target sets it, and one
# more: a dynamically linked test binary cannot run in a container that has no
# interpreter for it, which is E117's failure arriving in the test harness.
#
# No Go toolchain is needed at *test* time - the tests copy this binary into the
# step they are testing and re-execute it as their prober, the same trick the
# daemon shim uses, so nothing has to be compiled inside a step whose root is
# empty.
engine-daemon:
    FROM +go
    # docker brings dockerd and the client; util-linux brings unshare, which the
    # tests use to clean up what a namespaced daemon wrote as root.
    RUN apk add --no-cache docker util-linux
    COPY --dir +code/earth /
    RUN \
        --mount type=cache,target=/go/pkg/mod,sharing=shared,id=go-mod \
        --mount type=cache,target=/root/.cache/go-build,sharing=shared,id=go-build \
        CGO_ENABLED=0 go test -c -tags integration -o /tmp/daemon.test ./engine/guest/ \
        && CGO_ENABLED=0 go test -c -tags integration -o /tmp/build.test ./engine/cli/
    # How few tests may run here before the run stops being evidence.
    #
    # The mirror of +engine-race's SKIP_CEILING and the same argument: a target
    # that passes because nothing ran is the failure worth catching, and these
    # tests skip themselves when there is no `dockerd` on the machine. A floor
    # turns "no daemon here" from a green run into a red one.
    # **Six, and the seventh is deliberate rather than lost.** The list below
    # named `HowManyEarthTestsBuild`, which sweeps `tests/*.earth` - and
    # `+code`, which this target mounts at /earth, does not carry `tests/`. So
    # it skipped every time this step has ever run, and the floor counted on a
    # test that could not start.
    #
    # Shipping the corpus would make it run, and that is the wrong trade: it
    # builds 286 invocations four at a time, which this suite's own note prices
    # at an hour serially, and it pulls images. The same corpus is run properly
    # by `+test-no-qemu-group1..8` and `+test-misc` in the docker and podman test
    # suites - the jobs that *depend on this one*. Paying fifteen minutes here to
    # preview work that the next job does thoroughly delays the thorough version.
    ARG RAN_FLOOR=6
    # TMPDIR on a cache mount for the build test, and that is a requirement
    # rather than thrift: a container's root is overlayfs and **overlayfs cannot
    # stack on overlayfs**, so a build whose store is under the container's own
    # `/tmp` cannot materialise its first base - which the engine says in as many
    # words, with the remedy. A cache mount is a real filesystem.
    #
    # **For the build test only.** Moving the guest's tests there too made two of
    # them skip: their isolation probe runs as root in a user namespace, which is
    # nobody on a shared directory, and `mkdir: permission denied` became "this
    # machine cannot isolate a step". A fix for one test silently disabling two
    # others is what a floor counting by name catches and a floor counting
    # `--- PASS` would not (E400, E401).
    #
    # EARTH_TEST_NETWORK because the build test pulls a base image; the guest's
    # tests need none.
    # **The daemon binary runs from its own package directory.** `go test -c`
    # relocates the binary and this ran it from `/earth`, where several of
    # `engine/guest`'s tests cannot find what they read: the wire-vocabulary
    # guard opens `proto.go` to enumerate the request kinds, and the isolation
    # gate reads source too. `go test` guarantees the package directory as the
    # working directory and compiling the binary out of the tree took that away,
    # so two guards failed for having been moved rather than for being wrong
    # (E629).
    #
    # **`-test.timeout`, because a compiled test binary has none.** `go test`
    # passes 10m by default; run directly, a hung test waits for the job's own
    # limit. 3bd43e527 sat here for six hours with no output - the step's log is
    # buffered - and the panic a timeout prints, with every goroutine's stack, is
    # the only record a hang leaves.
    #
    # **Both binaries' statuses, not the last one's.** This was a `;` list, and a
    # list exits with its last command's status, so `daemon.test` could fail and
    # the step stay green: `TestAnActionOverAStepsSocketProducesALayer` was red
    # on every Linux run for three weeks, and two more tests were red on most
    # CI runs, with nothing to show for it but a bare `--- FAIL` line nobody was
    # asked to read. The details below print only on a non-zero status, which is
    # why they never printed.
    RUN --privileged \
        --mount type=cache,target=/scratch,id=engine-daemon-scratch \
        sh -c "(cd /earth/engine/guest && /tmp/daemon.test -test.v -test.timeout 20m); d=\$?; \
               TMPDIR=/scratch EARTH_TEST_NETWORK=1 EARTH_CORPUS_DIR=/earth /tmp/build.test -test.v -test.timeout 20m \
                   -test.run 'ABuildWithADockerBlockRuns|ABuildInsideABuild'; b=\$?; \
               [ \$d -eq 0 ] && [ \$b -eq 0 ]" \
            > /tmp/d.log 2>&1; \
        rc=$?; \
        grep -E "^ *--- (FAIL|SKIP)" /tmp/d.log | head -20; \
        # The four that need a real daemon, named one by one.
        #
        # Neither `--- PASS` nor a name pattern works: this binary holds the
        # package's whole unit suite, so a plain count is in the hundreds and a
        # daemon-ish pattern still matches 33 tests that never start one. Either
        # would let a green run clear the floor while verifying nothing, which is
        # the failure the floor exists to catch (E400).
        #
        # A written-out list goes stale when a test is renamed, and that is the
        # trade: it goes stale *loudly*, by failing here, rather than quietly by
        # matching nothing.
        passed=$(grep -cE "^ *--- PASS: Test(TheWholeDaemonLifetimeAgainstARealDockerd|ADaemonStartsInAUserNamespace|AStepIsGivenADaemonAtItsOwnPath|AStepReachesADaemonItDidNotStart|ABuildWithADockerBlockRuns|ABuildInsideABuild)" /tmp/d.log || true); \
        echo "daemon tests passed: $passed"; \
        if [ "$rc" -ne 0 ]; then grep -E "^ *--- FAIL|^ *[a-z_]+\.go:" /tmp/d.log | head -40; exit "$rc"; fi; \
        if [ "$passed" -lt "$RAN_FLOOR" ]; then \
            echo "only $passed daemon test(s) ran, and this target is evidence for none of them"; \
            echo "a green run that verified nothing is the failure this floor exists to catch"; \
            exit 1; \
        fi

# unit-test-scripts runs unit tests for the shell scripts baked into the images.
unit-test-scripts:
    FROM alpine:3.24.4
    WORKDIR /shell_scripts
    COPY ./buildkitd/earth-env.sh ./buildkitd/earth-env-test.sh ./
    RUN sh ./earth-env-test.sh

# fuzz-test runs fuzz tests
fuzz-test:
    FROM +go
    COPY --dir +code/earth /
    # --no-cache so every invocation actually fuzzes, rather than replaying a
    # cached result for unchanged inputs. Do not use RUN --push here: it is
    # skipped entirely unless the build is invoked with --push (see #729).
    RUN --no-cache \
        --mount type=cache,target=/go/pkg/mod,sharing=shared,id=go-mod \
        --mount type=cache,target=/root/.cache/go-build,sharing=shared,id=go-build \
        go test -run=^$ -fuzz=. -fuzztime=10s ./internal/earthfile

# integration-test runs integration tests (including unit tests).
integration-test:
    FROM +go
    RUN apk add --no-cache podman fuse-overlayfs crun
    COPY --dir +code/earth /
    COPY +unit-test-parser/testparser .
    COPY run-integration-tests.sh .

    ARG --description="Specific unit test name to run (runs all if omitted)" testname

    ARG --description="Go package pattern to test (submodules must be listed explicitly)" pkgname=./...

    ARG --description="Docker Hub registry mirror host to pull base images through" DOCKERHUB_MIRROR
    ARG --description="Mark the Docker Hub mirror as an insecure registry" DOCKERHUB_MIRROR_INSECURE=false
    ARG --description="Reach the Docker Hub mirror over plain HTTP" DOCKERHUB_MIRROR_HTTP=false
    ARG --description="Log in to the Docker Hub mirror using DOCKERHUB_MIRROR_USER and DOCKERHUB_MIRROR_PASS secrets" DOCKERHUB_MIRROR_AUTH=false

    IF [ -n "$DOCKERHUB_MIRROR" ]
        RUN mkdir -p /etc/docker
        RUN echo "{\"registry-mirrors\": [\"http://$DOCKERHUB_MIRROR\"]" > /etc/docker/daemon.json
        IF [ "$DOCKERHUB_MIRROR_INSECURE" = "true" ] || [ "$DOCKERHUB_MIRROR_HTTP" = "true" ]
          RUN echo ", \"insecure-registries\": [\"$DOCKERHUB_MIRROR\"]" >> /etc/docker/daemon.json
        END
        RUN echo "}" >> /etc/docker/daemon.json
    END
    IF [ "$DOCKERHUB_MIRROR_AUTH" = "true" ]
        WITH DOCKER
            RUN \
                --secret DOCKERHUB_MIRROR_USER \
                --secret DOCKERHUB_MIRROR_PASS \
                --mount type=cache,target=/go/pkg/mod,sharing=shared,id=go-mod \
                --mount type=cache,target=/root/.cache/go-build,sharing=shared,id=go-build \
                ./run-integration-tests.sh
        END
    ELSE
        WITH DOCKER
            RUN \
                --mount type=cache,target=/go/pkg/mod,sharing=shared,id=go-mod \
                --mount type=cache,target=/root/.cache/go-build,sharing=shared,id=go-build \
                ./run-integration-tests.sh
        END
    END

# debugger builds the earthly debugger and saves the artifact in build/earth_debugger
debugger:
    FROM +code
    ENV CGO_ENABLED=0
    ARG TARGETARCH
    ARG --description="Go target architecture" GOARCH=$TARGETARCH
    ARG --description="Extra flags appended to the Go linker (-ldflags)" GO_EXTRA_LDFLAGS=""
    ARG EARTHLY_TARGET_TAG
    ARG --description="Version string baked into the binary" VERSION=$EARTHLY_TARGET_TAG
    ARG EARTH_GIT_HASH
    RUN \
        --mount type=cache,target=/go/pkg/mod,sharing=shared,id=go-mod \
        --mount type=cache,target=/root/.cache/go-build,sharing=shared,id=go-build \
        go build \
            -ldflags "-X main.Version=$VERSION -X main.GitSha=$EARTH_GIT_HASH $GO_EXTRA_LDFLAGS" \
            -tags netgo -installsuffix netgo \
            -o build/earth_debugger \
            cmd/debugger/*.go
    SAVE ARTIFACT build/earth_debugger

# cache-helper builds the cache helper as a WASI module.
#
# **One artefact for every machine in a fleet.** A cache helper has to run where
# the cache is, and a fleet is deliberately unlike itself - an arm64 Mac driving
# amd64 steps, a worker of either. A `wasip1/wasm` build is the same bytes
# everywhere, so the thing an Earthfile names with `CACHE --helper` is one file
# rather than a manifest of them.
#
# CGO_ENABLED=0 for the reason every other Go target here sets it, and because
# `wasip1` has no C toolchain to offer anyway.
cache-helper:
    FROM +code
    ENV CGO_ENABLED=0
    # One artefact per format, because a helper is one format. A bundled
    # binary can probe a cache it is shown, and cannot probe one that does not
    # exist yet - which is precisely what `import` is handed.
    FOR kind IN go-mod go-build npm cargo
        RUN \
            --mount type=cache,target=/go/pkg/mod,sharing=shared,id=go-mod \
            --mount type=cache,target=/root/.cache/go-build,sharing=shared,id=go-build \
            GOOS=wasip1 GOARCH=wasm go build \
                -ldflags "-X main.only=$kind" \
                -o build/cachehelper-$kind.wasm ./tools/cachehelper/
    END
    SAVE ARTIFACT build/cachehelper-go-mod.wasm AS LOCAL cachehelper-go-mod.wasm
    SAVE ARTIFACT build/cachehelper-go-build.wasm AS LOCAL cachehelper-go-build.wasm
    SAVE ARTIFACT build/cachehelper-npm.wasm AS LOCAL cachehelper-npm.wasm
    SAVE ARTIFACT build/cachehelper-cargo.wasm AS LOCAL cachehelper-cargo.wasm

# earthly builds the EarthBuild CLI and docker image.
earthly:
    FROM +code
    ENV CGO_ENABLED=0
    ARG TARGETOS
    ARG TARGETARCH
    ARG --description="Go target operating system" GOOS=$TARGETOS
    ARG --description="Go target architecture" GOARCH=$TARGETARCH
    ARG --description="Go ARM64 microarchitecture level (GOARM64)" GOARM64=v8.0
    ARG --description="Go AMD64 microarchitecture level (GOAMD64)" GOAMD64=v2
    ARG --description="Extra flags appended to the Go linker (-ldflags)" GO_EXTRA_LDFLAGS=""
    ARG --description="Go compiler flags passed as -gcflags (e.g. 'all=-N -l' disables optimizations for delve)" GO_GCFLAGS
    ARG --description="Name of the built executable file" EXECUTABLE_NAME="earthly"
    ARG --description="Installation name for the config directory and buildkitd container" DEFAULT_INSTALLATION_NAME="earth-dev"
    ARG EARTHLY_TARGET_TAG_DOCKER
    ARG --description="Version string baked into the binaries" VERSION="dev-$EARTHLY_TARGET_TAG_DOCKER"
    ARG EARTH_GIT_HASH
    # TODO: this works for CI but the final value should probably come from dockerhub
    ARG --description="Default buildkitd image (must be fully qualified for alternative frontend support)" DEFAULT_BUILDKITD_IMAGE=$IMAGE_REGISTRY:buildkitd-$VERSION
    ARG --description="Go build tags enabling BuildKit Dockerfile features" BUILD_TAGS=dfrunmount dfrunsecurity dfsecrets dfssh dfrunnetwork dfheredoc forceposix
    RUN mkdir -p build
    RUN printf "$BUILD_TAGS" > ./build/tags && echo "$(cat ./build/tags)"
    RUN printf '-X main.DefaultBuildkitdImage='"$DEFAULT_BUILDKITD_IMAGE" > ./build/ldflags && \
        printf ' -X main.Version='"$VERSION" >> ./build/ldflags && \
        printf ' -X main.GitSha='"$EARTH_GIT_HASH" >> ./build/ldflags && \
        printf ' -X main.DefaultInstallationName='"$DEFAULT_INSTALLATION_NAME" >> ./build/ldflags && \
        printf ' '"$GO_EXTRA_LDFLAGS" >> ./build/ldflags && \
        echo "$(cat ./build/ldflags)"
    RUN \
        --mount type=cache,target=/go/pkg/mod,sharing=shared,id=go-mod \
        --mount type=cache,target=/root/.cache/go-build,sharing=shared,id=go-build \
        go build \
            -tags "$(cat ./build/tags)" \
            -ldflags "$(cat ./build/ldflags)" \
            -gcflags="${GO_GCFLAGS}" \
            -o build/$EXECUTABLE_NAME \
            cmd/earth/*.go
    SAVE ARTIFACT ./build/tags
    SAVE ARTIFACT ./build/ldflags
    SAVE ARTIFACT build/$EXECUTABLE_NAME AS LOCAL "build/$GOOS/$GOARCH$VARIANT/$EXECUTABLE_NAME"
    SAVE IMAGE --cache-from=earthly/earthly:main

# native-engine builds the post-BuildKit engine's own binaries.
#
# The bootstrap. Everything else here builds the BuildKit front end; this builds
# the engine that is meant to replace it, with itself - so the engine is the
# first consumer of its own output and a defect in a layer write shows up as a
# binary that does not run rather than as a digest nobody re-checks.
#
# Both for Linux: `earth-guestd` runs inside the sandbox and has no other
# platform, and `earth-native` is built for the same one so that a Linux host
# has the pair. A developer's machine builds them with `go build`, which is what
# the verify script does; this is what a deployment installs.
native-engine:
    FROM +code
    ENV CGO_ENABLED=0
    ARG TARGETARCH
    ARG GOOS=linux
    ARG GOARCH=$TARGETARCH
    RUN mkdir -p build
    RUN \
        --mount type=cache,target=/go/pkg/mod,sharing=shared,id=go-mod \
        --mount type=cache,target=/root/.cache/go-build,sharing=shared,id=go-build \
        go build -o build/earth-native ./cmd/earth-native && \
        go build -o build/earth-guestd ./cmd/earth-guestd
    SAVE ARTIFACT build/earth-native AS LOCAL "build/$GOOS/$GOARCH/earth-native"
    SAVE ARTIFACT build/earth-guestd AS LOCAL "build/$GOOS/$GOARCH/earth-guestd"

# earthly-linux-amd64 builds the earthly artifact  for linux amd64
earthly-linux-amd64:
    FROM alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
    WORKDIR /earth
    ARG --description="Go compiler flags passed as -gcflags (e.g. 'all=-N -l' disables optimizations for delve)" GO_GCFLAGS
    # Release metadata baked into the binary via ldflags in +earthly. These are
    # declared here (mirroring +earthly's own defaults) and forwarded explicitly
    # so that values passed by callers -- e.g. release+signed-release -- actually
    # reach +earthly. Without forwarding, COPY-scoped --args stop at this target
    # and the binary silently falls back to dev defaults, e.g. a buildkit image
    # of $IMAGE_REGISTRY:buildkitd-$VERSION instead of the intended release image.
    #
    # EARTHLY_TARGET_TAG_DOCKER must be declared before it is referenced below,
    # otherwise it expands to empty and the dev VERSION becomes "dev-" -- which
    # bakes in a buildkitd image of buildkitd-dev- that does not match the
    # buildkitd-dev-<tag> image the local +for-* targets actually build.
    ARG EARTHLY_TARGET_TAG_DOCKER
    ARG --description="Version string baked into the binaries" VERSION="dev-$EARTHLY_TARGET_TAG_DOCKER"
    ARG --description="Installation name for the config directory and buildkitd container" DEFAULT_INSTALLATION_NAME="earth-dev"
    ARG --description="Default buildkitd image reference used by the CLI" DEFAULT_BUILDKITD_IMAGE="$IMAGE_REGISTRY:buildkitd-$VERSION"
    COPY (+earthly/* \
        --GOOS=linux \
        --GOARCH=amd64 \
        --GO_GCFLAGS="${GO_GCFLAGS}" \
        --VERSION="${VERSION}" \
        --DEFAULT_INSTALLATION_NAME="${DEFAULT_INSTALLATION_NAME}" \
        --DEFAULT_BUILDKITD_IMAGE="${DEFAULT_BUILDKITD_IMAGE}" \
        ) ./
    SAVE ARTIFACT ./*

# earthly-linux-arm64 builds the earthly artifact  for linux arm64
earthly-linux-arm64:
    FROM alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
    WORKDIR /earth
    ARG --description="Go compiler flags passed as -gcflags (e.g. 'all=-N -l' disables optimizations for delve)" GO_GCFLAGS
    # See earthly-linux-amd64 for why these are declared and forwarded explicitly.
    ARG EARTHLY_TARGET_TAG_DOCKER
    ARG --description="Version string baked into the binaries" VERSION="dev-$EARTHLY_TARGET_TAG_DOCKER"
    ARG --description="Installation name for the config directory and buildkitd container" DEFAULT_INSTALLATION_NAME="earth-dev"
    ARG --description="Default buildkitd image reference used by the CLI" DEFAULT_BUILDKITD_IMAGE="$IMAGE_REGISTRY:buildkitd-$VERSION"
    COPY (+earthly/* \
        --GOOS=linux \
        --GOARCH=arm64 \
        --GO_GCFLAGS="${GO_GCFLAGS}" \
        --VERSION="${VERSION}" \
        --DEFAULT_INSTALLATION_NAME="${DEFAULT_INSTALLATION_NAME}" \
        --DEFAULT_BUILDKITD_IMAGE="${DEFAULT_BUILDKITD_IMAGE}" \
        ) ./
    SAVE ARTIFACT ./*

# earthly-darwin-amd64 builds the earthly artifact  for darwin amd64
earthly-darwin-amd64:
    FROM alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
    WORKDIR /earth
    ARG --description="Go compiler flags passed as -gcflags (e.g. 'all=-N -l' disables optimizations for delve)" GO_GCFLAGS
    # See earthly-linux-amd64 for why these are declared and forwarded explicitly.
    ARG EARTHLY_TARGET_TAG_DOCKER
    ARG --description="Version string baked into the binaries" VERSION="dev-$EARTHLY_TARGET_TAG_DOCKER"
    ARG --description="Installation name for the config directory and buildkitd container" DEFAULT_INSTALLATION_NAME="earth-dev"
    ARG --description="Default buildkitd image reference used by the CLI" DEFAULT_BUILDKITD_IMAGE="$IMAGE_REGISTRY:buildkitd-$VERSION"
    COPY (+earthly/* \
        --GOOS=darwin \
        --GOARCH=amd64 \
        --GO_GCFLAGS="${GO_GCFLAGS}" \
        --VERSION="${VERSION}" \
        --DEFAULT_INSTALLATION_NAME="${DEFAULT_INSTALLATION_NAME}" \
        --DEFAULT_BUILDKITD_IMAGE="${DEFAULT_BUILDKITD_IMAGE}" \
        ) ./
    SAVE ARTIFACT ./*

# earthly-darwin-arm64 builds the earthly artifact for darwin arm64
earthly-darwin-arm64:
    FROM alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
    WORKDIR /earth
    ARG --description="Go compiler flags passed as -gcflags (e.g. 'all=-N -l' disables optimizations for delve)" GO_GCFLAGS
    # See earthly-linux-amd64 for why these are declared and forwarded explicitly.
    ARG EARTHLY_TARGET_TAG_DOCKER
    ARG --description="Version string baked into the binaries" VERSION="dev-$EARTHLY_TARGET_TAG_DOCKER"
    ARG --description="Installation name for the config directory and buildkitd container" DEFAULT_INSTALLATION_NAME="earth-dev"
    ARG --description="Default buildkitd image reference used by the CLI" DEFAULT_BUILDKITD_IMAGE="$IMAGE_REGISTRY:buildkitd-$VERSION"
    COPY (+earthly/* \
        --GOOS=darwin \
        --GOARCH=arm64 \
        --GO_GCFLAGS="${GO_GCFLAGS}" \
        --VERSION="${VERSION}" \
        --DEFAULT_INSTALLATION_NAME="${DEFAULT_INSTALLATION_NAME}" \
        --DEFAULT_BUILDKITD_IMAGE="${DEFAULT_BUILDKITD_IMAGE}" \
        ) ./
    SAVE ARTIFACT ./*

# earthly-windows-arm64 builds the earthly artifact  for windows arm64
earthly-windows-amd64:
    FROM alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
    WORKDIR /earth
    ARG --description="Go compiler flags passed as -gcflags (e.g. 'all=-N -l' disables optimizations for delve)" GO_GCFLAGS
    # See earthly-linux-amd64 for why these are declared and forwarded explicitly.
    ARG EARTHLY_TARGET_TAG_DOCKER
    ARG --description="Version string baked into the binaries" VERSION="dev-$EARTHLY_TARGET_TAG_DOCKER"
    ARG --description="Installation name for the config directory and buildkitd container" DEFAULT_INSTALLATION_NAME="earth-dev"
    ARG --description="Default buildkitd image reference used by the CLI" DEFAULT_BUILDKITD_IMAGE="$IMAGE_REGISTRY:buildkitd-$VERSION"
    COPY (+earthly/* \
        --GOOS=windows \
        --GOARCH=amd64 \
        --GO_GCFLAGS="${GO_GCFLAGS}" \
        --VERSION="${VERSION}" \
        --DEFAULT_INSTALLATION_NAME="${DEFAULT_INSTALLATION_NAME}" \
        --DEFAULT_BUILDKITD_IMAGE="${DEFAULT_BUILDKITD_IMAGE}" \
        --EXECUTABLE_NAME=earthly.exe \
        ) ./
    SAVE ARTIFACT ./*

# earthly-all builds earthly for all supported environments
# This includes:
# linux amd64 and linux arm64
# Darwin amd64 and arm64
# Windows amd64
all-binaries:
    FROM alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
    WORKDIR /earth
    # Release metadata, forwarded to every per-platform target so that callers
    # such as release+signed-release can set it once here and have it baked into
    # all binaries. See earthly-linux-amd64 for details.
    ARG EARTHLY_TARGET_TAG_DOCKER
    ARG --description="Version string baked into the binaries" VERSION="dev-$EARTHLY_TARGET_TAG_DOCKER"
    ARG --description="Installation name for the config directory and buildkitd container" DEFAULT_INSTALLATION_NAME="earth-dev"
    ARG --description="Default buildkitd image reference used by the CLI" DEFAULT_BUILDKITD_IMAGE="$IMAGE_REGISTRY:buildkitd-$VERSION"
    COPY (+earthly-linux-amd64/earthly \
        --VERSION="${VERSION}" \
        --DEFAULT_INSTALLATION_NAME="${DEFAULT_INSTALLATION_NAME}" \
        --DEFAULT_BUILDKITD_IMAGE="${DEFAULT_BUILDKITD_IMAGE}") ./earth-linux-amd64
    COPY (+earthly-linux-arm64/earthly \
        --VERSION="${VERSION}" \
        --DEFAULT_INSTALLATION_NAME="${DEFAULT_INSTALLATION_NAME}" \
        --DEFAULT_BUILDKITD_IMAGE="${DEFAULT_BUILDKITD_IMAGE}") ./earth-linux-arm64
    COPY (+earthly-darwin-amd64/earthly \
        --VERSION="${VERSION}" \
        --DEFAULT_INSTALLATION_NAME="${DEFAULT_INSTALLATION_NAME}" \
        --DEFAULT_BUILDKITD_IMAGE="${DEFAULT_BUILDKITD_IMAGE}") ./earth-darwin-amd64
    COPY (+earthly-darwin-arm64/earthly \
        --VERSION="${VERSION}" \
        --DEFAULT_INSTALLATION_NAME="${DEFAULT_INSTALLATION_NAME}" \
        --DEFAULT_BUILDKITD_IMAGE="${DEFAULT_BUILDKITD_IMAGE}") ./earth-darwin-arm64
    COPY (+earthly-windows-amd64/earthly.exe \
        --VERSION="${VERSION}" \
        --DEFAULT_INSTALLATION_NAME="${DEFAULT_INSTALLATION_NAME}" \
        --DEFAULT_BUILDKITD_IMAGE="${DEFAULT_BUILDKITD_IMAGE}") ./earth-windows-amd64.exe
    SAVE ARTIFACT ./*

# earthly-docker builds earthly as a docker image and pushes
earthly-docker:
    ARG EARTHLY_TARGET_TAG_DOCKER
    ARG --description="Image tag to publish" TAG="dev-$EARTHLY_TARGET_TAG_DOCKER"
    ARG --description="Buildkit source to build against (local path such as ../buildkit or github.com/EarthBuild/buildkit:<git-ref>)" BUILDKIT_PROJECT
    ARG --description="Also tag and push the image as latest" PUSH_LATEST_TAG="false"
    ARG --description="Also tag and push the image as a prerelease" PUSH_PRERELEASE_TAG="false"
    # Release metadata baked into the embedded CLI. These mirror the dev
    # defaults of +earthly and must be forwarded explicitly (see
    # earthly-linux-amd64 for details). Release builds override them via
    # release+release-dockerhub so the CLI inside the published image points at
    # the buildkitd image the release actually publishes, keeping it in sync
    # with the released binaries (+all-binaries).
    ARG --description="Version string baked into the image" VERSION="$TAG"
    ARG --description="Default buildkitd image reference used by the CLI" DEFAULT_BUILDKITD_IMAGE="$IMAGE_REGISTRY:buildkitd-$TAG"
    # DEFAULT_INSTALLATION_NAME must match what the release binaries bake in
    # (release+signed-release passes "earth"), otherwise the CLI inside the
    # published image disagrees with the released binaries about its own name,
    # its config dir, its buildkitd container and its cache volume.
    #
    # Unlike the +earthly-* binary targets this does not default to
    # "earth-dev": that default exists to keep a dev binary's config dir and
    # buildkitd container off a developer's real ones, which is moot inside a
    # container, so the image build uses the release name instead.
    ARG --description="Installation name for the config directory and buildkitd container" DEFAULT_INSTALLATION_NAME="earth"
    # RELEASE_VERSION keeps the embedded buildkitd's reported version in sync
    # with the CLI version, and makes this the same buildkitd build as
    # release+perform-release-buildkitd-dockerhub pushes.
    FROM ./buildkitd+buildkitd --BUILDKIT_PROJECT="$BUILDKIT_PROJECT" --TAG="$TAG" --RELEASE_VERSION="$VERSION"
    RUN apk add --no-cache docker-cli libcap-ng-utils git
    # **This image is a buildkitd, so its CLI speaks to it.** The entrypoint
    # starts that daemon; a CLI in here defaulting to the native engine would
    # boot a daemon it never used, and refuse every remote target - the native
    # engine builds only from a checkout. The workflow sets EARTH_ENGINE for the
    # job, and a job's environment does not cross into `docker run`, so the
    # image is the only thing that can say this about itself.
    #
    # **It reaches the integration tests too**, which are built FROM this image,
    # and that is what makes their nested `earth` invocations work: a test that
    # runs a build inside a step gets this CLI, and this CLI now knows which
    # engine it has. Without it, `tests/scrub-https-credentials` expected
    # "failed to fetch remote" from a remote target and got native's "it is not
    # a local target" instead.
    #
    # A consequence worth stating: the Native jobs run their *outer* build on
    # the native engine and their nested builds on buildkit. That is what is
    # being tested - the engine under test is the one running the suite - and
    # `-e EARTH_ENGINE=native` overrides it if inner-native is ever wanted.
    ENV EARTH_ENGINE=buildkit
    # When Earthbuild is run from a container, the registry proxy networking setup
    # will fail as the registry is meant to be run on a dynamic localhost port
    # (which won't be exposed by the container). Let's fall back to tar-based
    # image transfer until this can be addressed further.
    ENV EARTH_DISABLE_REMOTE_REGISTRY_PROXY=true
    # Tells earth-entrypoint.sh which installation name the CLI was built with,
    # so it can find the certificates generated under ~/.<name>/certs, and the
    # config under /etc/.<name>.
    #
    # Deliberately not EARTH_INSTALLATION_NAME: that is the CLI's own variable,
    # and setting it here would take precedence over a caller's
    # EARTHLY_INSTALLATION_NAME, silently ignoring the deprecated spelling.
    ENV EARTH_IMAGE_INSTALLATION_NAME="$DEFAULT_INSTALLATION_NAME"
    COPY earth-entrypoint.sh /usr/bin/earth-entrypoint.sh
    # earthly-entrypoint.sh remains a symlink for one deprecation cycle: it is
    # the documented entrypoint in the CI integration guides.
    RUN ln -s earth-entrypoint.sh /usr/bin/earthly-entrypoint.sh
    ENTRYPOINT ["/usr/bin/earth-entrypoint.sh"]
    WORKDIR /workspace
    COPY (+earthly/earthly \
        --VERSION="$VERSION" \
        --DEFAULT_BUILDKITD_IMAGE="$DEFAULT_BUILDKITD_IMAGE" \
        --DEFAULT_INSTALLATION_NAME="$DEFAULT_INSTALLATION_NAME" \
        ) /usr/bin/earth
    # earthly remains a symlink for one deprecation cycle; the CLI warns when
    # invoked under that name (see warnRenamedFromEarthly).
    RUN ln -s earth /usr/bin/earthly

    # TODO update cache-from to use earthbuild/earthbuild:main
    # Multiple SAVE IMAGE's lead to differing image digests, but multiple
    # arguments to the save SAVE IMAGE do not. Using variables here doesn't work
    # either, unfortunately, as the names are quoted and treated as a single arg.
    IF [ "$PUSH_LATEST_TAG" == "true" ]
       SAVE IMAGE --push --cache-from=earthly/earthly:main $IMAGE_REGISTRY:$TAG $IMAGE_REGISTRY:latest
    ELSE IF [ "$PUSH_PRERELEASE_TAG" == "true" ]
       SAVE IMAGE --push --cache-from=earthly/earthly:main $IMAGE_REGISTRY:$TAG $IMAGE_REGISTRY:prerelease
    ELSE
       SAVE IMAGE --push --cache-from=earthly/earthly:main $IMAGE_REGISTRY:$TAG
    END

# earthbuild-integration-test-base builds earthly docker and then
# if no dockerhub mirror is not set it will attempt to login to dockerhub using the provided docker hub username and token.
# Otherwise, it will attempt to login to the docker hub mirror using the provided username and password
earthbuild-integration-test-base:
    FROM --pass-args +earthly-docker
    RUN apk update && apk add pcre-tools curl python3 bash perl findutils expect yq && apk add --upgrade sed
    COPY scripts/acbtest/acbtest scripts/acbtest/acbgrep /bin/
    ENV NO_DOCKER=1
    ENV NETWORK_MODE=host # Note that this breaks access to embedded registry in WITH DOCKER.
    ENV EARTH_VERSION_FLAG_OVERRIDES=no-use-registry-for-with-docker # Use tar-based due to above.
    WORKDIR /test

    # The inner buildkit requires Docker hub creds to prevent rate-limiting issues.
    ARG --description="Docker Hub registry mirror host to pull base images through" DOCKERHUB_MIRROR
    ARG --description="Mark the Docker Hub mirror as an insecure registry" DOCKERHUB_MIRROR_INSECURE=false
    ARG --description="Reach the Docker Hub mirror over plain HTTP" DOCKERHUB_MIRROR_HTTP=false
    ARG --description="Log in to the Docker Hub mirror using DOCKERHUB_MIRROR_USER and DOCKERHUB_MIRROR_PASS secrets" DOCKERHUB_MIRROR_AUTH=false

    ARG --description="Log in to Docker Hub and pull from it instead of a mirror" DOCKERHUB_AUTH=false

    COPY setup-registry.sh .

    IF [ "$DOCKERHUB_MIRROR_AUTH" = "true" ]
        RUN --secret DOCKERHUB_MIRROR_USER --secret DOCKERHUB_MIRROR_PASS ./setup-registry.sh
    ELSE IF [ "$DOCKERHUB_AUTH" = "true" ]
        RUN --secret DOCKERHUB_USER --secret DOCKERHUB_PASS ./setup-registry.sh
    ELSE
        RUN ./setup-registry.sh
    END
    RUN rm ./setup-registry.sh

    # pull out buildkit_additional_config from the earth config, for the special case of earth-in-earth testing
    # which runs earth-entrypoint.sh, which calls buildkitd/entrypoint, which requires EARTH_VERSION_FLAG_OVERRIDES to be set
    # NOTE: yq will print out `null` if the key does not exist, this will cause a literal null to be inserted into /etc/buildkit.toml, which will
    # cause buildkit to crash -- this is why we first assign it to a tmp variable, followed by an if.
    # The path follows the installation name the image was built with, matching where setup-registry.sh wrote it.
    ENV EARTH_ADDITIONAL_BUILDKIT_CONFIG="$(export tmp=$(cat "/etc/.${EARTH_IMAGE_INSTALLATION_NAME:-earth}/config.yml" | yq .global.buildkit_additional_config); if [ "$tmp" != "null" ]; then echo "$tmp"; fi)"

# prerelease builds and pushes the prerelease version of earthly.
# Tagged as prerelease
prerelease:
    FROM alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
    ARG --description="Buildkit source to build against (local path such as ../buildkit or github.com/EarthBuild/buildkit:<git-ref>)" BUILDKIT_PROJECT
    BUILD \
        --platform=linux/amd64 \
        --platform=linux/arm64 \
        ./buildkitd+buildkitd --TAG=prerelease  --BUILDKIT_PROJECT="$BUILDKIT_PROJECT"
    COPY (+all-binaries/* --VERSION=prerelease --DEFAULT_INSTALLATION_NAME=earthly) /
    SAVE IMAGE --push $IMAGE_REGISTRY:earthlybinaries-prerelease

# prerelease-script copies the earth script and saves it as an artifact
prerelease-script:
    FROM alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
    COPY ./earth ./
    # This script is useful in other repos too.
    SAVE ARTIFACT ./earth

# ci-release builds earthly for linux/amd64 in a container and pushes wtth the tag
# EARTH_GIT_HASH-TAG_SUFFIX Where TAG_SUFFIX must be provided
ci-release:
    FROM alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
    # TODO: this was multiplatform, but that skyrocketed our build times. #2979
    # may help.
    ARG --description="Buildkit source to build against (local path such as ../buildkit or github.com/EarthBuild/buildkit:<git-ref>)" BUILDKIT_PROJECT
    ARG EARTH_GIT_HASH
    ARG --description="Suffix appended to the release tag (EARTH_GIT_HASH-TAG_SUFFIX)" --required TAG_SUFFIX
    BUILD \
        --platform=linux/amd64 \
        ./buildkitd+buildkitd --TAG=${EARTH_GIT_HASH}-${TAG_SUFFIX} --BUILDKIT_PROJECT="$BUILDKIT_PROJECT" --DOCKERHUB_BUILDKIT_IMG="buildkitd-staging"
    # +ci-release is the binary the integration suites actually run (stage2-setup
    # extracts it via `earthly upgrade`), so its installation name determines the
    # buildkitd container those suites address. It must match the pin in ci.yml
    # and build-earthly.yml -- see the comment there.
    COPY (+earthly/earthly --DEFAULT_BUILDKITD_IMAGE="$IMAGE_REGISTRY:buildkitd-staging-${EARTH_GIT_HASH}-${TAG_SUFFIX}" --VERSION=${EARTH_GIT_HASH}-${TAG_SUFFIX} --DEFAULT_INSTALLATION_NAME=earth) /earthly-linux-amd64

    # TODO after bootstrap, we should use our own buildkitd image as the cache-from image
    SAVE IMAGE --cache-from=docker.io/earthbuild/buildkitd:main --push $IMAGE_REGISTRY:earthlybinaries-${EARTH_GIT_HASH}-${TAG_SUFFIX}

# for-own builds earthly-buildkitd and the earthly CLI for the current system
# and saves the final CLI binary locally at ./build/own/earthly
for-own:
    FROM alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
    WORKDIR /earth
    ARG --description="Buildkit source to build against (local path such as ../buildkit or github.com/EarthBuild/buildkit:<git-ref>)" BUILDKIT_PROJECT
    ARG --description="Go compiler flags passed as -gcflags (e.g. 'all=-N -l' disables optimizations for delve)" GO_GCFLAGS
    BUILD ./buildkitd+buildkitd --BUILDKIT_PROJECT="$BUILDKIT_PROJECT"
    COPY (+earthly/earthly --GO_GCFLAGS="${GO_GCFLAGS}") ./
    SAVE ARTIFACT ./earthly AS LOCAL ./build/own/earthly

# for-linux builds earthly-buildkitd and the earthly CLI for the a linux amd64 system
# and saves the final CLI binary locally in the ./build/linux folder.
for-linux:
    FROM alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
    WORKDIR /earth
    ARG --description="Buildkit source to build against (local path such as ../buildkit or github.com/EarthBuild/buildkit:<git-ref>)" BUILDKIT_PROJECT
    ARG --description="Go compiler flags passed as -gcflags (e.g. 'all=-N -l' disables optimizations for delve)" GO_GCFLAGS
    BUILD --platform=linux/amd64 ./buildkitd+buildkitd --BUILDKIT_PROJECT="$BUILDKIT_PROJECT"
    COPY (+earthly-linux-amd64/earthly --GO_GCFLAGS="${GO_GCFLAGS}") ./
    SAVE ARTIFACT ./earthly AS LOCAL ./build/linux/amd64/earthly
    # The standalone agent, saved beside the CLI for anyone who wants one. The
    # CLI no longer needs it: `earth guestd ...` runs the agent out of the CLI
    # itself, which is the only arrangement a nested build can use - a step
    # copies in one binary and has nowhere to put a sibling.
    COPY (+native-engine/earth-guestd --GOOS=linux --GOARCH=amd64) ./
    SAVE ARTIFACT ./earth-guestd AS LOCAL ./build/linux/amd64/earth-guestd

# for-linux-arm64 builds earthly-buildkitd and the earthly CLI for the a linux arm64 system
# and saves the final CLI binary locally in the ./build/linux folder.
for-linux-arm64:
    FROM alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
    WORKDIR /earth
    ARG --description="Buildkit source to build against (local path such as ../buildkit or github.com/EarthBuild/buildkit:<git-ref>)" BUILDKIT_PROJECT
    ARG --description="Go compiler flags passed as -gcflags (e.g. 'all=-N -l' disables optimizations for delve)" GO_GCFLAGS
    BUILD --platform=linux/arm64 ./buildkitd+buildkitd --BUILDKIT_PROJECT="$BUILDKIT_PROJECT"
    COPY (+earthly-linux-arm64/earthly --GO_GCFLAGS="${GO_GCFLAGS}") ./
    SAVE ARTIFACT ./earthly AS LOCAL ./build/linux/arm64/earthly
    # The agent goes with it; see +for-linux.
    COPY (+native-engine/earth-guestd --GOOS=linux --GOARCH=arm64) ./
    SAVE ARTIFACT ./earth-guestd AS LOCAL ./build/linux/arm64/earth-guestd

# for-darwin builds earthly-buildkitd and the earthly CLI for the a darwin amd64 system
# and saves the final CLI binary locally in the ./build/darwin folder.
# For arm64 use +for-darwin-m1
for-darwin:
    FROM alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
    WORKDIR /earth
    ARG --description="Buildkit source to build against (local path such as ../buildkit or github.com/EarthBuild/buildkit:<git-ref>)" BUILDKIT_PROJECT
    ARG --description="Go compiler flags passed as -gcflags (e.g. 'all=-N -l' disables optimizations for delve)" GO_GCFLAGS
    BUILD --platform=linux/amd64 ./buildkitd+buildkitd --BUILDKIT_PROJECT="$BUILDKIT_PROJECT"
    COPY (+earthly-darwin-amd64/earthly --GO_GCFLAGS="${GO_GCFLAGS}") ./
    SAVE ARTIFACT ./earthly AS LOCAL ./build/darwin/amd64/earthly

# for-darwin-m1 builds earthly-buildkitd and the earthly CLI for the a darwin m1 system
# and saves the final CLI binary locally.
for-darwin-m1:
    FROM alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
    WORKDIR /earth
    ARG --description="Buildkit source to build against (local path such as ../buildkit or github.com/EarthBuild/buildkit:<git-ref>)" BUILDKIT_PROJECT
    ARG --description="Go compiler flags passed as -gcflags (e.g. 'all=-N -l' disables optimizations for delve)" GO_GCFLAGS
    BUILD --platform=linux/arm64 ./buildkitd+buildkitd --BUILDKIT_PROJECT="$BUILDKIT_PROJECT"
    COPY (+earthly-darwin-arm64/earthly --GO_GCFLAGS="${GO_GCFLAGS}") ./
    SAVE ARTIFACT ./earthly AS LOCAL ./build/darwin/arm64/earthly

# for-windows builds earthly-buildkitd and the earthly CLI for the a windows system
# and saves the final CLI binary locally in the ./build/windows folder.
for-windows:
    FROM alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
    WORKDIR /earth
    ARG --description="Go compiler flags passed as -gcflags (e.g. 'all=-N -l' disables optimizations for delve)" GO_GCFLAGS
    # BUILD --platform=linux/amd64 ./buildkitd+buildkitd
    COPY (+earthly-windows-amd64/earthly.exe --GO_GCFLAGS="${GO_GCFLAGS}") ./
    SAVE ARTIFACT ./earthly.exe AS LOCAL ./build/windows/amd64/earthly.exe

# all-buildkitd builds buildkitd for both linux amd64 and linux arm64
all-buildkitd:
    ARG --description="Buildkit source to build against (local path such as ../buildkit or github.com/EarthBuild/buildkit:<git-ref>)" BUILDKIT_PROJECT
    BUILD \
        --platform=linux/amd64 \
        --platform=linux/arm64 \
        ./buildkitd+buildkitd --BUILDKIT_PROJECT="$BUILDKIT_PROJECT"

# all builds all of the following:
# - Buildkitd for both linux amd64 and linux arm64
# - Earthly for all supported environments linux amd64 and linux arm64, Darwin amd64 and arm64, and Windos amd64
# - Earthly as a container image
# - Prerelease version of earthly as a container image
all:
    BUILD +all-buildkitd
    BUILD +all-binaries
    BUILD +earthly-docker
    BUILD +prerelease

# lint-all runs all linting checks against the earthbuild project.
lint-all:
    BUILD +lint
    BUILD +lint-scripts
    BUILD +lint-workflows

# mutate deletes each mechanism the engine's correctness rests on and checks
# that the suite notices.
#
# Not a merge gate: it runs the tests once per mutant, which is minutes rather
# than seconds. It is the thing to run when adding an invariant, and the thing
# to run before believing a green suite means anything - five tests in this
# engine asserted an outcome and were satisfied by any of its causes, and every
# one was found this way rather than by reading.
#
# On Linux, because half the catalogue is Linux-only and a sweep elsewhere
# reports those as `unrun` rather than as guarded. A mutation the platform
# compiled away looks exactly like one nothing tested.
mutate:
    FROM +code
    RUN --mount type=cache,target=/go/pkg/mod,sharing=shared,id=go-mod \
        --mount type=cache,target=/root/.cache/go-build,sharing=shared,id=go-build \
        cd /earth && go run ./tools/mutate

# lint-gating runs the linting checks that gate a merge.
#
# The Go linters are not among them, and deliberately: the configuration is
# maximal, the engine work carries a backlog against it, and a check that is
# expected to be red stops being read - which costs more than the findings do.
# They run in CI as their own step, reported and not gating, so the number stays
# visible while it comes down.
#
# Shell linting does gate. It passes, and folding a working gate into a broken
# one to excuse the broken one would lose more than it saves.
lint-gating:
    BUILD +lint-scripts

# test-no-qemu runs tests without qemu virtualization by passing in dockerhub authentication and
# using secure docker hub mirror configurations
test-no-qemu:
    BUILD --pass-args +test-misc
    BUILD --pass-args +test-no-qemu-group1
    BUILD --pass-args +test-no-qemu-group2
    BUILD --pass-args +test-no-qemu-group3
    BUILD --pass-args +test-no-qemu-group4
    BUILD --pass-args +test-no-qemu-group5
    BUILD --pass-args +test-no-qemu-group6
    BUILD --pass-args +test-no-qemu-group7
    BUILD --pass-args +test-no-qemu-group8
    BUILD --pass-args +test-no-qemu-group9
    BUILD --pass-args +test-no-qemu-group10
    BUILD --pass-args +test-no-qemu-group11
    BUILD --pass-args +test-no-qemu-group12
    BUILD --pass-args +test-no-qemu-slow

# test-misc runs misc (non earth-in-earth) tests
test-misc:
    BUILD +test-ast
    BUILD +earthbuild-script-no-stdout

test-ast:
    BUILD --pass-args ./internal/earthfile/tests+group1
    BUILD --pass-args ./internal/earthfile/tests+group2
    BUILD --pass-args ./internal/earthfile/tests+group3

# test-no-qemu-group1 runs the tests from ./tests+ga-no-qemu-group1
test-no-qemu-group1:
    BUILD --pass-args ./tests+ga-no-qemu-group1 \
        --GLOBAL_WAIT_END="$GLOBAL_WAIT_END"

# test-no-qemu-group2 runs the tests from ./tests+ga-no-qemu-group2
test-no-qemu-group2:
    BUILD --pass-args ./tests+ga-no-qemu-group2 \
        --GLOBAL_WAIT_END="$GLOBAL_WAIT_END"

# test-no-qemu-group3 runs the tests from ./tests+ga-no-qemu-group3
test-no-qemu-group3:
    BUILD --pass-args ./tests+ga-no-qemu-group3 \
        --GLOBAL_WAIT_END="$GLOBAL_WAIT_END"

# test-no-qemu-group4 runs the tests from ./tests+ga-no-qemu-group4
test-no-qemu-group4:
    BUILD --pass-args ./tests+ga-no-qemu-group4 \
        --GLOBAL_WAIT_END="$GLOBAL_WAIT_END"

# test-no-qemu-group5 runs the tests from ./tests+ga-no-qemu-group5
test-no-qemu-group5:
    BUILD --pass-args ./tests+ga-no-qemu-group5 \
        --GLOBAL_WAIT_END="$GLOBAL_WAIT_END"

# test-no-qemu-group6 runs the tests from ./tests+ga-no-qemu-group6
test-no-qemu-group6:
    BUILD --pass-args ./tests+ga-no-qemu-group6 \
        --GLOBAL_WAIT_END="$GLOBAL_WAIT_END"

# test-no-qemu-group7 runs the tests from ./tests+ga-no-qemu-group7
test-no-qemu-group7:
    BUILD --pass-args ./tests+ga-no-qemu-group7 \
        --GLOBAL_WAIT_END="$GLOBAL_WAIT_END"

# test-no-qemu-group8 runs the tests from ./tests+ga-no-qemu-group8
test-no-qemu-group8:
    BUILD --pass-args ./tests+ga-no-qemu-group8 \
        --GLOBAL_WAIT_END="$GLOBAL_WAIT_END"

# test-no-qemu-group9 runs the tests from ./tests+ga-no-qemu-group9
test-no-qemu-group9:
    BUILD --pass-args ./tests+ga-no-qemu-group9 \
        --GLOBAL_WAIT_END="$GLOBAL_WAIT_END"

# test-no-qemu-group10 runs the tests from ./tests+ga-no-qemu-group10
test-no-qemu-group10:
    BUILD --pass-args ./tests+ga-no-qemu-group10 \
        --GLOBAL_WAIT_END="$GLOBAL_WAIT_END"

# test-no-qemu-group11 runs the tests from ./tests+ga-no-qemu-group11
test-no-qemu-group11:
    BUILD --pass-args ./tests+ga-no-qemu-group11 \
        --GLOBAL_WAIT_END="$GLOBAL_WAIT_END"

# test-no-qemu-group12 runs the tests from ./tests+ga-no-qemu-group12
test-no-qemu-group12:
    BUILD --pass-args ./tests+ga-no-qemu-group12 \
        --GLOBAL_WAIT_END="$GLOBAL_WAIT_END"

# test-no-qemu-slow runs the tests from ./tests+ga-no-qemu-slow
test-no-qemu-slow:
    BUILD --pass-args ./tests+ga-no-qemu-slow \
        --GLOBAL_WAIT_END="$GLOBAL_WAIT_END"

# test-no-qemu-kind runs the tests from ./tests+ga-no-qemu-kind
test-no-qemu-kind:
    BUILD --pass-args ./tests+ga-no-qemu-kind \
        --GLOBAL_WAIT_END="$GLOBAL_WAIT_END"

# test-qemu runs the tests from ./tests+ga-qemu
test-qemu:
    ARG --description="Force the implicit global wait/end block (for tests incompatible with WAIT/END)" GLOBAL_WAIT_END="false"
    BUILD --pass-args ./tests+ga-qemu \
        --GLOBAL_WAIT_END="$GLOBAL_WAIT_END"

# test runs both no-qemu tests and qemu tests
test:
    BUILD --pass-args +test-no-qemu
    BUILD --pass-args +test-qemu

# smoke-test is used by circleci, and aims to be a medium-weight test which covers some WITH DOCKER and multi-platform tests
smoke-test:
    BUILD ./tests/with-docker-kind+alpine-kind
    BUILD ./tests/platform+test

# test runs examples, no-qemu, qemu, and experimental tests
test-all:
    BUILD +unit-test
    BUILD +unit-test-scripts
    BUILD +integration-test
    BUILD +fuzz-test
    BUILD +examples
    BUILD --pass-args +test-no-qemu
    BUILD --pass-args +test-qemu
    BUILD --pass-args ./tests+experimental

examples:
    BUILD +examples-1
    BUILD +examples-2
    BUILD +examples-3
    BUILD +examples-4
    BUILD +examples-5

examples-1:
    FROM alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
    ARG TARGETARCH
    BUILD ./examples/c+docker
    BUILD ./examples/cpp+docker
    IF [ "$TARGETARCH" = "amd64" ]
        # This only works on amd64 for now.
        BUILD ./examples/dotnet+docker
    END
    BUILD ./examples/elixir+docker
    BUILD ./examples/go+docker
    BUILD ./examples/multirepo+docker

examples-2:
    BUILD ./examples/readme/go1+all
    BUILD ./examples/readme/go2+build
    # TODO: This example is flaky for some reason.
    # BUILD ./examples/terraform+localstack
    BUILD ./examples/ruby+docker
    BUILD ./examples/ruby-on-rails+docker
    BUILD ./examples/scala+docker
    BUILD ./examples/clojure+docker
    BUILD ./examples/cobol+docker
    BUILD ./examples/rust+docker
    # Not ./examples/rust-layered: it is `VERSION --sync 0.8`, and `--sync` is a
    # native-engine construct the reference has no equivalent of - so this suite,
    # which is the reference building every example, cannot build it. It fails
    # with `unknown flag 'sync'` while resolving the build context, before a
    # single step runs. Built by the native suites instead.
    BUILD ./examples/multiplatform+all
    BUILD ./examples/multiplatform-cross-compile+build-all-platforms
    BUILD github.com/EarthBuild/hello-world:main+hello
    BUILD ./examples/cache-command/npm+docker
    BUILD ./examples/cache-command/mvn+docker
    # Nor ./examples/cache-helpers, for the same reason one line up: it is built
    # on `CACHE --helper` and `--portable-except`, neither of which the
    # reference knows. Sharing a cache mount between machines is the thing these
    # demonstrate and it is a native-engine capability, so the reference has
    # nothing to demonstrate it with.
    #
    # Named here rather than swept, because this list is explicit and a reader
    # asking "where did it go" should find the answer where it used to be.

examples-3:
    BUILD ./examples/python+docker
    BUILD ./examples/bazel+run
    BUILD ./examples/bazel+image
    BUILD ./examples/mkdocs+build
    BUILD ./examples/zig+docker

examples-4:
    BUILD ./examples/grpc+test

examples-5:
    BUILD ./examples/java+docker
    BUILD ./examples/js+docker
    BUILD ./examples/monorepo+all
    BUILD ./examples/react+docker
    BUILD ./examples/typescript-node+docker
    BUILD ./examples/cutoff-optimization+run
    BUILD ./examples/import+build
    BUILD ./examples/secrets+base
    BUILD ./examples/readme/proto+docker
    BUILD ./examples/integration-test+integration-test

# license copies the license file and saves it as an artifact
license:
    FROM alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
    WORKDIR /earth
    COPY LICENSE ./
    SAVE ARTIFACT LICENSE

# npm-update-all helps keep all node package-lock.json files up to date.
npm-update-all:
    FROM +node
    COPY . /code
    WORKDIR /code
    FOR nodepath IN \
            examples/cache-command/npm \
            examples/js \
            examples/react \
            examples/ruby-on-rails \
            examples/tutorial/js/part3 \
            examples/tutorial/js/part4 \
            examples/tutorial/js/part5/services/service-one \
            examples/tutorial/js/part6/api \
            examples/tutorial/js/part6/app \
            tests/remote-cache/test2
        RUN \
            --mount type=cache,target=/root/.npm,id=npm \
            cd $nodepath && npm update
        SAVE ARTIFACT --if-exists $nodepath/package-lock.json AS LOCAL $nodepath/package-lock.json
    END

# merge-main-to-docs merges the main branch into docs-0.8
merge-main-to-docs:
    FROM alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
    RUN apk add --no-cache github-cli ca-certificates
    RUN git config --global user.name "littleredcorvette" && \
        git config --global user.email "littleredcorvette@users.noreply.github.com" && \
        git config --global url."git@github.com:".insteadOf "https://github.com/"

    ARG TARGETARCH

    ARG --description="Git repository (owner/name) to operate on" git_repo="earthly/earthly"
    ARG --description="SSH clone URL of the git repository" git_url="git@github.com:$git_repo"
    # renovate: datasource=github-releases packageName=EarthBuild/lib
    ARG --description="EarthBuild/lib version providing the git DEEP_CLONE helper" earthbuild_lib_version=3.0.4
    ARG --description="Name of the SSH key secret used to clone the repository" SECRET_PATH=littleredcorvette-id_rsa
    DO --pass-args github.com/EarthBuild/lib/utils/git:$earthbuild_lib_version+DEEP_CLONE \
        --GIT_URL=$git_url --SECRET_PATH=$SECRET_PATH

    ARG --description="Docs branch to merge changes into" to_branch="docs-0.8"
    ARG --description="Source branch whose changes are merged into the docs branch" from_branch="main"

    LET temp_pr_branch="soon-to-be-$to_branch"
    RUN --push --secret GH_TOKEN=littleredcorvette-github-token --mount=type=secret,id=littleredcorvette-id_rsa,mode=0400,target=/root/.ssh/id_rsa \
        # 1. checkout the docs branch and merge changes from main
         git checkout $to_branch && git pull origin $to_branch &&\
         git merge $from_branch && \
        # 2. create a new temp branch to for a PR (can't push directly to protected branch)
        git checkout -b $temp_pr_branch && git push -f origin $temp_pr_branch && \
        # 3. create a new PR and wait till checks complete (if checks fail, close the PR)
        gh pr create --title "Temp PR to merge $from_branch to $to_branch" --draft -B $to_branch \
        --body "Opened by +merge-main-to-docs" --repo $git_repo && \
        sleep 15 && \
        ( \
            timeout --signal=SIGINT 300 \
            gh run watch $(gh run list --commit $(git rev-parse HEAD) -w "Check Docs for Broken Links" --json "databaseId" --jq '.[]|.databaseId') --exit-status || \
            (gh pr close $temp_pr_branch --delete-branch && exit 1) \
        ) && \
        # 4. try to push the branch now that the PR checks have passed
        git checkout $to_branch && (git push || (gh pr close $temp_pr_branch --delete-branch && exit 1))

# check-broken-links checks for broken links in our docs website
check-broken-links:
    FROM +node
    RUN \
        --mount type=cache,target=/root/.npm,id=npm \
        npm install -g broken-link-checker
    WORKDIR /report
    ARG --description="Docs site URL to check for broken links" ADDRESS=https://docs.earthly.dev
    ARG --description="Print verbose broken-link checker output (true or false)" VERBOSE=false
    LET REPORT_FILE_NAME=report.txt
    LET BLC_COMMAND="blc $ADDRESS -rog --exclude https://twitter.com/EarthlyTech --exclude http://localhost:8080/"
    IF [ $VERBOSE = "true" ]
        RUN --no-cache $BLC_COMMAND |tee $REPORT_FILE_NAME
    ELSE
        RUN --no-cache $BLC_COMMAND &> $REPORT_FILE_NAME || true
    END
    LET RESULT=$(grep -qE '^├─BROKEN─' $REPORT_FILE_NAME; echo $?)
    LET NOCOLOR='\033[0m'
    LET RED='\033[0;31m'
    LET GREEN='\033[0;32m'
    IF [ $RESULT = "0" ]
        RUN --no-cache echo -e "${RED}Final Broken Links Report:${NOCOLOR}"
        RUN --no-cache grep --color=always -E '^(Getting links from|├─BROKEN─|Finished!|Elapsed)' $REPORT_FILE_NAME
        RUN exit 1
    ELSE
        RUN --no-cache echo -e "${GREEN}No Broken Links were found${NOCOLOR}"
    END

# open-pr-for-fork creates a new PR based on the given pr_number
open-pr-for-fork:
    FROM alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
    RUN apk add --no-cache github-cli ca-certificates curl
    RUN git config --global user.name "littleredcorvette" && \
        git config --global user.email "littleredcorvette@users.noreply.github.com" && \
        git config --global url."git@github.com:".insteadOf "https://github.com/"

    ARG TARGETARCH

    # renovate: datasource=github-releases packageName=EarthBuild/lib
    ARG --description="EarthBuild/lib version providing the git DEEP_CLONE helper" earthbuild_lib_version=3.0.4
    ARG --description="Name of the SSH key secret used to clone the repository" SECRET_PATH=littleredcorvette-id_rsa
    ARG --description="Git repository (owner/name) to operate on" git_repo="earthly/earthly"
    LET git_url="git@github.com:$git_repo"
    DO --pass-args github.com/EarthBuild/lib/utils/git:$earthbuild_lib_version+DEEP_CLONE \
        --GIT_URL=$git_url --SECRET_PATH=$SECRET_PATH

    ARG --description="Pull request number to test" --required pr_number
    RUN --no-cache --mount=type=secret,id=$SECRET_PATH,mode=0400,target=/root/.ssh/id_rsa \
        --secret GH_TOKEN=littleredcorvette-github-token \
        gh pr checkout $pr_number --branch "test-pr-$pr_number" --repo $git_repo && \
        echo "checked out $(git rev-parse HEAD)" && \
        git merge origin/main && \
        git commit --allow-empty -m "please run the test" && \
        git push -f origin HEAD
    RUN --no-cache --secret GH_TOKEN=littleredcorvette-github-token echo $(gh pr list -H test-pr-$pr_number -B main --json number --jq '.[]|.number'|| "") > /tmp/result
    LET test_pr=$(cat /tmp/result)
    IF [[ -z $test_pr ]]
        RUN --no-cache --secret GH_TOKEN=littleredcorvette-github-token \
            gh pr create --title "Run tests for PR $pr_number" --draft \
            --body "Running tests for https://github.com/$git_repo/pull/$pr_number" --repo $git_repo
    ELSE
        RUN --no-cache echo A matching test PR for PR $pr_number already exists: https://github.com/$git_repo/pull/$test_pr
    END

check-broken-links-pr:
    FROM alpine:3.24.4@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
    WORKDIR /tmp
    RUN apk add --no-cache ca-certificates git github-cli
    ARG --description="Branch whose PR checks provide the GitBook preview URL" BRANCH
    ARG EARTHLY_GIT_BRANCH
    LET branch=$BRANCH
    IF [ -z $branch ]
        SET branch=$EARTHLY_GIT_BRANCH
    END
    RUN --secret GH_TOKEN=littleredcorvette-github-token gh pr checks $branch --repo earthly/earthly | grep GitBook|awk '{print $5}' > url
    ARG --description="Print verbose broken-link checker output (true or false)" VERBOSE
    BUILD --pass-args +check-broken-links --ADDRESS=$(cat url)
