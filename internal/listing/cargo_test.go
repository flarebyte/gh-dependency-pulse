package listing

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeCargoFixture(t *testing.T, dir, name, raw string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
}

func cargoTestRow(t *testing.T, result Result, name, native string) Row {
	t.Helper()
	for _, row := range result.Packages {
		if row.Package == name && value(row.NativeScope) == native {
			return row
		}
	}
	t.Fatalf("missing %q row for %q", name, native)
	return Row{}
}

func TestCargoManifestScopesAndPublicEvidence(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "member")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	writeCargoFixture(t, root, cargoManifest, "[workspace.dependencies]\ninherited = '=2.0.0'")
	writeCargoFixture(t, dir, cargoManifest, `
[package]
name = "root"
version = "1.0.0"

[dependencies]
normal = "1.0.0"
exact = "= 2.0.0"
renamed = { package = "registry_crate", version = "1.1" }
inherited = { workspace = true, optional = true }
local = { path = "../user-secret", version = "=1.0.0" }
private = { registry = "user-secret", version = "=1.0.0" }
vcs = { git = "https://user:secret@example.test/repo", version = "=1.0.0" }
patched = "=1.0.0"
replaced = "=1.0.0"

[dev-dependencies]
normal = "=1.0.0"

[build-dependencies]
builder = "2"

[target.'cfg(unix)'.dependencies]
normal = { version = "^2", optional = true }

[target.'cfg(windows)'.dev-dependencies]
normal = "^3"

[patch.crates-io]
rename_patch = { package = "patched", path = "../private" }

[replace]
"replaced:1.0.0" = { path = "../private" }
`)
	writeCargoFixture(t, dir, "Cargo.lock", `
version = 4

[[package]]
name = "root"
version = "1.0.0"
dependencies = ["normal 1.0.0", "normal 2.1.0 (registry+https://github.com/rust-lang/crates.io-index)", "normal 2.1.0 (registry+https://private.test/)", "registry_crate", "builder"]

[[package]]
name = "normal"
version = "1.0.0"
source = "registry+https://github.com/rust-lang/crates.io-index"

[[package]]
name = "normal"
version = "2.1.0"
source = "registry+https://github.com/rust-lang/crates.io-index"

[[package]]
name = "normal"
version = "2.1.0"
source = "registry+https://private.test/"

[[package]]
name = "normal"
version = "3.1.0"
source = "registry+https://github.com/rust-lang/crates.io-index"

[[package]]
name = "builder"
version = "2.1.0"
source = "sparse+https://index.crates.io/"

[[package]]
name = "registry_crate"
version = "1.1.2"
source = "registry+https://github.com/rust-lang/crates.io-index"
`)
	result, err := listCargo(dir)
	if err != nil || !result.Complete || len(result.Packages) != 13 {
		t.Fatalf("list = %+v, %v", result, err)
	}
	for _, tc := range []struct {
		name, group, scope, version, provenance string
	}{
		{"normal", "dependencies", "prod", "1.0.0", "locked"},
		{"exact", "dependencies", "prod", "2.0.0", "declared"},
		{"registry_crate", "dependencies", "prod", "1.1.2", "locked"},
		{"inherited", "dependencies", "optional", "", "unknown"},
		{"local", "dependencies", "prod", "", "unknown"},
		{"private", "dependencies", "prod", "", "unknown"},
		{"vcs", "dependencies", "prod", "", "unknown"},
		{"patched", "dependencies", "prod", "", "unknown"},
		{"replaced", "dependencies", "prod", "", "unknown"},
		{"normal", "dev-dependencies", "dev", "1.0.0", "locked"},
		{"builder", "build-dependencies", "unknown", "2.1.0", "locked"},
		{"normal", "target.cfg(unix).dependencies", "optional", "2.1.0", "locked"},
		{"normal", "target.cfg(windows).dev-dependencies", "dev", "", "unknown"},
	} {
		got := cargoTestRow(t, result, tc.name, tc.group)
		if got.Scope != tc.scope || value(got.Version) != tc.version || got.VersionSource != tc.provenance ||
			got.Eligible != (tc.version != "") || strings.Contains(value(got.Requirement), "secret") {
			t.Errorf("%s/%s got %+v", tc.name, tc.group, got)
		}
	}
}

func TestCargoLockRejectsAmbiguousOrConflictingEvidence(t *testing.T) {
	const packageManifest = "[package]\nname = 'root'\nversion = '1.0.0'\n[dependencies]\nalpha = '=1.0.0'"
	const header = "[[package]]\nname = 'root'\nversion = '1.0.0'\n"
	const release = "[[package]]\nname = 'alpha'\nversion = '1.0.0'\nsource = 'registry+https://github.com/rust-lang/crates.io-index'\n"
	for _, tc := range []struct {
		name, lock string
		complete   bool
	}{
		{"no matching root", release, true},
		{"wrong locked version", header + "dependencies = ['alpha']\n" + strings.Replace(release, "1.0.0", "2.0.0", 1), true},
		{"duplicate package record", header + "dependencies = ['alpha']\n" + release + release, true},
		{"duplicate root record", header + "dependencies = ['alpha']\n" + header + release, true},
		{"missing edge target", header + "dependencies = ['alpha 1.0.0']\n", true},
		{"two compatible root edges", header + "dependencies = ['alpha 1.0.0', 'alpha 1.0.0 (registry+https://github.com/rust-lang/crates.io-index)']\n" + release, true},
		{"empty edge", header + "dependencies = ['']\n" + release, true},
		{"partial package ID", header + "dependencies = ['alpha 1.0.0 ()']\n" + release, true},
		{"invalid lockfile", "package = 42", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeCargoFixture(t, dir, cargoManifest, packageManifest)
			writeCargoFixture(t, dir, "Cargo.lock", tc.lock)
			result, err := listCargo(dir)
			if err != nil || result.Complete != tc.complete {
				t.Fatalf("list = %+v, %v", result, err)
			}
			row := cargoTestRow(t, result, "alpha", "dependencies")
			if row.Version != nil || row.Eligible {
				t.Fatalf("conflicting evidence accepted: %+v", row)
			}
		})
	}
}

func TestCargoRequirements(t *testing.T) {
	for _, tc := range []struct {
		requirement, version string
		match                bool
	}{
		{"1.2.3", "1.4.0", true},
		{"1.2.3", "2.0.0", false},
		{"^0.2", "0.3.0", false},
		{"^0.0", "0.0.2", true},
		{"~1.2", "1.3.0", false},
		{"1.*", "1.0.0", true},
		{"*", "1.0.0-beta", false},
		{"=1.0.0-beta", "1.0.0-beta", true},
		{"^1.0.0-beta", "1.1.0-beta", false},
		{"^1.0.0-beta", "1.0.0-rc.1", true},
		{">=1.2.0, <2", "1.3.2", true},
		{">1.0, <=1.1", "1.1.5", true},
		{"foo", "invalid", false},
		{"1.2.3.4", "1.2.3", false},
		{"^1.*", "1.2.3", false},
		{"1.2 || 1.3", "1.3.0", false},
	} {
		if got := cargoMatches(tc.requirement, tc.version); got != tc.match {
			t.Errorf("cargoMatches(%q, %q) = %t, want %t", tc.requirement, tc.version, got, tc.match)
		}
	}
}

func TestCargoInvalidAndVirtualManifests(t *testing.T) {
	dir := t.TempDir()
	if _, err := listCargo(dir); err == nil {
		t.Fatal("accepted missing Cargo.toml")
	}
	for _, bad := range []string{"[dependencies]", "[package", "[package]\nname = 42", "[package]\nname='root'\nversion='latest'"} {
		writeCargoFixture(t, dir, cargoManifest, bad)
		if _, err := listCargo(dir); err == nil {
			t.Errorf("accepted invalid Cargo.toml %q", bad)
		}
	}
	writeCargoFixture(t, dir, cargoManifest, "[workspace]\nmembers = ['missing']")
	result, err := listCargo(dir)
	if err != nil || !result.Complete || len(result.Packages) != 0 {
		t.Fatalf("virtual workspace = %+v, %v", result, err)
	}
	writeCargoFixture(t, dir, cargoManifest, `
[package]
name = "2root"
version.workspace = true
dependencies = []

[dependencies]
bad = { workspace = false, version = "=1.0.0" }
also_bad = {}
good = "=1.0.0"
unsupported = { package = "long_nön_ascii", version = "=1.0.0" }

[dev-dependencies]
wrong_type = true

[target]
missing = []
`)
	result, err = listCargo(dir)
	if err != nil || result.Complete || len(result.Packages) != 5 || len(result.Warnings) != 2 {
		t.Fatalf("partial manifest = %+v, %v", result, err)
	}
	good := cargoTestRow(t, result, "good", "dependencies")
	if !good.Eligible || value(good.Version) != "1.0.0" {
		t.Fatalf("public exact declaration = %+v", good)
	}
}

func TestCargoReportsMalformedTargetsAndAliases(t *testing.T) {
	dir := t.TempDir()
	writeCargoFixture(t, dir, cargoManifest, `
target = false
build-dependencies = []

[package]
name = "root"

[dependencies]
bad_alias = { package = "https://secret.example/crate", version = "=1.0.0" }
build_metadata = "=1.0.0+note"
safe = "^1.0.0"
`)
	result, err := listCargo(dir)
	if err != nil || result.Complete || len(result.Warnings) != 3 || len(result.Packages) != 3 {
		t.Fatalf("partial listing = %+v, %v", result, err)
	}
	for _, row := range result.Packages {
		if row.Version != nil || row.Eligible || strings.Contains(row.Package, "secret") {
			t.Errorf("unsupported declaration yielded public evidence: %+v", row)
		}
	}
	writeCargoFixture(t, dir, cargoManifest, `
[package]
name = "root"

[target."https://secret.example/target".dependencies]
direct = "1.0.0"
`)
	result, err = listCargo(dir)
	if err != nil || result.Complete || len(result.Warnings) != 1 || len(result.Packages) != 1 ||
		value(result.Packages[0].NativeScope) != "target.[invalid target].dependencies" {
		t.Fatalf("unsafe target listing = %+v, %v", result, err)
	}
}

func TestCargoLegacyRootAndUnreadableLock(t *testing.T) {
	dir := t.TempDir()
	writeCargoFixture(t, dir, cargoManifest, "[package]\nname = 'root'\n[dependencies]\ndirect = '^1.2'")
	writeCargoFixture(t, dir, "Cargo.lock", `
[root]
name = "root"
version = "0.0.0"
dependencies = ["direct 1.2.3 (registry+https://github.com/rust-lang/crates.io-index)"]

[[package]]
name = "direct"
version = "1.2.3"
source = "registry+https://github.com/rust-lang/crates.io-index"
`)
	result, err := listCargo(dir)
	if err != nil || !result.Complete {
		t.Fatalf("legacy listing = %+v, %v", result, err)
	}
	row := cargoTestRow(t, result, "direct", "dependencies")
	if value(row.Version) != "1.2.3" || row.VersionSource != "locked" || !row.Eligible {
		t.Fatalf("legacy direct row = %+v", row)
	}

	dir = t.TempDir()
	writeCargoFixture(t, dir, cargoManifest, "[package]\nname = 'root'\n[dependencies]\ndirect = '=1.2.3'")
	if err := os.Mkdir(filepath.Join(dir, "Cargo.lock"), 0700); err != nil {
		t.Fatal(err)
	}
	result, err = listCargo(dir)
	if err != nil || result.Complete || len(result.Warnings) != 1 {
		t.Fatalf("unreadable lock listing = %+v, %v", result, err)
	}
	row = cargoTestRow(t, result, "direct", "dependencies")
	if row.Version != nil || row.Eligible {
		t.Fatalf("unreadable lock yielded exact pin: %+v", row)
	}
}
