package listing

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/flarebyte/gh-dependency-pulse/internal/ecosystem"
)

func TestPythonManifestScopesAndPins(t *testing.T) {
	dir := t.TempDir()
	writePythonFixture(t, dir, "pyproject.toml", `
[project]
name = "sample"
dependencies = [
    "My_Library[extra] == 1.2.3 ; sys_platform == 'darwin'",
    "unknown > 1",
    "fork @ git+https://user:secret@example.test/fork",
    "local_pkg==4.5.6",
]
[project.optional-dependencies]
optional_group = ["opt==5"]
[dependency-groups]
base = ["build==6"]
dev = [{include-group = "base"}, "test==7"]
[tool.uv.sources]
local-pkg = {path = "../secret"}
`)
	got, err := listPython(dir)
	if err != nil || !got.Complete || len(got.Packages) != 8 {
		t.Fatalf("listing = %+v, %v", got, err)
	}
	assertPythonRow(t, got, "my-library", "dependencies", "prod", "1.2.3", "declared")
	assertPythonRow(t, got, "unknown", "dependencies", "prod", "", "unknown")
	assertPythonRow(t, got, "opt", "optional_group", "optional", "5", "declared")
	assertPythonRow(t, got, "build", "base", "unknown", "6", "declared")
	assertPythonRow(t, got, "build", "dev", "dev", "6", "declared")
	assertPythonRow(t, got, "test", "dev", "dev", "7", "declared")
	for _, name := range []string{"fork", "local-pkg"} {
		row := assertPythonRow(t, got, name, "dependencies", "prod", "", "unknown")
		if value(row.Requirement) != "[unsupported source]" {
			t.Fatalf("source disclosed: %+v", row)
		}
	}
}

func TestPythonLockRootEdgesAndSource(t *testing.T) {
	dir := t.TempDir()
	writePythonFixture(t, dir, "pyproject.toml", `
[project]
name = "sample"
version = "1.0.0"
dependencies = [
    "fork>=1; sys_platform == 'darwin'",
    "fork>=1; sys_platform == 'win32'",
    "private==2.0",
    "stale==1.0",
    "no_edge>=3",
]
[project.optional-dependencies]
addon = ["extra_dep>=2"]
[dependency-groups]
test = ["test_dep==3"]
`)
	writePythonFixture(t, dir, "uv.lock", `
version = 1
[[package]]
name = "sample"
version = "1.0.0"
source = { virtual = "." }
dependencies = [
    { name = "fork", version = "1.1", marker = "sys_platform == 'darwin'", source = { registry = "https://pypi.org/simple" } },
    { name = "fork", version = "1.2", marker = "sys_platform == 'win32'", source = { registry = "https://pypi.org/simple" } },
    { name = "private", source = { registry = "https://user:secret@example.test/simple" } },
    { name = "stale" },
]
[package.optional-dependencies]
addon = [{name = "extra-dep"}]
[package.dev-dependencies]
test = [{name = "test-dep"}]
[package.metadata]
requires-dist = [
    { name = "fork", specifier = ">=1", marker = "sys_platform == 'darwin'" },
    { name = "fork", specifier = ">=1", marker = "sys_platform == 'win32'" },
    { name = "private", specifier = "==2.0" },
    { name = "stale", specifier = "==2.0" },
    { name = "no-edge", specifier = ">=3" },
]
[package.metadata.requires-dev]
test = [{name = "test-dep", specifier = "==3"}]
[[package]]
name = "fork"
version = "1.1"
source = {registry = "https://pypi.org/simple"}
resolution-markers = ["sys_platform == 'darwin'"]
[[package]]
name = "fork"
version = "1.2"
source = {registry = "https://pypi.org/simple"}
resolution-markers = ["sys_platform == 'win32'"]
[[package]]
name = "private"
version = "2.0"
source = { registry = "https://user:secret@example.test/simple" }
[[package]]
name = "stale"
version = "2.0"
source = {registry = "https://pypi.org/simple"}
[[package]]
name = "extra-dep"
version = "2.3"
source = {registry = "https://pypi.org/simple"}
[[package]]
name = "test-dep"
version = "3"
source = {registry = "https://pypi.org/simple/"}
[[package]]
name = "no-edge"
version = "3.2"
source = {registry = "https://pypi.org/simple"}
`)
	got, err := listPython(dir)
	if err != nil || !got.Complete || len(got.Packages) != 7 {
		t.Fatalf("listing = %+v, %v", got, err)
	}
	for _, version := range []string{"1.1", "1.2"} {
		if !slices.ContainsFunc(got.Packages, func(row Row) bool {
			return row.Package == "fork" && value(row.Version) == version && row.VersionSource == "locked"
		}) {
			t.Fatalf("missing fork %s: %+v", version, got)
		}
	}
	assertPythonRow(t, got, "extra-dep", "addon", "optional", "2.3", "locked")
	assertPythonRow(t, got, "test-dep", "test", "dev", "3", "locked")
	for _, name := range []string{"private", "no-edge", "stale"} {
		assertPythonRow(t, got, name, "dependencies", "prod", "", "unknown")
	}
}

func TestPythonPartialAndInvalidManifest(t *testing.T) {
	dir := t.TempDir()
	if _, err := listPython(dir); err == nil {
		t.Fatal("missing primary manifest accepted")
	}
	writePythonFixture(t, dir, "pyproject.toml", "[project")
	if _, err := listPython(dir); err == nil {
		t.Fatal("invalid primary manifest accepted")
	}
	writePythonFixture(t, dir, "pyproject.toml", `
[project]
name = "sample"
dynamic = ["dependencies"]
[dependency-groups]
cycle = ["visible==1.0", {include-group = "cycle"}]
bad = [{include-group = "missing"}]
`)
	writePythonFixture(t, dir, "uv.lock", "bad lock")
	got, err := listPython(dir)
	if err != nil || got.Complete || len(got.Warnings) != 2 || len(got.Packages) != 1 {
		t.Fatalf("listing = %+v, %v", got, err)
	}
	assertPythonRow(t, got, "visible", "cycle", "unknown", "", "unknown")
}

func TestPythonRangeEvidence(t *testing.T) {
	d, _ := ecosystem.Resolve("pypi")
	for _, tc := range []struct {
		spec, version string
		ok            bool
	}{
		{"~=1.2.3, !=1.2.4", "1.2.5", true},
		{"~=1.2.3, !=1.2.4", "1.2.4", false},
		{">=1.2, <2", "1.3.0", true},
		{">=1.2, <2", "2", false},
		{"==1.*", "1.3", true},
		{"!=1.*", "1.3", false},
		{"(>1,<=2)", "2.0", true},
		{">=1.0dev1", "1.2", false},
		{"===3", "3", false},
		{"==1.0rc1", "1.0rc1", true},
	} {
		if got := pythonVersionMatches(tc.spec, tc.version, d); got != tc.ok {
			t.Errorf("spec %q and version %q gave %v", tc.spec, tc.version, got)
		}
	}
}

func writePythonFixture(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func assertPythonRow(t *testing.T, result Result, name, group, scope, version, source string) Row {
	t.Helper()
	for _, row := range result.Packages {
		if row.Package != name || value(row.NativeScope) != group {
			continue
		}
		if row.Scope != scope || value(row.Version) != version || row.VersionSource != source || row.Eligible != (version != "") ||
			strings.Contains(value(row.Requirement), "secret") {
			t.Fatalf("unexpected row %+v", row)
		}
		return row
	}
	t.Fatalf("missing row %s/%s", name, group)
	return Row{}
}

func TestPythonAmbiguousLockGroupAndEncoding(t *testing.T) {
	dir := t.TempDir()
	writePythonFixture(t, dir, "pyproject.toml", `
[project]
name = "sample"
[dependency-groups]
my_group = ["foo==1.0"]
`)
	writePythonFixture(t, dir, "uv.lock", `
version = 1
[[package]]
name = "sample"
version = "1.0"
source = {virtual = "."}
[package.dev-dependencies]
my_group = [{name = "foo"}]
my-group = [{name = "foo"}]
[[package]]
name = "foo"
version = "1.0"
source = {registry = "https://pypi.org/simple"}
`)
	got, err := listPython(dir)
	if err != nil || !got.Complete || len(got.Packages) != 1 {
		t.Fatalf("listing = %+v, %v", got, err)
	}
	assertPythonRow(t, got, "foo", "my_group", "unknown", "", "unknown")
	writePythonFixture(t, dir, "uv.lock", "# invalid comment encoding \xff")
	got, err = listPython(dir)
	if err != nil || got.Complete || len(got.Warnings) != 1 {
		t.Fatalf("invalid lock = %+v, %v", got, err)
	}
	writePythonFixture(t, dir, "pyproject.toml", "# invalid comment encoding \xff")
	if _, err := listPython(dir); err == nil {
		t.Fatal("invalid UTF-8 primary manifest accepted")
	}
}

func TestPythonLockRequiresMatchingExtrasAndRoot(t *testing.T) {
	const packageRecord = `
[[package]]
name = "request"
version = "1.2"
source = {registry = "https://pypi.org/simple"}
`
	for _, tc := range []struct {
		name, root, edge, metadata, target, version string
	}{
		{"extras normalized", "sample", `{name = "request", extra = ["tls-extra", "speed"], marker = "platform_release == 'a b'"}`,
			`{name = "request", extras = ["speed", "tls-extra"], specifier = "==1.2", marker = "platform_release == 'a b'"}`, packageRecord, "1.2"},
		{"missing extra", "sample", `{name = "request", extra = ["speed"], marker = "platform_release == 'a b'"}`, "", packageRecord, ""},
		{"invalid edge extra", "sample", `{name = "request", extra = ["speed", "invalid:"], marker = "platform_release == 'a b'"}`, "", packageRecord, ""},
		{"different marker literal", "sample", `{name = "request", extra = ["speed", "tls-extra"], marker = "platform_release == 'ab'"}`, "", packageRecord, ""},
		{"nonpublic target", "sample", `{name = "request", extra = ["speed", "tls-extra"], marker = "platform_release == 'a b'"}`, "",
			strings.Replace(packageRecord, "https://pypi.org/simple", "https://private.invalid/simple", 1), ""},
		{"invalid target version", "sample", `{name = "request", extra = ["speed", "tls-extra"], marker = "platform_release == 'a b'"}`, "",
			strings.Replace(packageRecord, "1.2", "not-a-version", 1), ""},
		{"ambiguous targets", "sample", `{name = "request", extra = ["speed", "tls-extra"], marker = "platform_release == 'a b'"}`, "",
			packageRecord + strings.Replace(packageRecord, "1.2", "2.0", 1), ""},
		{"unrelated root", "other", `{name = "request", extra = ["speed", "tls-extra"], marker = "platform_release == 'a b'"}`, "", packageRecord, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writePythonFixture(t, dir, "pyproject.toml", `
[project]
name = "sample"
dependencies = ['request[TLS_Extra, speed]==1.2; platform_release == "a b"']
`)
			lock := "version = 1\n[[package]]\nname = \"" + tc.root + "\"\nversion = \"1.0\"\n" +
				"source = {virtual = \".\"}\ndependencies = [" + tc.edge + "]\n"
			if tc.metadata != "" {
				lock += "[package.metadata]\nrequires-dist = [" + tc.metadata + "]\n"
			}
			writePythonFixture(t, dir, "uv.lock", lock+tc.target)
			got, err := listPython(dir)
			if err != nil || !got.Complete || len(got.Packages) != 1 {
				t.Fatalf("listing = %+v, %v", got, err)
			}
			source := "unknown"
			if tc.version != "" {
				source = "locked"
			}
			assertPythonRow(t, got, "request", "dependencies", "prod", tc.version, source)
		})
	}
}

func TestPythonKeepsSafeRowsFromMixedDeclarations(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		count     int
	}{
		{"malformed production entries", "[project]\ndependencies = [1, \"@broken\", \"ok\"]", 1},
		{"production group is not an array", "[project]\ndependencies = \"must-be-an-array\"\n[dependency-groups]\ntest = [\"ok\"]", 1},
		{"optional group is not an array", "[project.optional-dependencies]\nbad = \"must-be-an-array\"\ngood = [\"ok\"]", 1},
		{"optional groups are not a table", "[project]\noptional-dependencies = []\ndependencies = [\"ok\"]", 1},
		{"display hides unsafe condition", "[project]\ndependencies = [\"ok; os_name == 'https://user:secret@example.test'\" ]\n[dependency-groups]\n\"invalid:name\" = [\"bad\"]", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writePythonFixture(t, dir, "pyproject.toml", tc.src)
			got, err := listPython(dir)
			if err != nil || got.Complete || len(got.Packages) != tc.count || got.Packages[0].Package != "ok" ||
				strings.Contains(value(got.Packages[0].Requirement), "secret") {
				t.Fatalf("listing = %+v, %v", got, err)
			}
		})
	}
}

func TestPythonGroupIncludesNormalizeNamesAndRejectCollisions(t *testing.T) {
	dir := t.TempDir()
	const manifest = `
[dependency-groups]
Dev_Test = ["one==1"]
consumer = [{ include-group = "dev-test" }, "two==2"]
`
	writePythonFixture(t, dir, "pyproject.toml", manifest)
	got, err := listPython(dir)
	if err != nil || !got.Complete || len(got.Packages) != 3 {
		t.Fatalf("listing = %+v, %v", got, err)
	}
	assertPythonRow(t, got, "one", "consumer", "unknown", "1", "declared")

	writePythonFixture(t, dir, "pyproject.toml", manifest+"dev-test = [\"three==3\"]\n")
	got, err = listPython(dir)
	if err != nil || got.Complete || len(got.Packages) != 3 {
		t.Fatalf("ambiguous listing = %+v, %v", got, err)
	}
	assertPythonRow(t, got, "one", "Dev_Test", "unknown", "1", "declared")
	assertPythonRow(t, got, "three", "dev-test", "unknown", "3", "declared")
	assertPythonRow(t, got, "two", "consumer", "unknown", "2", "declared")
}
