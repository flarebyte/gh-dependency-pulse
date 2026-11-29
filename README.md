# gh-dependency-pulse

Use this GitHub CLI extension to check public dependency releases before adding them to a project. Run `gh dependency-pulse check` for a release verdict, `list` to inspect direct dependencies offline, and `install` to hand an exact passing release to the project's package manager.

## Quick start

From a development checkout with Go 1.24.1 or later, build the executable:

```sh
go build -o ./build/gh-dependency-pulse ./cmd/gh-dependency-pulse
./build/gh-dependency-pulse --help
```

Use `gh dependency-pulse` in the examples below if the extension is installed, or invoke the built executable by its path.

## Check a release

Check public npm, Go, PyPI, Cargo, Maven, Dart Pub, and Swift releases. Checks use release metadata from deps.dev, pub.dev, or GitHub and advisories from OSV. Gradle checks use Maven coordinates. The default policy requires a release age of at least 14 days and complete advisory evidence. For `check`, exit codes are 0 for pass, 1 for review or fail, and 2 for invalid usage.

```sh
gh dependency-pulse check npm is-number --version 7.0.0 --json
gh dependency-pulse check swift https://github.com/apple/swift-collections --version 1.1.4
```

## Install a checked release

Run install from the consuming project's directory to pass a checked package coordinate and exact version to the native manager. Supported managers are npm, Cargo, uv, Go, Dart Pub, Gradle, and SwiftPM. Install preserves native output and exit status. Native configuration can select a replacement source, such as a Go module `replace` directive.

```sh
gh dependency-pulse install npm is-number --version 7.0.0
```

Gradle installs support single-project Kotlin/JVM builds on macOS and Linux. Run from the Git checkout root with a committed Gradle wrapper and Java on PATH. See the [supported build shapes](doc/design/gh-dependency-pulse.md#03-implementation-boundary).

SwiftPM installs add an exact public GitHub dependency and verify its resolved pin. Run from the package root with Swift on PATH and a supported [Package.swift manifest](doc/design/gh-dependency-pulse.md#03-implementation-boundary).

Dart Pub checks use the public pub.dev catalog. Dart installs require the public default host. Dart may reuse the source of an existing lockfile entry.

## List direct dependencies

List direct npm, Go, Python, Cargo, Dart Pub, Maven, Gradle, or SwiftPM dependencies from the current directory. The listing works offline by default and reports where each exact version came from. Use `--check` to add release verdicts for up to 50 direct dependency rows.

```sh
gh dependency-pulse list npm --format json
gh dependency-pulse list go --format table
gh dependency-pulse list python --format table
gh dependency-pulse list cargo --format json
gh dependency-pulse list dart --format table
gh dependency-pulse list maven --format json
gh dependency-pulse list gradle --format table
gh dependency-pulse list swift --format table
gh dependency-pulse list npm --check --format table
```

## Project defaults

Set policy defaults for check and install in `.gh-dependency-pulse.cue`. The output format applies to check and list.

```cue
minAgeDays: 30
format: "json"
```

In a Git checkout, the CLI searches from the current directory up to the Git root for the nearest config. Outside Git, it checks the current directory. Explicit flags override file defaults.

## Develop and maintain

The [specification](doc/design/gh-dependency-pulse.md) defines CLI behavior and implementation boundaries. Its [Flyb source](doc/design-meta/app.cue) assembles the CSV inputs in `doc/design-meta/examples`. From the repository root, validate and regenerate the specification after changing those inputs.

```sh
flyb validate --config doc/design-meta
flyb generate markdown --config doc/design-meta
```

The [language support matrix](doc/design-meta/examples/language-support.csv) records required and optional check/install support for 20 languages, with separate adapter effort estimates.

Repository settings are managed by [`.gh-flarebyte.cue`](.gh-flarebyte.cue) using gh-flarebyte.

```sh
gh flarebyte config validate
gh flarebyte repo audit
# Apply intentional settings changes to GitHub:
gh flarebyte repo update
```

gh-flarebyte is used locally for development and repository administration. No GitHub Actions workflow is required for these local commands.

With Go 1.24.1 or later and gh-flarebyte installed, run from the repository root:

```sh
gh flarebyte test
gh flarebyte lint
gh flarebyte build
go run ./cmd/gh-dependency-pulse --help
```

Local build artifacts and checksums are written under `build/` for the targets in `.gh-flarebyte.cue`.

For code navigation, start at [the executable entry point](cmd/gh-dependency-pulse) and [command dispatch](internal/cli). The [check service](internal/check) evaluates evidence from [provider adapters](internal/provider). The [listing adapters](internal/listing) read manifests and lockfiles, and the [install adapters](internal/install) delegate checked releases to native managers.

[Thoth metadata](thoth-meta/go) maps Go files to imports, symbols, and curated notes on key responsibilities and boundaries. Refresh the generated fields with `gh flarebyte meta`.

## Build and release

Run the [Build workflow](.github/workflows/build.yml) in GitHub Actions to test the code and download the binaries and checksums. It builds for Linux amd64, macOS arm64, and Windows amd64.

To release, merge the intended version in [`main.project.yaml`](main.project.yaml) to the default branch. Run the [Manual release workflow](.github/workflows/release.yml) on that branch with the matching tag, such as `v0.1.0`. The workflow tests and builds that commit, then attaches the artifacts to a draft release. Review the draft on GitHub and publish it manually.

From the repository checkout, the equivalent GitHub CLI commands are:

```sh
gh workflow run build.yml
gh workflow run release.yml --ref main -f tag=v0.1.0
```

If draft creation or asset upload fails after the tag is created, check that the tag points to the workflow's tested commit. Use that run's artifacts and checksums to complete the draft under the existing tag. A new release run requires an unused tag.

Once the release is published, install it with GitHub CLI:

```sh
gh extension install flarebyte/gh-dependency-pulse
gh dependency-pulse --version
```
