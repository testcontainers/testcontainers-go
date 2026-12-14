#!/usr/bin/env bash
set -euo pipefail

operation="$1"
version="$2"
repository='github.com/testcontainers/testcontainers-go'

fail() {
  echo "$*" >&2
  exit 1
}

# Go module paths in this repository support major versions 0 and 1.
[[ "$version" =~ ^v[01]\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] ||
  fail "Expected a stable v0 or v1 release version, got '$version'."

version_at() {
  git show "$1:internal/version.go" | sed -nE 's/^const Version = "([^"]+)"$/v\1/p'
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
  git add -A -- mkdocs.yml docs modules
  git diff --cached --check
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

release_commit() {
  git -c user.name='github-actions[bot]' \
    -c user.email='41898282+github-actions[bot]@users.noreply.github.com' commit -m "$1"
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
    needs_push=false
  else
    prepare "$development_version"
    release_commit "chore: prepare release $version"
    commit="$(git rev-parse HEAD)"

    sed -E "s/^const Version = .*$/const Version = \"$development_version\"/" internal/version.go > internal/version.go.tmp
    mv internal/version.go.tmp internal/version.go
    git add -- internal/version.go
    release_commit "chore: prepare for next $bump development cycle ($development_version)"
    needs_push=true
  fi

  refs="$(release_refs "$commit")"
  while IFS= read -r ref; do
    if [[ "$needs_push" == true ]]; then
      git tag "${ref#refs/tags/}" "$commit"
    else
      [[ "$(git rev-parse --verify --quiet "$ref^{commit}")" == "$commit" ]] ||
        fail "$ref is missing or points to a different commit."
    fi
  done <<< "$refs"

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

case "$operation" in
  preview)
    development_version="$(next_version "$3")"
    prepare "$development_version"
    git diff --cached
    ;;
  build) build_release "$3" ;;
  push) push_release ;;
  proxy) warm_proxy ;;
  *) fail "Unknown release operation '$operation'." ;;
esac
