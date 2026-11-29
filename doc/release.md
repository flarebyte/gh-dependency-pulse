# Build and release

## Build artifacts

Run the [Build workflow](../.github/workflows/build.yml) in GitHub Actions to test the code and download the binaries and checksums. It builds for Linux amd64, macOS arm64, and Windows amd64.

Run this from the repository checkout.

```sh
gh workflow run build.yml
```

## Publish a release

To release, merge the intended version in [`main.project.yaml`](../main.project.yaml) to the default branch and run the [Manual release workflow](../.github/workflows/release.yml) on that branch. The workflow derives the tag from the version, tests and builds that commit, and publishes the GitHub release with its binaries and checksums.

Starting the workflow is the manual approval to publish. This follows the release convention in `gh-flarebyte` and `gh-arrow`.

Run this from the repository checkout.

```sh
gh workflow run release.yml --ref main
```

## Recover a failed release

If release creation or asset upload fails after the tag is created, check that the tag points to the workflow's tested commit. Inspect the release under that tag and use the failed run's verified artifacts and checksums to complete it. A new release run requires an unused tag.

See the [README](../README.md#install-the-extension) for the installation command.
