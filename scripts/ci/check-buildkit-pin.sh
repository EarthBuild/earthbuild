#!/usr/bin/env bash
# Checks the two places that pin the buildkit fork:
#   - go.mod replace (compiled into the earth client)
#   - buildkitd/Earthfile BUILDKIT_BASE_IMAGE (the buildkitd daemon image)
#
# Both must name the same commit, and that commit must be on the fork's main
# branch. A commit that only exists on a PR branch disappears when that branch
# is squash-merged and deleted, which breaks the build for everyone afterwards.
#
# Needs gh (authenticated via GH_TOKEN in CI) and runs from any directory.
set -euo pipefail

repo="${BUILDKIT_REPO:-EarthBuild/buildkit}"
branch="${BUILDKIT_BRANCH:-main}"
root="$(cd "$(dirname "$0")/../.." && pwd)"
earthfile="buildkitd/Earthfile"

fail() {
    echo "::error file=$earthfile::$1"
    exit 1
}

earthfile_sha="$(sed -n "s|^ *ARG BUILDKIT_BASE_IMAGE=github.com/$repo:\([0-9a-f]\{40\}\)+build\$|\1|p" "$root/$earthfile")"
gomod_version="$(sed -n "s|^replace github.com/moby/buildkit => github.com/$repo \(v[^ ]*\)\$|\1|p" "$root/go.mod")"
# A pseudo-version (vX.0.0-<ts>-<sha>, vX.Y.Z-pre.0.<ts>-<sha> or vX.Y.(Z+1)-0.<ts>-<sha>)
# ends in a 12-char commit prefix; a release tag is resolved to its commit.
if [[ "$gomod_version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+-([0-9A-Za-z.-]+\.)?[0-9]{14}-([0-9a-f]{12})$ ]]; then
    gomod_sha="${BASH_REMATCH[2]}"
elif [[ "$gomod_version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    gomod_sha="$(gh api "repos/$repo/commits/$gomod_version" --jq .sha)" ||
        fail "could not resolve go.mod tag $gomod_version in $repo"
else
    gomod_sha=""
fi

if ! [[ "$earthfile_sha" =~ ^[0-9a-f]{40}$ ]]; then
    fail "expected exactly one 'ARG BUILDKIT_BASE_IMAGE=github.com/$repo:<40-char sha>+build' line in $earthfile"
fi
if ! [[ "$gomod_sha" =~ ^[0-9a-f]{12}([0-9a-f]{28})?$ ]]; then
    fail "expected exactly one 'replace github.com/moby/buildkit => github.com/$repo <pseudo-version or vX.Y.Z tag>' line in go.mod, found '$gomod_version'"
fi

echo "$earthfile pins $repo@$earthfile_sha"
echo "go.mod pins $repo@$gomod_sha"

if [[ "$earthfile_sha" != "$gomod_sha"* ]]; then
    fail "go.mod pins buildkit $gomod_sha but $earthfile pins $earthfile_sha; run 'earth +update-buildkit --BUILDKIT_GIT_SHA=<sha>' to move both"
fi

# Comparing <pin>...<branch>: "identical" means the pin is the branch head,
# "ahead" means the branch has moved on but still contains the pin. Anything
# else ("behind", "diverged") means the pin is not on the branch.
if ! compare="$(gh api "repos/$repo/compare/$earthfile_sha...$branch" --jq '"\(.status) \(.ahead_by)"')"; then
    fail "could not compare $earthfile_sha with $repo $branch; the commit may not exist in $repo"
fi
read -r status ahead_by <<<"$compare"

case "$status" in
identical)
    echo "buildkit pin is the head of $repo $branch"
    ;;
ahead)
    echo "::notice file=$earthfile::buildkit pin is on $repo $branch, $ahead_by commit(s) behind its head"
    ;;
*)
    fail "buildkit pin $earthfile_sha is not on $repo $branch (compare status: $status). Merge the buildkit PR first, then re-pin with 'earth +update-buildkit --BUILDKIT_GIT_SHA=\$(gh api repos/$repo/commits/$branch --jq .sha)'"
    ;;
esac
