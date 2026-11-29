# Contributing

## Build from source

Build the executable from the repository root with Go 1.24.1 or later.

```sh
go build -o ./build/gh-dependency-pulse ./cmd/gh-dependency-pulse
./build/gh-dependency-pulse --help
```

Use the path to the built executable in place of `gh dependency-pulse` when trying the [README examples](README.md).

## Local checks

Run the checks from the repository root with Go 1.24.1 or later and gh-flarebyte installed.

```sh
gh flarebyte test
gh flarebyte lint
gh flarebyte build
go run ./cmd/gh-dependency-pulse --help
```

Local build artifacts and checksums are written under `build/` for the targets in `.gh-flarebyte.cue`.

## Design and metadata

The [specification](doc/design/gh-dependency-pulse.md) defines CLI behavior and implementation boundaries. Its [Flyb source](doc/design-meta/app.cue) assembles the CSV inputs in `doc/design-meta/examples`. From the repository root, validate and regenerate the specification after changing those inputs.

```sh
flyb validate --config doc/design-meta
flyb generate markdown --config doc/design-meta
```

The [language support matrix](doc/design-meta/examples/language-support.csv) records required and optional check/install support for 20 languages, with separate adapter effort estimates.

For code navigation, start at [the executable entry point](cmd/gh-dependency-pulse) and [command dispatch](internal/cli). The [check service](internal/check) evaluates evidence from [provider adapters](internal/provider). The [listing adapters](internal/listing) read manifests and lockfiles, and the [install adapters](internal/install) delegate checked releases to native managers.

[Thoth metadata](thoth-meta/go) maps Go files to imports, symbols, and curated notes on key responsibilities and boundaries. Refresh the generated fields with `gh flarebyte meta`.

## Repository maintenance

Repository settings are managed by [`.gh-flarebyte.cue`](.gh-flarebyte.cue) using gh-flarebyte.

```sh
gh flarebyte config validate
gh flarebyte repo audit
# Apply intentional settings changes to GitHub:
gh flarebyte repo update
```

gh-flarebyte is used locally for development and repository administration. No GitHub Actions workflow is required for these local commands.

See the [release guide](doc/release.md) for GitHub Actions builds and releases.
