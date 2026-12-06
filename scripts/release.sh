#!/usr/bin/env bash
# Run with `mise run release`. Publishes the version in VERSION.txt: runs the
# checks, tags HEAD as vX.Y.Z, pushes the tag to origin, lets GoReleaser build
# and upload the GitHub release, then updates the Homebrew formula.
set -euo pipefail

fail() {
	printf 'release: %s\n' "$*" >&2
	exit 1
}

cd "$(git rev-parse --show-toplevel)"

version=$(tr -d '[:space:]' < VERSION.txt)
version=${version#v}
tag="v$version"
semver='^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$'
[[ $version =~ $semver ]] || fail "VERSION.txt must hold a version such as 1.2.3, not '$version'"

git remote get-url origin >/dev/null 2>&1 || fail "add the GitHub repository as the 'origin' remote"
[[ -z $(git status --porcelain) ]] || fail "commit or stash local changes first"
git fetch --quiet --tags origin || fail "cannot fetch branches and tags from origin"
[[ -n $(git branch -r --contains HEAD) ]] || fail "push HEAD to origin first so CI tests the released commit"

tag_exists=false
if git rev-parse -q --verify "refs/tags/$tag" >/dev/null; then
	[[ $(git rev-parse "$tag^{commit}") == "$(git rev-parse HEAD)" ]] ||
		fail "$tag already exists on another commit; bump VERSION.txt"
	tag_exists=true
fi

if [[ -z ${GITHUB_TOKEN:-} ]]; then
	GITHUB_TOKEN=$(gh auth token 2>/dev/null) || fail "set GITHUB_TOKEN or sign in with 'gh auth login'"
	export GITHUB_TOKEN
fi

mise run check
goreleaser check

if [[ $tag_exists == false ]]; then
	git tag -a "$tag" -m "spotplay $tag"
fi
git push origin "refs/tags/$tag"
goreleaser release --clean

# The tap workflow rebuilds Formula/spotplay.rb from the release checksums.
formula_workflow=(workflow run update-spotplay-formula.yml
	--repo jingkaihe/homebrew-essentials -f "version=$version")
gh "${formula_workflow[@]}" ||
	fail "published $tag, but could not update Homebrew; run: gh ${formula_workflow[*]}"
