# EarthBuild

## [This is a community fork of Earthly!](https://github.com/earthly/earthly/issues/4313#issuecomment-2975691386)

This community fork is endorsed and supported by [earthly](https://github.com/earthly).
We're actively working on migrating things like the website and [the CI](https://github.com/earthly/earthly/pull/1) to community versions.

**Contributions welcome!**

If you're interested in understanding why the community fork is happening, [this issue has a relevant discussion](https://github.com/earthly/earthly/issues/4313).

----------------------------------

<div align="center">
  <a href="https://www.earthbuild.dev"><img src="img/logo-earthbuild.svg" alt="EarthBuild" width="320" /></a>

*It's like Docker for builds*

</div>

[![CI](https://github.com/EarthBuild/earthbuild/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/EarthBuild/earthbuild/actions/workflows/ci.yml?query=branch%3Amain)
[![Staging Release](https://github.com/EarthBuild/earthbuild/actions/workflows/ci-staging-deploy.yml/badge.svg?branch=main)](https://github.com/EarthBuild/earthbuild/actions/workflows/ci-staging-deploy.yml?query=branch%3Amain)
[![Examples (Staging)](https://github.com/EarthBuild/examples/actions/workflows/nightly-staging.yml/badge.svg?branch=main)](https://github.com/EarthBuild/examples/actions/workflows/nightly-staging.yml?query=branch%3Amain)
[![Join the chat on Slack](https://img.shields.io/badge/slack-join%20chat-red.svg)](https://earthly.dev/slack)
[![Docs](https://img.shields.io/badge/docs-earthbuild.dev-blue)](https://docs.earthbuild.dev)
[![Website](https://img.shields.io/badge/website-earthbuild.dev-blue)](https://www.earthbuild.dev)
[![Install EarthBuild](https://img.shields.io/github/v/release/earthbuild/earthbuild.svg?label=install&color=1f626c)](https://earthbuild.dev/install/)
[![Docker Hub](https://img.shields.io/badge/docker%20hub-earthbuild-blue)](https://hub.docker.com/u/earthbuild)
[![License MPL-2](https://img.shields.io/badge/license-MPL-blue.svg)](./LICENSE)

[![Open in GitHub Codespaces](https://github.com/codespaces/badge.svg)](https://github.com/codespaces/new?hide_repo_select=true&ref=main&repo=246903803)

**🔁 Repeatable Builds** - *Write builds once, and run them anywhere – on your laptop, remote, and in any CI.*

**❤️ Super Simple** - *Instantly recognizable syntax – like Dockerfile and Makefile had a baby.*

**🛠 Compatible with Every Language, Framework, and Build Tool** - *If it runs on Linux, it runs on EarthBuild.*

**🏘 Great for Monorepos and Polyrepos** - *Organize your build logic however makes the most sense for your project.*

**💨 Fast Builds** - *Build caching and parallel execution makes builds fast automatically.*

**♻️ Reuse, Don't Repeat** - *Never write the same code in multiple builds again.*

----------------------------------

🌎 [EarthBuild](https://www.earthbuild.dev/) is a versatile, approachable CI/CD framework that runs every pipeline inside containers, giving you repeatable builds that you write once and run anywhere. It has a super simple, instantly recognizable syntax that is easy to write and understand – like Dockerfile and Makefile had a baby. And it leverages and augments popular build tools instead of replacing them, so you don't have to rewrite all your builds no matter what languages you use.

<div align="center"><a href="https://earthbuild.dev/install/"><img width="260" src="docs/img/get-earthbuild-button.svg" alt="Get EarthBuild" title="Get EarthBuild" /></a></div>

----------------------------------

## Table of Contents

- [Why use EarthBuild?](#why-use-earthbuild)
- [Where Does EarthBuild Fit?](#where-does-earthbuild-fit)
- [How Does It Work?](#how-does-it-work)
- [Installation](#installation)
- [Quick Start](#quick-start)
- [Features](#features)
- [FAQ](#faq)
- [Contributing](#contributing)
- [Licensing](#licensing)

## Why Use EarthBuild?

### 🔁 Repeatable Builds

EarthBuild runs all builds in containers, making them self-contained, isolated, repeatable, and portable. This allows for faster iteration on build scripts and easier debugging when something goes wrong – no more `git commit -m "try again"`. When you write a build, you know it will execute correctly no matter where it runs – your laptop, a colleague's laptop, or any CI. You don't have to configure language-specific tooling, install additional dependencies, or complicate your build scripts to ensure they are compatible with different OSs. EarthBuild gives you consistent, repeatable builds regardless of where they run.

### ❤️ Super Simple

EarthBuild's syntax is easy to write and understand. Most engineers can read an Earthfile instantly, without prior knowledge of EarthBuild. We combined some of the best ideas from Dockerfiles and Makefiles into one specification – like Dockerfile and Makefile had a baby.

### 🛠 Compatible with Every Language, Framework, and Build Tool

EarthBuild works with the compilers and build tools you use. If it runs on Linux, it runs on EarthBuild. And you don't have to rewrite your existing builds or replace your `package.json`, `go.mod`, `build.gradle`, or `Cargo.toml` files. You can use EarthBuild as a wrapper around your existing tooling and still get EarthBuild's repeatable builds, parallel execution, and build caching.

### 🏘 Great for Monorepos and Polyrepos

EarthBuild is great for both monorepos and polyrepos. You can split your build logic across multiple Earthfiles, placing some deeper inside the directory structure or even in other repositories. Referencing targets from other Earthfiles is easy regardless of where they are stored. So you can organize your build logic however makes the most sense for your project.

### 💨 Fast Builds

EarthBuild automatically executes build targets in parallel and makes maximum use of cache. This makes builds fast. EarthBuild also has powerful shared caching capabilities that speed up builds frequently run across a team or in sandboxed environments, such as remote BuildKits, GitHub Actions, or your CI.

If your build has multiple steps, EarthBuild will:

1. Build a directed acyclic graph (DAG).
2. Isolate execution of each step.
3. Run independent steps in parallel.
4. Cache results for future use.

### ♻️ Reuse, Don't Repeat

Never have to write the same code in multiple builds again. With EarthBuild, you can reuse targets, artifacts, and images across multiple Earthfiles, even ones in other repositories, in a single line. EarthBuild is cache-aware, based on the individual hashes of each file, and has shared caching capabilities. So you can create a vast and efficient build hierarchy that only executes the minimum required steps.

## Where Does EarthBuild Fit?

<div align="center"><img src="docs/img/integration-diagram.svg" alt="EarthBuild fits between language-specific tooling and the CI" width="700px" /></div>

EarthBuild is meant to be used both on your development machine and in CI. It runs on top of your CI/CD platform (such as [Jenkins](https://docs.earthbuild.dev/ci-integration/vendor-specific-guides/jenkins), [Circle CI](https://docs.earthbuild.dev/ci-integration/guides/circle-integration), [GitHub Actions](https://docs.earthbuild.dev/ci-integration/guides/gh-actions-integration), and [GitLab CI/CD](https://docs.earthbuild.dev/ci-integration/vendor-specific-guides/gitlab-integration)). EarthBuild provides the benefits of a modern build automation system wherever it runs – such as caching and parallelism. It is a glue layer between language-specific build tooling (like maven, gradle, npm, pip, go build) and CI, working like a wrapper around your build tooling and build logic that isolates build execution from the environments they run in.

## How Does It Work?

In short: **containers**, **layer caching**, and **complex build graphs**!

EarthBuild executes builds in containers, where execution is isolated. The dependencies of the build are explicitly specified in the build definition, thus making the build self-sufficient.

We use a target-based system to help users break up complex builds into reusable parts. Nothing is shared between targets other than clearly declared dependencies. Nothing shared means no unexpected race conditions. In fact, the build is executed in parallel whenever possible, without any need for the user to take care of any locking or unexpected environment interactions.

> **ℹ️ Note**
> Earthfiles might seem very similar to Dockerfile multi-stage builds. In fact, the [same technology](https://github.com/moby/buildkit) is used underneath. However, a key difference is that EarthBuild is designed to be a general-purpose build system, not just a Docker image specification. Read more about [how EarthBuild is different from Dockerfiles](#how-is-earthbuild-different-from-dockerfiles).

## Installation

See [installation instructions](https://earthbuild.dev/install/).

To build from source, check the [contributing page](./CONTRIBUTING.md).

## Quick Start

Here are some resources to get you started with EarthBuild

- 🏁 [Getting started guide](https://docs.earthbuild.dev/basics)
- 👀 [Examples](https://github.com/EarthBuild/examples)
- [Go](https://github.com/EarthBuild/examples/tree/main/go)
- [JavaScript](https://github.com/EarthBuild/examples/tree/main/js)
- [Python](https://github.com/EarthBuild/examples/tree/main/python)
- [Java](https://github.com/EarthBuild/examples/tree/main/java)
- [Rust](https://github.com/EarthBuild/examples/tree/main/rust)
- [TypeScript (Node)](https://github.com/EarthBuild/examples/tree/main/typescript-node)
- [C++](https://github.com/EarthBuild/examples/tree/main/cpp)
- [C](https://github.com/EarthBuild/examples/tree/main/c)
- [dotnet (C#)](https://github.com/EarthBuild/examples/tree/main/dotnet)
- [Ruby](https://github.com/EarthBuild/examples/tree/main/ruby)
- [Scala](https://github.com/EarthBuild/examples/tree/main/scala)
- [Elixir](https://github.com/EarthBuild/examples/tree/main/elixir)
- [COBOL](https://github.com/EarthBuild/examples/tree/main/cobol)
- [Monorepo](https://github.com/EarthBuild/examples/tree/main/monorepo)
- [Multirepo](https://github.com/EarthBuild/examples/tree/main/multirepo)
- [Multiplatform Builds](https://github.com/EarthBuild/examples/tree/main/multiplatform)
- [Integration Tests](https://github.com/EarthBuild/examples/tree/main/integration-test)
- 🔍 Explore [EarthBuild's own build](https://docs.earthbuild.dev/docs/examples#earthbuilds-own-build)
- ✔️ [Best practices](https://docs.earthbuild.dev/docs/guides/best-practices)

See also the [full documentation](https://docs.earthbuild.dev).

Reference pages

- 📑 [Earthfile reference](https://docs.earthbuild.dev/docs/earthfile)
- #️⃣ [EarthBuild command reference](https://docs.earthbuild.dev/docs/earth-command)
- ⚙️ [Configuration reference](https://docs.earthbuild.dev/docs/earth-config)

### A simple example (for Go)

```Earthfile
# Earthfile
VERSION 0.8
FROM golang:1.15-alpine3.13
RUN apk --no-cache add git
WORKDIR /go-example

all:
  BUILD +lint
  BUILD +docker

build:
  COPY main.go .
  RUN go build -o build/go-example main.go
  SAVE ARTIFACT build/go-example AS LOCAL build/go-example

lint:
  RUN go get golang.org/x/lint/golint
  COPY main.go .
  RUN golint -set_exit_status ./...

docker:
  COPY +build/go-example .
  ENTRYPOINT ["/go-example/go-example"]
  SAVE IMAGE go-example:latest
```

```go
// main.go
package main

import "fmt"

func main() {
  fmt.Println("hello world")
}
```

Invoke the build using `earth +all`.

<div align="center"><a href="https://asciinema.org/a/351683?speed=2"><img src="img/demo-351683.gif" alt="Demonstration of a simple earth build" title="View on asciinema.org" width="600px" /></a></div>

Examples for other languages are available in the [examples repository](https://github.com/EarthBuild/examples).

## Features

### ⛓ Parallelization that just works

Whenever possible, EarthBuild automatically executes targets in parallel.

<div align="center"><a href="https://asciinema.org/a/351678?speed=2"><img src="img/demo-351678.gif" alt="Demonstration of EarthBuild's parallelization" title="View on asciinema.org" width="600px" /></a></div>

### 💾 Caching that works the same as Docker builds

<div align="center"><a href="https://asciinema.org/a/351674?speed=2"><img src="img/demo-351674.gif" alt="Demonstration of EarthBuild's caching" title="View on asciinema.org" width="600px" /></a></div>

### 🛠 Multi-platform support

Build for multiple platforms in parallel.

```Earthfile
VERSION 0.8
all:
    BUILD \
        --platform=linux/amd64 \
        --platform=linux/arm64 \
        --platform=linux/arm/v7 \
        --platform=linux/arm/v6 \
        +build

build:
    FROM alpine:3.18
    CMD ["uname", "-m"]
    SAVE IMAGE multiplatform-image
```

### 🤲 Build tools that work everywhere

No need to ask your team to install `protoc`, a specific version of Python, Java 1.6, or the .NET Core ecosystem. Install once in your Earthfile, and it works for everyone. Or even better, you can just make use of the rich Docker Hub ecosystem.

```Earthfile
VERSION 0.8
FROM golang:1.27-alpine3.24
WORKDIR /proto-example

proto:
  RUN apk add --no-cache protobuf-dev protobuf
  RUN go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.11
  COPY pb/api.proto ./pb/
  RUN protoc --go_out=. --go_opt=paths=source_relative pb/api.proto
  SAVE ARTIFACT pb /pb AS LOCAL pb

build:
  COPY go.mod go.sum .
  RUN go mod download
  COPY +proto/pb pb
  COPY main.go ./
  RUN go build -o build/proto-example main.go
  SAVE ARTIFACT build/proto-example
```

See full [example code](https://github.com/EarthBuild/examples/tree/main/readme/proto).

### 📦 Modern import system

EarthBuild can be used to reference and build targets from other directories or even other repositories. For example, if we wanted to build an example target from a repository, we could issue

```bash
# Try it yourself! No need to clone.
earth github.com/EarthBuild/examples/go:main+docker
# Run the resulting image.
docker run --rm earthbuild/examples:go
```

### 🔨 Reference other targets using +

Use `+` to reference other targets and create complex build inter-dependencies.

<div align="center"><a href="https://docs.earthbuild.dev/docs/guides/target-ref"><img src="docs/guides/img/ref-infographic-v2.png" alt="Target and artifact reference syntax" title="Reference targets using +" width="600px" /></a></div>

Examples

- Same directory (same Earthfile)

  ```Earthfile
  BUILD +some-target
  FROM +some-target
  COPY +some-target/my-artifact ./
  ```

- Other directories

  ```Earthfile
  BUILD ./some/local/path+some-target
  FROM ./some/local/path+some-target
  COPY ./some/local/path+some-target/my-artifact ./
  ```

- Other repositories

  ```Earthfile
  BUILD github.com/someone/someproject:v1.2.3+some-target
  FROM github.com/someone/someproject:v1.2.3+some-target
  COPY github.com/someone/someproject:v1.2.3+some-target/my-artifact ./
  ```

### 🔑 Secrets support built-in

Secrets are never stored within an image's layers and they are only available to the commands that need them.

```bash
earth set /user/github/token 'shhh...'
```

```Earthfile
release:
  RUN --push --secret GITHUB_TOKEN=user/github/token github-release upload file.bin
```

## FAQ

### How is EarthBuild different from Dockerfiles?

[Dockerfiles](https://docs.docker.com/engine/reference/builder/) were designed for specifying the make-up of Docker images and that's where Dockerfiles stop. EarthBuild takes some key principles of Dockerfiles (like layer caching) but expands on the use cases. For example, EarthBuild can output regular artifacts, run unit and integration tests, and create several Docker images at a time - all outside the scope of Dockerfiles.

It is possible to use Dockerfiles in combination with other technologies (e.g., Makefiles or bash files) to solve such use cases. However, these combinations are difficult to parallelize, challenging to scale across repositories as they lack a robust import system, and often vary in style from one team to another. EarthBuild does not have these limitations as it was designed as a general-purpose build system.

For example, EarthBuild introduces a richer target, artifact, and image [referencing system](https://docs.earthbuild.dev/docs/guides/target-ref), allowing for better reuse in complex builds spanning a single large repository or multiple repositories. Because Dockerfiles are only meant to describe one image at a time, such features are outside the scope of applicability of Dockerfiles.

### How do I know if a command is a classic Dockerfile command or an EarthBuild command?

Check out the [Earthfile reference doc page](https://docs.earthbuild.dev/docs/earthfile). It has all the commands there and specifies which commands are the same as Dockerfile commands and which are new.

### Can EarthBuild build Dockerfiles?

Yes! You can use the command `FROM DOCKERFILE` to inherit the commands in an existing Dockerfile.

```Earthfile
build:
  FROM DOCKERFILE .
  SAVE IMAGE some-image:latest
```

You may also optionally port your Dockerfiles to EarthBuild entirely. Translating Dockerfiles to Earthfiles is usually a matter of copy-pasting and making minor adjustments. See the [getting started page](https://docs.earthbuild.dev/basics) for some Earthfile examples.

### How is EarthBuild different from Bazel?

[Bazel](https://bazel.build) is a build tool developed by Google to optimize the speed, correctness, and reproducibility of their internal monorepo codebase. The main difference between Bazel and EarthBuild is that Bazel is a **build system**, whereas EarthBuild is a **general-purpose CI/CD framework**.

Bazel requires that you describe your build in its own language, and gives you strong hermeticity and fine-grained caching in exchange. EarthBuild wraps the build tooling you already use (maven, gradle, npm, pip, go build) in containers, so adoption is incremental and you keep your existing build logic.

## Contributing

- Please report bugs as [GitHub issues](https://github.com/EarthBuild/earthbuild/issues).
- Join us on [Slack](https://earthly.dev/slack)!
- Questions via GitHub issues are welcome!
- PRs welcome! But please give a heads-up in a GitHub issue before starting work. If there is no GitHub issue for what you want to do, please create one.
- To build from source, check the [contributing page](./CONTRIBUTING.md).

## Licensing

EarthBuild is licensed under the Mozilla Public License Version 2.0. See [LICENSE](./LICENSE).
