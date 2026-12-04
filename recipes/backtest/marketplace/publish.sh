#!/usr/bin/env bash
# Releases the GitHub Action for GitHub Marketplace, lapilli-project/backtest-action,
# for a Lapilli release. Marketplace lists only an action.yml at a repository's
# root, and the recipe is in recipes/backtest here, so that repository holds a
# wrapper: an action.yml that main.go (beside this script) writes from the
# recipe, one step of which runs recipes/backtest of lapilli-project/lapilli
# pinned by the commit the release's tag names, with every input passed on.
# The code stays here. A maintainer runs this from a checkout of this repository
# after Lapilli VERSION is released, under their own git identity; nothing
# else commits to that repository.
#
#   recipes/backtest/marketplace/publish.sh vX.Y.Z
#
# It needs git, gh (signed in) and go. It finds the commit the tag vX.Y.Z
# names, checks it out apart from this checkout (a detached worktree: the
# recipe, the generator and the files published are the release's, not this
# working tree's), generates action.yml from it, and in a
# clone of the repository commits it with README.md, LICENSE and SECURITY.md
# (this directory's two, and the root's), tags the commit vX.Y.Z, pushes both
# to main, and creates the release. A tag there is never moved: when it exists
# already with the same action.yml, the release is made if it isn't yet, and
# with another action.yml the script fails.
#
#   DRY_RUN=1   do all of it in the clone, up to the commit and the tag, print
#               them and the action.yml, and push and create nothing
#   DRAFT=1     create the release as a draft. GitHub's documentation describes
#               publishing an action to Marketplace only from the release
#               form, so the first release, and any whose version should show
#               on Marketplace, are made this way: publish the draft from
#               https://github.com/lapilli-project/backtest-action/releases
#               with "Publish this Action to the GitHub Marketplace" ticked,
#               which asks for two-factor authentication
#
# The daily check of the latest release (.github/workflows/latest-release.yml)
# fails while the latest release there is not Lapilli's, or its action.yml
# names another commit than the tag's; a draft is not a release until it is
# published.
set -euo pipefail
cd "$(dirname "$0")/../../.."

src=lapilli-project/lapilli
dst=lapilli-project/backtest-action

if [[ ! ${1:-} =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || [ $# -ne 1 ]; then
  echo "usage: recipes/backtest/marketplace/publish.sh vX.Y.Z" >&2
  exit 2
fi
version=$1
for c in git gh go; do
  command -v "$c" >/dev/null || { echo "publish.sh: $c is needed" >&2; exit 1; }
done

draft=$(gh release view "$version" -R "$src" --json isDraft --jq .isDraft)
if [ "$draft" != false ]; then
  echo "publish.sh: release $version of $src is a draft" >&2
  exit 1
fi

commit=$(git ls-remote "https://github.com/$src" "refs/tags/$version^{}" | cut -f1)
if [ -z "$commit" ]; then
  commit=$(git ls-remote "https://github.com/$src" "refs/tags/$version" | cut -f1)
fi
if [[ ! $commit =~ ^[0-9a-f]{40}$ ]]; then
  echo "publish.sh: no commit for the tag $version of $src" >&2
  exit 1
fi

work=$(mktemp -d)
cleanup() {
  git worktree remove --force "$work/src" >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

# Lapilli at the commit of the tag, not the working tree: the generator, the
# recipe and the files published with it are those of the release, whatever
# this checkout holds.
git fetch --quiet "https://github.com/$src" "$commit"
git worktree add --quiet --detach "$work/src" "$commit"
(cd "$work/src" && go run ./recipes/backtest/marketplace "$version" "$commit" <recipes/backtest/action.yml) >"$work/action.yml"

# released: the release of the version in the new repository, as
# published, draft or none (getting a release by its tag finds no draft).
released() {
  if gh api "repos/$dst/releases/tags/$version" --jq .id >/dev/null 2>&1; then
    echo published
  elif gh api --paginate "repos/$dst/releases" \
    --jq ".[] | select(.draft and .tag_name == \"$version\") | .id" | grep -q .; then
    echo draft
  else
    echo none
  fi
}

repo=$work/repo
git clone --quiet "https://github.com/$dst.git" "$repo"
tagged=false
if git -C "$repo" rev-parse -q --verify "refs/tags/$version" >/dev/null; then
  if ! git -C "$repo" show "$version:action.yml" | cmp -s - "$work/action.yml"; then
    echo "publish.sh: the tag $version of $dst has another action.yml, and a tag there is not moved" >&2
    exit 1
  fi
  case $(released) in
    published)
      echo "$version of $dst is already published"
      exit 0
      ;;
    draft)
      echo "$version of $dst is tagged and its release is a draft: publish it from https://github.com/$dst/releases"
      exit 0
      ;;
  esac
  # Tagged and pushed by a run that stopped before the release.
  echo "$version of $dst is tagged but not released: releasing it"
  tagged=true
fi

if [ "$tagged" = false ]; then
  # The clone of an empty repository has no branch yet: main is made.
  git -C "$repo" checkout --quiet -B main
  cp "$work/action.yml" "$repo/action.yml"
  cp "$work/src/recipes/backtest/marketplace/README.md" "$repo/README.md"
  cp "$work/src/LICENSE" "$repo/LICENSE"
  cp "$work/src/recipes/backtest/marketplace/SECURITY.md" "$repo/SECURITY.md"
  git -C "$repo" add action.yml README.md LICENSE SECURITY.md
  git -C "$repo" commit --quiet -m "Lapilli $version"
  git -C "$repo" tag -a "$version" -m "Lapilli $version"
fi

if [ "${DRY_RUN:-}" = 1 ]; then
  git -C "$repo" show --stat "$version"
  cat "$work/action.yml"
  echo "DRY_RUN: nothing pushed, no release created"
  exit 0
fi

if [ "$tagged" = false ]; then
  git -C "$repo" push origin HEAD:refs/heads/main "refs/tags/$version"
fi

flags=()
if [ "${DRAFT:-}" = 1 ]; then
  flags+=(--draft)
fi
gh release create "$version" -R "$dst" --verify-tag --title "$version" ${flags[@]+"${flags[@]}"} --notes "The GitHub Action of Lapilli $version: it runs recipes/backtest of $src at $commit.

What changed in Lapilli: https://github.com/$src/releases/tag/$version"

if [ "${DRAFT:-}" = 1 ]; then
  echo "The release is a draft. Publish it from https://github.com/$dst/releases with \"Publish this Action to the GitHub Marketplace\" ticked (it asks for two-factor authentication). Until it is published, the daily check of the latest release fails."
else
  echo "To show this version on GitHub Marketplace, edit the release at https://github.com/$dst/releases/tag/$version and tick \"Publish this Action to the GitHub Marketplace\" (it asks for two-factor authentication)."
fi
