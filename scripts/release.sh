#!/usr/bin/env bash
# Run with `mise run release`. Publishes the version in VERSION.txt: tags HEAD
# as vX.Y.Z and pushes the tag. The Release workflow tests the tag and publishes
# the GitHub release with GoReleaser; this script waits for it, then updates the
# Homebrew formula.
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
[[ -n $(git branch -r --contains HEAD) ]] || fail "push HEAD to origin first"
gh auth status >/dev/null 2>&1 || fail "sign in with 'gh auth login'"

commit=$(git rev-parse HEAD)
tag_exists=false
if git rev-parse -q --verify "refs/tags/$tag" >/dev/null; then
	[[ $(git rev-parse "$tag^{commit}") == "$commit" ]] ||
		fail "$tag already exists on another commit; bump VERSION.txt"
	tag_exists=true
fi

mise run check

if [[ $tag_exists == false ]]; then
	git tag -a "$tag" -m "spotplay $tag"
fi
git push origin "refs/tags/$tag"

# GitHub can take a few seconds to start the run for a pushed tag.
run_id=
for _ in {1..30}; do
	run_id=$(gh run list --workflow release.yml --event push --commit "$commit" \
		--limit 1 --json databaseId --jq '.[0].databaseId // empty')
	[[ -n $run_id ]] && break
	sleep 2
done
[[ -n $run_id ]] || fail "pushed $tag, but the Release workflow did not start"

gh run watch "$run_id" --exit-status ||
	fail "the Release workflow failed; see: gh run view $run_id --log-failed"

# The tap workflow rebuilds Formula/spotplay.rb from the release checksums.
formula_workflow=(workflow run update-spotplay-formula.yml
	--repo jingkaihe/homebrew-essentials -f "version=$version")
gh "${formula_workflow[@]}" ||
	fail "published $tag, but could not update Homebrew; run: gh ${formula_workflow[*]}"
