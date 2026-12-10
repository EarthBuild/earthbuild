VERSION 0.8

ARG --description="Container registry organization that publishes images (default: earthbuild)" CR_ORG="earthbuild"
ARG --description="Container registry repository that publishes images (default: earthbuild)" CR_REPO="earthbuild"
ARG --description="Container registry host used as the base for image names (default: ghcr.io)" REGISTRY_BASE="ghcr.io"

ARG --description="Fully qualified image prefix (registry/org/repo) for published images (defaults to REGISTRY_BASE/CR_ORG/CR_REPO)" --global IMAGE_REGISTRY=$REGISTRY_BASE/$CR_ORG/$CR_REPO

go:
    FROM golang:1.27.4-alpine3.24
    RUN apk add --no-cache git
    WORKDIR /earth

node:
    FROM node:26.13.1-alpine3.24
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
        docker2earth dockertar domain earthfile2llb features internal logbus logstream regproxy states slog util variables ./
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
    ARG --description="Buildkit branch used to resolve the commit SHA when none is given (default: main)" BUILDKIT_GIT_BRANCH=main
    ARG --description="GitHub organization hosting the buildkit fork (default: EarthBuild)" BUILDKIT_GIT_ORG=EarthBuild
    ARG --description="GitHub repository name of the buildkit fork (default: buildkit)" BUILDKIT_GIT_REPO=buildkit
    COPY (./buildkitd+buildkit-sha/buildkit_sha --BUILDKIT_GIT_ORG="$BUILDKIT_GIT_ORG" --BUILDKIT_GIT_SHA="$BUILDKIT_GIT_SHA" --BUILDKIT_GIT_BRANCH="$BUILDKIT_GIT_BRANCH") buildkit_sha
    BUILD  ./buildkitd+update-buildkit-earthfile --BUILDKIT_GIT_ORG="$BUILDKIT_GIT_ORG" --BUILDKIT_GIT_SHA="$(cat buildkit_sha)" --BUILDKIT_GIT_REPO="$BUILDKIT_GIT_REPO"
    RUN --no-cache go mod edit -replace "github.com/moby/buildkit=github.com/$BUILDKIT_GIT_ORG/$BUILDKIT_GIT_REPO@$(cat buildkit_sha)"
    RUN --no-cache go mod tidy
    SAVE ARTIFACT go.mod AS LOCAL go.mod
    SAVE ARTIFACT go.sum AS LOCAL go.sum

lint-scripts-base:
    FROM alpine:3.24.4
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
    FROM ghcr.io/zizmorcore/zizmor:1.33.1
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
    FROM earthbuild/dind:alpine-3.24-docker-29.9.2-r0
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
    FOR mod_path IN $(find . -name go.mod -print0 | xargs -0 dirname)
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

# lint runs basic go linters against the earthbuild project.
lint:
    FROM +lint-deps
    FOR mod_path IN $(find . -name go.mod -print0 | xargs -0 dirname)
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
    ARG --description="Newline-separated paths to format with golangci-lint fmt (default: .)" files="."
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
    ENV govulncheck_version=1.10.0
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
    ARG --description="Vale version used for markdown spellcheck (default: 3.30.0)" vale_version=3.30.0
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

    ARG --description="Go package pattern to test (submodules must be listed explicitly) (default: ./...)" pkgname=./...

    RUN \
        --mount type=cache,target=/go/pkg/mod,sharing=shared,id=go-mod \
        --mount type=cache,target=/root/.cache/go-build,sharing=shared,id=go-build \
        testarg=""; \
        if [ -n "$testname" ]; then testarg="-run $testname"; fi; \
        go test -timeout 5m -json $testarg $pkgname | ./testparser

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

    ARG --description="Go package pattern to test (submodules must be listed explicitly) (default: ./...)" pkgname=./...

    ARG --description="Docker Hub registry mirror host to pull base images through" DOCKERHUB_MIRROR
    ARG --description="Mark the Docker Hub mirror as an insecure registry (default: false)" DOCKERHUB_MIRROR_INSECURE=false
    ARG --description="Reach the Docker Hub mirror over plain HTTP (also marks it insecure) (default: false)" DOCKERHUB_MIRROR_HTTP=false
    ARG --description="Log in to the Docker Hub mirror using DOCKERHUB_MIRROR_USER and DOCKERHUB_MIRROR_PASS secrets (default: false)" DOCKERHUB_MIRROR_AUTH=false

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
    ARG --description="Go target architecture (defaults to TARGETARCH)" GOARCH=$TARGETARCH
    ARG --description="Extra flags appended to the Go linker (-ldflags) (default: empty)" GO_EXTRA_LDFLAGS=""
    ARG EARTHLY_TARGET_TAG
    ARG --description="Version string baked into the binary (defaults to the target tag)" VERSION=$EARTHLY_TARGET_TAG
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

# earthly builds the EarthBuild CLI and docker image.
earthly:
    FROM +code
    ENV CGO_ENABLED=0
    ARG TARGETOS
    ARG TARGETARCH
    ARG --description="Go target operating system (defaults to TARGETOS)" GOOS=$TARGETOS
    ARG --description="Go target architecture (defaults to TARGETARCH)" GOARCH=$TARGETARCH
    ARG --description="Go ARM64 microarchitecture level (GOARM64) (default: v8.0)" GOARM64=v8.0
    ARG --description="Go AMD64 microarchitecture level (GOAMD64) (default: v2)" GOAMD64=v2
    ARG --description="Extra flags appended to the Go linker (-ldflags) (default: empty)" GO_EXTRA_LDFLAGS=""
    ARG --description="Go compiler flags passed as -gcflags (e.g. 'all=-N -l' disables optimizations for delve)" GO_GCFLAGS
    ARG --description="Name of the built executable file (default: earthly)" EXECUTABLE_NAME="earthly"
    ARG --description="Installation name for the config directory and buildkitd container (default: earth-dev)" DEFAULT_INSTALLATION_NAME="earth-dev"
    ARG EARTHLY_TARGET_TAG_DOCKER
    ARG --description="Version string baked into the binaries (defaults to dev-<tag>)" VERSION="dev-$EARTHLY_TARGET_TAG_DOCKER"
    ARG EARTH_GIT_HASH
    # TODO: this works for CI but the final value should probably come from dockerhub
    ARG --description="Default buildkitd image (must be fully qualified for alternative frontend support)" DEFAULT_BUILDKITD_IMAGE=$IMAGE_REGISTRY:buildkitd-$VERSION
    ARG --description="Go build tags enabling BuildKit Dockerfile features (default: dfrunmount dfrunsecurity dfsecrets dfssh dfrunnetwork dfheredoc forceposix)" BUILD_TAGS=dfrunmount dfrunsecurity dfsecrets dfssh dfrunnetwork dfheredoc forceposix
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

# earthly-linux-amd64 builds the earthly artifact  for linux amd64
earthly-linux-amd64:
    FROM alpine:3.24.4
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
    ARG --description="Version string baked into the binaries (defaults to dev-<tag>)" VERSION="dev-$EARTHLY_TARGET_TAG_DOCKER"
    ARG --description="Installation name for the config directory and buildkitd container (default: earth-dev)" DEFAULT_INSTALLATION_NAME="earth-dev"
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
    FROM alpine:3.24.4
    WORKDIR /earth
    ARG --description="Go compiler flags passed as -gcflags (e.g. 'all=-N -l' disables optimizations for delve)" GO_GCFLAGS
    # See earthly-linux-amd64 for why these are declared and forwarded explicitly.
    ARG EARTHLY_TARGET_TAG_DOCKER
    ARG --description="Version string baked into the binaries (defaults to dev-<tag>)" VERSION="dev-$EARTHLY_TARGET_TAG_DOCKER"
    ARG --description="Installation name for the config directory and buildkitd container (default: earth-dev)" DEFAULT_INSTALLATION_NAME="earth-dev"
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
    FROM alpine:3.24.4
    WORKDIR /earth
    ARG --description="Go compiler flags passed as -gcflags (e.g. 'all=-N -l' disables optimizations for delve)" GO_GCFLAGS
    # See earthly-linux-amd64 for why these are declared and forwarded explicitly.
    ARG EARTHLY_TARGET_TAG_DOCKER
    ARG --description="Version string baked into the binaries (defaults to dev-<tag>)" VERSION="dev-$EARTHLY_TARGET_TAG_DOCKER"
    ARG --description="Installation name for the config directory and buildkitd container (default: earth-dev)" DEFAULT_INSTALLATION_NAME="earth-dev"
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
    FROM alpine:3.24.4
    WORKDIR /earth
    ARG --description="Go compiler flags passed as -gcflags (e.g. 'all=-N -l' disables optimizations for delve)" GO_GCFLAGS
    # See earthly-linux-amd64 for why these are declared and forwarded explicitly.
    ARG EARTHLY_TARGET_TAG_DOCKER
    ARG --description="Version string baked into the binaries (defaults to dev-<tag>)" VERSION="dev-$EARTHLY_TARGET_TAG_DOCKER"
    ARG --description="Installation name for the config directory and buildkitd container (default: earth-dev)" DEFAULT_INSTALLATION_NAME="earth-dev"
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
    FROM alpine:3.24.4
    WORKDIR /earth
    ARG --description="Go compiler flags passed as -gcflags (e.g. 'all=-N -l' disables optimizations for delve)" GO_GCFLAGS
    # See earthly-linux-amd64 for why these are declared and forwarded explicitly.
    ARG EARTHLY_TARGET_TAG_DOCKER
    ARG --description="Version string baked into the binaries (defaults to dev-<tag>)" VERSION="dev-$EARTHLY_TARGET_TAG_DOCKER"
    ARG --description="Installation name for the config directory and buildkitd container (default: earth-dev)" DEFAULT_INSTALLATION_NAME="earth-dev"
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
    FROM alpine:3.24.4
    WORKDIR /earth
    # Release metadata, forwarded to every per-platform target so that callers
    # such as release+signed-release can set it once here and have it baked into
    # all binaries. See earthly-linux-amd64 for details.
    ARG EARTHLY_TARGET_TAG_DOCKER
    ARG --description="Version string baked into the binaries (defaults to dev-<tag>)" VERSION="dev-$EARTHLY_TARGET_TAG_DOCKER"
    ARG --description="Installation name for the config directory and buildkitd container (default: earth-dev)" DEFAULT_INSTALLATION_NAME="earth-dev"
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
    ARG --description="Image tag to publish (defaults to dev-<tag>)" TAG="dev-$EARTHLY_TARGET_TAG_DOCKER"
    ARG --description="Buildkit source to build against (local path such as ../buildkit or github.com/EarthBuild/buildkit:<git-ref>)" BUILDKIT_PROJECT
    ARG --description="Also tag and push the image as latest (default: false)" PUSH_LATEST_TAG="false"
    ARG --description="Also tag and push the image as a prerelease (default: false)" PUSH_PRERELEASE_TAG="false"
    # Release metadata baked into the embedded CLI. These mirror the dev
    # defaults of +earthly and must be forwarded explicitly (see
    # earthly-linux-amd64 for details). Release builds override them via
    # release+release-dockerhub so the CLI inside the published image points at
    # the buildkitd image the release actually publishes, keeping it in sync
    # with the released binaries (+all-binaries).
    ARG --description="Version string baked into the image (defaults to TAG)" VERSION="$TAG"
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
    ARG --description="Installation name for the config directory and buildkitd container (default: earth)" DEFAULT_INSTALLATION_NAME="earth"
    # RELEASE_VERSION keeps the embedded buildkitd's reported version in sync
    # with the CLI version, and makes this the same buildkitd build as
    # release+perform-release-buildkitd-dockerhub pushes.
    FROM ./buildkitd+buildkitd --BUILDKIT_PROJECT="$BUILDKIT_PROJECT" --TAG="$TAG" --RELEASE_VERSION="$VERSION"
    RUN apk add --no-cache docker-cli libcap-ng-utils git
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
    ARG --description="Mark the Docker Hub mirror as an insecure registry (default: false)" DOCKERHUB_MIRROR_INSECURE=false
    ARG --description="Reach the Docker Hub mirror over plain HTTP (also marks it insecure) (default: false)" DOCKERHUB_MIRROR_HTTP=false
    ARG --description="Log in to the Docker Hub mirror using DOCKERHUB_MIRROR_USER and DOCKERHUB_MIRROR_PASS secrets (default: false)" DOCKERHUB_MIRROR_AUTH=false

    ARG --description="Log in to Docker Hub and pull from it instead of a mirror (default: false)" DOCKERHUB_AUTH=false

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
    FROM alpine:3.24.4
    ARG --description="Buildkit source to build against (local path such as ../buildkit or github.com/EarthBuild/buildkit:<git-ref>)" BUILDKIT_PROJECT
    BUILD \
        --platform=linux/amd64 \
        --platform=linux/arm64 \
        ./buildkitd+buildkitd --TAG=prerelease  --BUILDKIT_PROJECT="$BUILDKIT_PROJECT"
    COPY (+all-binaries/* --VERSION=prerelease --DEFAULT_INSTALLATION_NAME=earthly) /
    SAVE IMAGE --push $IMAGE_REGISTRY:earthlybinaries-prerelease

# prerelease-script copies the earth script and saves it as an artifact
prerelease-script:
    FROM alpine:3.24.4
    COPY ./earth ./
    # This script is useful in other repos too.
    SAVE ARTIFACT ./earth

# ci-release builds earthly for linux/amd64 in a container and pushes wtth the tag
# EARTH_GIT_HASH-TAG_SUFFIX Where TAG_SUFFIX must be provided
ci-release:
    FROM alpine:3.24.4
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
    FROM alpine:3.24.4
    WORKDIR /earth
    ARG --description="Buildkit source to build against (local path such as ../buildkit or github.com/EarthBuild/buildkit:<git-ref>)" BUILDKIT_PROJECT
    ARG --description="Go compiler flags passed as -gcflags (e.g. 'all=-N -l' disables optimizations for delve)" GO_GCFLAGS
    BUILD ./buildkitd+buildkitd --BUILDKIT_PROJECT="$BUILDKIT_PROJECT"
    COPY (+earthly/earthly --GO_GCFLAGS="${GO_GCFLAGS}") ./
    SAVE ARTIFACT ./earthly AS LOCAL ./build/own/earthly

# for-linux builds earthly-buildkitd and the earthly CLI for the a linux amd64 system
# and saves the final CLI binary locally in the ./build/linux folder.
for-linux:
    FROM alpine:3.24.4
    WORKDIR /earth
    ARG --description="Buildkit source to build against (local path such as ../buildkit or github.com/EarthBuild/buildkit:<git-ref>)" BUILDKIT_PROJECT
    ARG --description="Go compiler flags passed as -gcflags (e.g. 'all=-N -l' disables optimizations for delve)" GO_GCFLAGS
    BUILD --platform=linux/amd64 ./buildkitd+buildkitd --BUILDKIT_PROJECT="$BUILDKIT_PROJECT"
    COPY (+earthly-linux-amd64/earthly --GO_GCFLAGS="${GO_GCFLAGS}") ./
    SAVE ARTIFACT ./earthly AS LOCAL ./build/linux/amd64/earthly

# for-linux-arm64 builds earthly-buildkitd and the earthly CLI for the a linux arm64 system
# and saves the final CLI binary locally in the ./build/linux folder.
for-linux-arm64:
    FROM alpine:3.24.4
    WORKDIR /earth
    ARG --description="Buildkit source to build against (local path such as ../buildkit or github.com/EarthBuild/buildkit:<git-ref>)" BUILDKIT_PROJECT
    ARG --description="Go compiler flags passed as -gcflags (e.g. 'all=-N -l' disables optimizations for delve)" GO_GCFLAGS
    BUILD --platform=linux/arm64 ./buildkitd+buildkitd --BUILDKIT_PROJECT="$BUILDKIT_PROJECT"
    COPY (+earthly-linux-arm64/earthly --GO_GCFLAGS="${GO_GCFLAGS}") ./
    SAVE ARTIFACT ./earthly AS LOCAL ./build/linux/arm64/earthly

# for-darwin builds earthly-buildkitd and the earthly CLI for the a darwin amd64 system
# and saves the final CLI binary locally in the ./build/darwin folder.
# For arm64 use +for-darwin-m1
for-darwin:
    FROM alpine:3.24.4
    WORKDIR /earth
    ARG --description="Buildkit source to build against (local path such as ../buildkit or github.com/EarthBuild/buildkit:<git-ref>)" BUILDKIT_PROJECT
    ARG --description="Go compiler flags passed as -gcflags (e.g. 'all=-N -l' disables optimizations for delve)" GO_GCFLAGS
    BUILD --platform=linux/amd64 ./buildkitd+buildkitd --BUILDKIT_PROJECT="$BUILDKIT_PROJECT"
    COPY (+earthly-darwin-amd64/earthly --GO_GCFLAGS="${GO_GCFLAGS}") ./
    SAVE ARTIFACT ./earthly AS LOCAL ./build/darwin/amd64/earthly

# for-darwin-m1 builds earthly-buildkitd and the earthly CLI for the a darwin m1 system
# and saves the final CLI binary locally.
for-darwin-m1:
    FROM alpine:3.24.4
    WORKDIR /earth
    ARG --description="Buildkit source to build against (local path such as ../buildkit or github.com/EarthBuild/buildkit:<git-ref>)" BUILDKIT_PROJECT
    ARG --description="Go compiler flags passed as -gcflags (e.g. 'all=-N -l' disables optimizations for delve)" GO_GCFLAGS
    BUILD --platform=linux/arm64 ./buildkitd+buildkitd --BUILDKIT_PROJECT="$BUILDKIT_PROJECT"
    COPY (+earthly-darwin-arm64/earthly --GO_GCFLAGS="${GO_GCFLAGS}") ./
    SAVE ARTIFACT ./earthly AS LOCAL ./build/darwin/arm64/earthly

# for-windows builds earthly-buildkitd and the earthly CLI for the a windows system
# and saves the final CLI binary locally in the ./build/windows folder.
for-windows:
    FROM alpine:3.24.4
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
    ARG --description="Force the implicit global wait/end block (for tests incompatible with WAIT/END) (default: false)" GLOBAL_WAIT_END="false"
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
    FROM alpine:3.24.4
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
    BUILD ./examples/multiplatform+all
    BUILD ./examples/multiplatform-cross-compile+build-all-platforms
    BUILD github.com/EarthBuild/hello-world:main+hello
    BUILD ./examples/cache-command/npm+docker
    BUILD ./examples/cache-command/mvn+docker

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
    FROM alpine:3.24.4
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
    FROM alpine:3.24.4
    RUN apk add --no-cache github-cli ca-certificates
    RUN git config --global user.name "littleredcorvette" && \
        git config --global user.email "littleredcorvette@users.noreply.github.com" && \
        git config --global url."git@github.com:".insteadOf "https://github.com/"

    ARG TARGETARCH

    ARG --description="Git repository (owner/name) to operate on (default: earthly/earthly)" git_repo="earthly/earthly"
    ARG --description="SSH clone URL of the git repository" git_url="git@github.com:$git_repo"
    # renovate: datasource=github-releases packageName=EarthBuild/lib
    ARG --description="EarthBuild/lib version providing the git DEEP_CLONE helper (default: 3.0.4)" earthbuild_lib_version=3.0.4
    ARG --description="Name of the SSH key secret used to clone the repository (default: littleredcorvette-id_rsa)" SECRET_PATH=littleredcorvette-id_rsa
    DO --pass-args github.com/EarthBuild/lib/utils/git:$earthbuild_lib_version+DEEP_CLONE \
        --GIT_URL=$git_url --SECRET_PATH=$SECRET_PATH

    ARG --description="Docs branch to merge changes into (default: docs-0.8)" to_branch="docs-0.8"
    ARG --description="Source branch whose changes are merged into the docs branch (default: main)" from_branch="main"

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
    ARG --description="Docs site URL to check for broken links (default: https://docs.earthly.dev)" ADDRESS=https://docs.earthly.dev
    ARG --description="Print verbose broken-link checker output (true or false) (default: false)" VERBOSE=false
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
    FROM alpine:3.24.4
    RUN apk add --no-cache github-cli ca-certificates curl
    RUN git config --global user.name "littleredcorvette" && \
        git config --global user.email "littleredcorvette@users.noreply.github.com" && \
        git config --global url."git@github.com:".insteadOf "https://github.com/"

    ARG TARGETARCH

    # renovate: datasource=github-releases packageName=EarthBuild/lib
    ARG --description="EarthBuild/lib version providing the git DEEP_CLONE helper (default: 3.0.4)" earthbuild_lib_version=3.0.4
    ARG --description="Name of the SSH key secret used to clone the repository (default: littleredcorvette-id_rsa)" SECRET_PATH=littleredcorvette-id_rsa
    ARG --description="Git repository (owner/name) to operate on (default: earthly/earthly)" git_repo="earthly/earthly"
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
    FROM alpine:3.24.4
    WORKDIR /tmp
    RUN apk add --no-cache ca-certificates git github-cli
    ARG --description="Branch whose PR checks provide the GitBook preview URL (defaults to the current branch)" BRANCH
    ARG EARTHLY_GIT_BRANCH
    LET branch=$BRANCH
    IF [ -z $branch ]
        SET branch=$EARTHLY_GIT_BRANCH
    END
    RUN --secret GH_TOKEN=littleredcorvette-github-token gh pr checks $branch --repo earthly/earthly | grep GitBook|awk '{print $5}' > url
    ARG --description="Print verbose broken-link checker output (true or false)" VERBOSE
    BUILD --pass-args +check-broken-links --ADDRESS=$(cat url)
