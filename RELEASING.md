# Releasing Testcontainers for Go

The **Release Testcontainers for Go** workflow runs releases in GitHub Actions. Maintainers with the repository's **Maintain** or **Admin** role can start it.

## GitHub App setup

Install the release app on `testcontainers/testcontainers-go` with **Contents: Read and write**. In **Settings → Environments**, create the `release` environment and restrict its deployment branches to `main`. Store the PEM as the environment secret `RELEASE_APP_PRIVATE_KEY`. If it was added as a repository secret, move it to the environment so workflows on other branches cannot use it to bypass branch protection. The workflow uses the app's public Client ID to mint a short-lived installation token for the push.

The active protections on `main` must allow the app to push the two release commits directly. A push allowlist alone does not bypass required reviews or checks. Configure the exception for the release app while preserving those requirements for ordinary pull requests. The publish operation also needs permission to create the Go module tags.

## Run a release in GitHub Actions

1. In the `testcontainers/testcontainers-go` repository, open **Actions → Release Testcontainers for Go → Run workflow** and select the `main` branch.
2. Set `operation` to `preview`. Enter the version from `internal/version.go` with a `v` prefix, for example `v0.46.0`, and choose `next_bump` (defaults to `minor`). Click **Run workflow** and review the planned changes and next development version in the run log. [Version file](./internal/version.go)
3. Open **Run workflow** again on `main`, set `operation` to `publish`, and enter the same version and bump. Click **Run workflow**. Publish checks out the current tip of `main`, which may include changes absent from your preview. Run a fresh preview if `main` has advanced. The workflow pushes the release commit, its tags, and the next development commit together. If `main` advances after the publish checkout, the push fails without publishing the commits or tags.
4. After the push, the workflow publishes the GitHub release using Release Drafter and requests the root and top-level module versions from the Go proxy. The push to `main` also starts the regular CI pipeline.

If publication fails, run **publish** again with the same version and bump. If the atomic push already succeeded, the workflow checks the existing tags and development commit before resuming publication.

For a read-only local check of the planned version bump and tags, run `DRY_RUN=true ./scripts/release.sh`.
