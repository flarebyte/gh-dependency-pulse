package listing

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/flarebyte/gh-dependency-pulse/internal/ecosystem"
)

func TestPubListingUsesDirectHostedLocksAndOverrides(t *testing.T) {
	dir := t.TempDir()
	npmFixture(t, dir, pubManifest, `name: project
dependencies:
  locked: ^0.0.1
  local: 1.2.3
  flutter:
    sdk: flutter
  git_dep:
    git: https://user:secret@private.example/project
  alternate:
    hosted: https://private.example
    version: 1.2.3
  pinned:
    hosted: https://pub.dev
    version: 1.2.3
  changed: 1.2.3
dev_dependencies:
  test: '>=1.2.0 < 2.0.0'
dependency_overrides:
  local:
    path: ../somewhere
  changed: 2.0.0
  override_only: 1.2.3
`)
	npmFixture(t, dir, pubLockfile, `packages:
  locked:
    dependency: direct main
    source: hosted
    description:
      name: locked
      url: https://pub.dartlang.org
    version: 0.0.2
  local:
    dependency: direct main
    source: hosted
    description:
      name: local
      url: https://pub.dev
    version: 1.2.3
  test:
    dependency: direct dev
    source: hosted
    description:
      name: test
      url: https://pub.dev
    version: 1.3.0
  changed:
    dependency: direct main
    source: hosted
    description:
      name: changed
      url: https://pub.dev
    version: 1.2.3
  transitive:
    dependency: transitive
    source: hosted
    description:
      name: transitive
      url: https://pub.dev
    version: 2.0.0
`)
	got, err := listPub(dir)
	if err != nil || !got.Complete || len(got.Packages) != 8 {
		t.Fatalf("list = %+v, %v", got, err)
	}
	expected := map[string]struct {
		version, evidence string
		unsupported       bool
	}{
		"locked":    {"0.0.2", "locked", false},
		"test":      {"1.3.0", "locked", false},
		"pinned":    {"1.2.3", "declared", false},
		"changed":   {"", "unknown", false},
		"local":     {"", "unknown", true},
		"flutter":   {"", "unknown", true},
		"git_dep":   {"", "unknown", true},
		"alternate": {"", "unknown", true},
	}
	for _, row := range got.Packages {
		want, exists := expected[row.Package]
		if !exists || value(row.Version) != want.version || row.VersionSource != want.evidence ||
			row.UnsupportedSource != want.unsupported || row.Eligible != (want.version != "") {
			t.Errorf("unexpected row: %+v", row)
		}
		delete(expected, row.Package)
		if row.Package == "test" && (row.Scope != "dev" || value(row.NativeScope) != "dev_dependencies") {
			t.Errorf("dev grouping lost: %+v", row)
		}
		if row.Package == "changed" && value(row.Requirement) != "2.0.0" {
			t.Errorf("effective override missing: %+v", row)
		}
		if strings.Contains(value(row.Requirement), "secret") || strings.Contains(value(row.Requirement), "somewhere") {
			t.Errorf("path or credentials leaked: %+v", row)
		}
	}
	if len(expected) != 0 {
		t.Fatalf("missing packages %v", expected)
	}
}

func TestPubListingRejectsConflictingLockEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, scope, source, description, version string
		unsupported                               bool
	}{
		{"transitive", "transitive", "hosted", "{name: example, url: https://pub.dev}", "1.2.3", false},
		{"wrong scope", "direct dev", "hosted", "{name: example, url: https://pub.dev}", "1.2.3", false},
		{"wrong identity", "direct main", "hosted", "{name: other, url: https://pub.dev}", "1.2.3", false},
		{"private registry", "direct main", "hosted", "{name: example, url: https://private.example}", "1.2.3", true},
		{"legacy opaque description", "direct main", "hosted", "example", "1.2.3", false},
		{"different source", "direct main", "path", "{}", "1.2.3", true},
		{"different version", "direct main", "hosted", "{name: example, url: https://pub.dev}", "1.2.4", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			npmFixture(t, dir, pubManifest, "dependencies:\n  example: 1.2.3\n")
			npmFixture(t, dir, pubLockfile, fmt.Sprintf("packages:\n  example: {dependency: %s, source: %s, description: %s, version: %s}\n",
				tc.scope, tc.source, tc.description, tc.version))
			got, err := listPub(dir)
			if err != nil || !got.Complete || len(got.Packages) != 1 {
				t.Fatalf("list = %+v, %v", got, err)
			}
			row := got.Packages[0]
			if row.Version != nil || row.Eligible || row.UnsupportedSource != tc.unsupported || row.VersionSource != "unknown" {
				t.Fatalf("row = %+v", row)
			}
		})
	}
}

func TestPubListingHandlesInvalidFilesAndUnverifiedWorkspace(t *testing.T) {
	t.Run("primary", func(t *testing.T) {
		for _, src := range []string{"[invalid", "[]", "a: 1\n---\nb: 2", "a: \xff", "dependencies: {alpha: 1.0.0}\ndependencies: {beta: 1.0.0}", "dependencies: {example: 1.0.0, example: 1.0.0}"} {
			dir := t.TempDir()
			npmFixture(t, dir, pubManifest, src)
			if _, err := listPub(dir); err == nil || err.Error() != "invalid pubspec.yaml" {
				t.Errorf("invalid primary error = %v", err)
			}
		}
	})
	for _, tc := range []struct{ name, primary, lock, sidecar string }{
		{"workspace", "resolution: workspace", "", ""},
		{"sidecar", "", "", "dependency_overrides: [invalid"},
		{"invalid lock", "", "packages: [invalid", ""},
		{"duplicate lock packages", "", "packages: {example: {}}\npackages: {}", ""},
		{"missing lock packages", "", "sdks: {}", ""},
		{"null lock packages", "", "packages:", ""},
		{"malformed overrides", "dependency_overrides: 1", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			npmFixture(t, dir, pubManifest, "dependencies:\n  example: 1.2.3\n"+tc.primary)
			if tc.lock != "" {
				npmFixture(t, dir, pubLockfile, tc.lock)
			}
			if tc.sidecar != "" {
				npmFixture(t, dir, "pubspec_overrides.yaml", tc.sidecar)
			}
			got, err := listPub(dir)
			if err != nil || len(got.Packages) != 1 || got.Packages[0].Eligible ||
				got.Packages[0].Version != nil || got.Complete != (tc.name == "workspace") {
				t.Fatalf("list = %+v, %v", got, err)
			}
		})
	}
	t.Run("external lock", func(t *testing.T) {
		dir, other := t.TempDir(), t.TempDir()
		npmFixture(t, dir, pubManifest, "dependencies: {example: 1.2.3}")
		npmFixture(t, other, pubLockfile, "{}")
		if err := os.Symlink(filepath.Join(other, pubLockfile), filepath.Join(dir, pubLockfile)); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("symlinks unavailable: %v", err)
			}
			t.Fatal(err)
		}
		got, err := listPub(dir)
		if err != nil || got.Complete || len(got.Packages) != 1 || got.Packages[0].Eligible {
			t.Fatalf("list = %+v, %v", got, err)
		}
	})
}

func TestPubRangeEvidence(t *testing.T) {
	descriptor, _ := ecosystem.Resolve("pub")
	for requirement, expected := range map[string]map[string]bool{
		"any":            {"1.2.3-beta+3": true, "latest": false},
		"^1.2.3":         {"1.2.2": false, "1.4.0": true, "2.0.0": false, "2.0.0-beta": false},
		"^0.0.1":         {"0.0.2": true, "0.1.0": false},
		">= 1.2.3 <2.0":  {"1.2.3": false},
		">1.2.0 <=1.3.0": {"1.3.0": true, "1.2.0": false, "1.3.1": false},
		"1.2.3+build":    {"1.2.3+build": true, "1.2.3": false},
		"~1.2.3":         {"1.2.4": false},
	} {
		actual := make(map[string]bool)
		for version := range expected {
			actual[version] = pubMatches(requirement, version, descriptor)
		}
		if !maps.Equal(actual, expected) {
			t.Errorf("%s results = %v, want %v", requirement, actual, expected)
		}
	}
}

func TestPubListingAllowsNullManifestSectionsAndEmptyLock(t *testing.T) {
	dir := t.TempDir()
	npmFixture(t, dir, pubManifest, "dependencies:\ndev_dependencies:\ndependency_overrides:\n")
	npmFixture(t, dir, pubLockfile, "packages: {}")
	got, err := listPub(dir)
	if err != nil || !got.Complete || len(got.Packages) != 0 {
		t.Fatalf("list = %+v, %v", got, err)
	}
}
