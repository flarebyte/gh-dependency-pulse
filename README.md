# gh-dependency-pulse

Dependency checks and native package installation through `gh dependency-pulse`, written in Go.

Check public npm, Go, PyPI, Cargo, Maven, Dart Pub, and Swift releases. Checks use release metadata from deps.dev, pub.dev, or GitHub and advisories from OSV. Gradle checks use Maven coordinates. The default policy requires a release age of at least 14 days and complete advisory evidence. Exit codes are 0 for pass, 1 for review or fail, and 2 for invalid usage. Read the [specification](doc/design/gh-dependency-pulse.md) for the planned behavior. Its editable [flyb source](doc/design-meta/app.cue) assembles the CSV inputs in `doc/design-meta/examples`.

```sh
gh dependency-pulse check npm is-number --version 7.0.0 --json
gh dependency-pulse check swift https://github.com/apple/swift-collections --version 1.1.4
```

Run install from the consuming project's directory to pass a checked package coordinate and exact version to the native manager. Supported managers are npm, Cargo, uv, Go, Dart Pub, Gradle, and SwiftPM. Install preserves native output and exit status. Native configuration can select a replacement source, such as a Go module `replace` directive.

```sh
gh dependency-pulse install npm is-number --version 7.0.0
```

Gradle installs support single-project Kotlin/JVM builds on macOS and Linux. Run from the Git checkout root with a committed Gradle wrapper and Java on PATH. See the [supported build shapes](doc/design/gh-dependency-pulse.md#03-implementation-boundary).

SwiftPM installs add an exact public GitHub dependency and verify its resolved pin. Run from the package root with Swift on PATH and a supported [Package.swift manifest](doc/design/gh-dependency-pulse.md#03-implementation-boundary).

Dart Pub checks use the public pub.dev catalog. Dart installs require the public default host. Dart may reuse the source of an existing lockfile entry.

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

Set policy defaults for check and install in `.gh-dependency-pulse.cue`. The output format applies to check and list.

```cue
minAgeDays: 30
format: "json"
```

Inside Git, the CLI uses the nearest config through the Git boundary. Outside Git, it checks the current directory. Explicit flags override file defaults.

```sh
flyb validate --config doc/design-meta
flyb generate markdown --config doc/design-meta
```

The [language support matrix](doc/design-meta/examples/language-support.csv) records required and optional check/install support for 20 languages, with separate adapter effort estimates.

The specification is self-contained. Its scope decisions explain the simplifications made when consolidating the earlier project requirements.

Repository settings are managed by [`.gh-flarebyte.cue`](.gh-flarebyte.cue) using gh-flarebyte v0.30.0:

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

Build artifacts and checksums are written under `build/` for the targets in `.gh-flarebyte.cue`. `cmd/gh-dependency-pulse` owns the executable entry point; `internal/cli` owns command dispatch and tests. `main.project.yaml` holds the initial development version.
