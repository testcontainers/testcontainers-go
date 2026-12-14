# Releasing Testcontainers for Go

Maintainers with the repository's **Maintain** or **Admin** role can run **Actions → Release Testcontainers for Go → Run workflow** on `main`.

## GitHub App setup

Install the release app on `testcontainers/testcontainers-go` with **Contents: Read and write**. In **Settings → Environments**, create the `release` environment and restrict its deployment branches to `main`. Store the PEM as the environment secret `RELEASE_APP_PRIVATE_KEY`. If it was added as a repository secret, move it to the environment so workflows on other branches cannot use it to bypass branch protection. The workflow uses the app's public Client ID to mint a short-lived installation token for the push.

The active protections on `main` must allow the app to push the two release commits directly. A push allowlist alone does not bypass required reviews or checks. Configure the exception for the release app while preserving those requirements for ordinary pull requests. The publish operation also needs permission to create the Go module tags.

## Cut a release

1. Run **preview** with the version in [internal/version.go](./internal/version.go), including the `v` prefix, and select the next development bump. The default is `minor`. Review the docs and Go module changes in the run log and the next development version in the summary.
2. Run **publish** with the same version and bump. The workflow creates the release commit and tags it locally, then creates the development-version commit as its immediate successor. It pushes `main` and all release tags together. If another PR advances `main` first, the push fails without publishing the commits or tags.
3. After the push, the workflow publishes the GitHub release using Release Drafter and requests the root and top-level module versions from the Go proxy. The push to `main` also starts the regular CI pipeline.

If publication fails, run **publish** again with the same version and bump. If the atomic push already succeeded, the workflow checks the existing tags and development commit before resuming publication.

For a local preview, run [scripts/pre-release.sh](./scripts/pre-release.sh) or [scripts/release.sh](./scripts/release.sh). Both scripts default to dry-run mode.
