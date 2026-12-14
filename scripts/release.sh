#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

operation="${1:-local}"
repository='github.com/testcontainers/testcontainers-go'

fail() {
  echo "$*" >&2
  exit 1
}

read_version() {
  sed -nE 's/^const Version = "([^"]+)"$/v\1/p'
}

version_at() {
  git show "$1:internal/version.go" | read_version
}

next_version() {
  local major minor patch
  IFS=. read -r major minor patch <<< "${version#v}"
  case "$1" in
    major)
      [[ "$major" == 0 ]] || fail "A v2 release requires updating the Go module paths."
      echo '1.0.0'
      ;;
    minor) echo "$major.$((minor + 1)).0" ;;
    patch) echo "$major.$minor.$((patch + 1))" ;;
    *) fail "Unknown development version bump '$1'." ;;
  esac
}

prepare() {
  local development_version="$1"
  [[ "$(version_at HEAD)" == "$version" ]] ||
    fail "internal/version.go must contain ${version#v} on main."

  DRY_RUN=false bash scripts/pre-release.sh
  stage_release
  if git diff --cached --quiet; then
    fail "No release changes for $version."
  fi
  {
    printf 'Next development version: %s\n\n' "$development_version"
    echo '~~~text'
    git diff --cached --stat
    echo '~~~'
  } | tee -a "$GITHUB_STEP_SUMMARY"
}

module_dirs() {
  git ls-tree -r --name-only "$1" modules |
    awk -F / 'NF == 3 && $3 == "go.mod" && $2 !~ /^(_template|testdata|fixtures?)$/ { print $1 "/" $2 }'
}

release_refs() {
  local modules module
  modules="$(module_dirs "$1")"
  [[ -n "$modules" ]] || fail "No release modules found in $1."
  printf 'refs/tags/%s\n' "$version"
  while IFS= read -r module; do
    printf 'refs/tags/%s/%s\n' "$module" "$version"
  done <<< "$modules"
}

stage_release() {
  git add -A -- internal/version.go mkdocs.yml ':(glob)docs/**/*.md' 'modules/**/go.*'
  git diff --cached --check
}

create_release() {
  local bump="$1" development_version="$2" commit refs ref
  [[ -z "$(git tag --list "$version" "modules/*/$version")" ]] ||
    fail "Release tags for $version already exist locally."

  git commit -m "chore: prepare release $version"
  commit="$(git rev-parse HEAD)"

  sed -E "s/^const Version = .*$/const Version = \"$development_version\"/" internal/version.go > internal/version.go.tmp
  mv internal/version.go.tmp internal/version.go
  git add -- internal/version.go
  git commit -m "chore: prepare for next $bump development cycle ($development_version)"

  refs="$(release_refs "$commit")"
  while IFS= read -r ref; do
    git tag "${ref#refs/tags/}" "$commit"
  done <<< "$refs"
}

build_release() {
  local bump="$1" development_version commit published needs_push refs ref successors next_commit
  development_version="$(next_version "$bump")"
  if commit="$(git rev-parse --verify --quiet "refs/tags/$version^{commit}")"; then
    # The push may have succeeded before release notes were published.
    successors="$(git rev-list --first-parent --reverse "$commit..HEAD")"
    next_commit="${successors%%$'\n'*}"
    [[ "$(version_at "$commit")" == "$version" && -n "$next_commit" ]] ||
      fail "Tag $version does not identify a release followed by a development commit on main."
    [[ "$(git rev-parse "$next_commit^")" == "$commit" &&
      "$(version_at "$next_commit")" == "v$development_version" &&
      "$(git diff --name-only "$commit" "$next_commit")" == internal/version.go ]] ||
      fail "The commit after $version does not contain only the expected $development_version bump."
    refs="$(release_refs "$commit")"
    while IFS= read -r ref; do
      [[ "$(git rev-parse --verify --quiet "$ref^{commit}")" == "$commit" ]] ||
        fail "$ref is missing or points to a different commit."
    done <<< "$refs"
    needs_push=false
  else
    prepare "$development_version"
    create_release "$bump" "$development_version"
    commit="$(git rev-parse "refs/tags/$version^{commit}")"
    needs_push=true
  fi

  published="$(gh api --paginate "repos/$GITHUB_REPOSITORY/releases" \
    --jq ".[] | select(.tag_name == \"$version\" and .draft == false) | .html_url")"
  {
    printf 'version=%s\ncommit=%s\nneeds_push=%s\n' "$version" "$commit" "$needs_push"
    if [[ -n "$published" ]]; then
      printf 'published=true\nrelease_url=%s\n' "$published"
    else
      echo 'published=false'
    fi
  } >> "$GITHUB_OUTPUT"
}

push_release() {
  local refs ref
  local push_refs=(HEAD:refs/heads/main)
  refs="$(release_refs "refs/tags/$version")"
  while IFS= read -r ref; do
    push_refs+=("$ref")
  done <<< "$refs"
  # A concurrent push to main rejects the branch update and every new tag.
  git push --atomic origin "${push_refs[@]}"
}

warm_proxy() {
  local module modules
  local urls=("https://proxy.golang.org/$repository/@v/$version.info")
  modules="$(module_dirs "refs/tags/$version")"
  while IFS= read -r module; do
    urls+=("https://proxy.golang.org/$repository/$module/@v/$version.info")
  done <<< "$modules"

  printf '%s\n' "${urls[@]}" |
    xargs -P 8 -n 1 curl --fail --silent --show-error --retry 2 --retry-all-errors \
      --max-time 15 --output /dev/null --write-out '%{response_code} %{url_effective}\n' ||
    echo "::warning::Some module versions are still pending on the Go proxy. See the failed requests above."
}

local_release() {
  local bump="${BUMP_TYPE:-minor}" development_version refs
  development_version="$(next_version "$bump")"
  if [[ "${DRY_RUN:-true}" == true ]]; then
    refs="$(release_refs HEAD)"
    printf 'Release %s, then set the development version to %s.\n' "$version" "$development_version"
    printf 'Push main and the following tags together:\n%s\n' "$refs"
    return
  fi

  [[ "$(git branch --show-current)" == main ]] || fail "Check out main before releasing."
  stage_release
  create_release "$bump" "$development_version"
  push_release
  warm_proxy
}

if [[ "$operation" == local ]]; then
  version="$(read_version < internal/version.go)"
  [[ "${EXPECTED_RELEASE_VERSION:-$version}" == "$version" ]] ||
    fail "internal/version.go contains $version, expected $EXPECTED_RELEASE_VERSION."
elif [[ "$operation" == build ]]; then
  # GitHub keeps the dispatch SHA on a rerun, even after main has been bumped.
  version="${2:-$(version_at "${GITHUB_SHA:-HEAD}")}"
else
  version="${2:-}"
fi

# Go module paths in this repository support major versions 0 and 1.
[[ "$version" =~ ^v[01]\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] ||
  fail "Expected a stable v0 or v1 release version, got '$version'."

case "$operation" in
  local) local_release ;;
  build) build_release "${3:-${BUMP_TYPE:-minor}}" ;;
  push) push_release ;;
  proxy) warm_proxy ;;
  *) fail "Unknown release operation '$operation'." ;;
esac
