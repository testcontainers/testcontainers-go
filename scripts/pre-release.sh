#!/usr/bin/env bash

# Preview the release preparation by default. Set DRY_RUN=false to apply it.
set -euo pipefail

readonly DRY_RUN="${DRY_RUN:-true}"
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
readonly ROOT_DIR
cd "$ROOT_DIR"

function update_file() {
  local expression="$1"
  local file="$2"

  if [[ "$DRY_RUN" == "true" ]]; then
    printf 'Update %s with sed -E %q\n' "$file" "$expression"
  else
    sed -E "$expression" "$file" > "$file.tmp"
    mv "$file.tmp" "$file"
  fi
}

if [[ "$DRY_RUN" == "true" ]]; then
  echo 'git checkout main'
else
  git checkout main
fi

version="$(sed -nE 's/^const Version = "([0-9]+\.[0-9]+\.[0-9]+)"$/v\1/p' internal/version.go)"
if [[ -z "$version" ]]; then
  echo 'Could not read the release version from internal/version.go' >&2
  exit 1
fi

update_file "s/^( *latest_version: ).*/\1${version}/" mkdocs.yml

# Update the parent modules before their SDK examples. Leave test fixtures out of the release.
manifests="$(
  git ls-files -- ':(glob)modules/*/go.mod'
  git ls-files -- ':(glob)modules/*/examples/go.mod'
)"
manifests="$(printf '%s\n' "$manifests" | awk -F / '$2 !~ /^(_template|testdata|fixtures?)$/')"
while IFS= read -r manifest; do
  update_file "s#^([[:space:]]*(require[[:space:]]+)?github\.com/testcontainers/testcontainers-go(/modules/[a-zA-Z0-9_-]+)?[[:space:]]+)v[^[:space:]]+#\1${version}#" "$manifest"
done <<< "$manifests"

# Update the manifests before tidying so local replace directives see the new versions.
while IFS= read -r manifest; do
  if [[ "$DRY_RUN" == "true" ]]; then
    printf 'cd %q && go mod tidy\n' "${manifest%/*}"
  else
    (cd "${manifest%/*}" && go mod tidy)
  fi
done <<< "$manifests"

unreleased='Not available until the next release <a href="https://github\.com/testcontainers/testcontainers-go"><span class="tc-version">:material-tag: main</span></a>'
released="Since <a href=\"https://github.com/testcontainers/testcontainers-go/releases/tag/${version}\"><span class=\"tc-version\">:material-tag: ${version}</span></a>"
docs="$(git ls-files 'docs/*.md')"
while IFS= read -r file; do
  if [[ "${file##*/}" != "contributing.md" ]]; then
    update_file "s#${unreleased}#${released}#g" "$file"
  fi
done <<< "$docs"
