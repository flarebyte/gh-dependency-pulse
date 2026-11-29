package listing

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadSwiftExactAndUnsupportedDeclarations(t *testing.T) {
	dir := t.TempDir()
	writeSwiftInput(t, dir, swiftManifest, `import PackageDescription
let package = Package(
    name: "Sample",
    dependencies: [
        .package(url: "https://github.com/Owner/Exact.git/", exact: "1.2.3"),
        .package(name: "Private", url: "https://user:secret@github.com/owner/private", exact: "1.2.3"),
        .package(url: "https://github.com/owner/unpinned", from: "0.5.0"),
        .package(url: "https://github.com/owner/branch", branch: "internal_branch"),
        .package(url: "https://github.com/owner/range", "1.0.0"..<"2.0.0"),
    ]
)
`)
	result, err := Read(dir, "swift")
	if err != nil || !result.Complete || result.Ecosystem != "swift" || len(result.Packages) != 5 {
		t.Fatalf("result=%+v error=%v", result, err)
	}
	for i, want := range []struct {
		name, req, version     string
		checkable, unsupported bool
	}{
		{"Private", "[unsupported source]", "", false, true},
		{"https://github.com/owner/branch", "[unsupported source]", "", false, true},
		{"https://github.com/owner/exact", "1.2.3", "1.2.3", true, false},
		{"https://github.com/owner/range", "1.0.0..<2.0.0", "", false, false},
		{"https://github.com/owner/unpinned", "from 0.5.0", "", false, false},
	} {
		row := result.Packages[i]
		if row.Package != want.name || value(row.Requirement) != want.req || value(row.Version) != want.version ||
			row.Eligible != want.checkable || row.UnsupportedSource != want.unsupported {
			t.Errorf("row=%+v requirement=%q version=%q want=%+v", row, value(row.Requirement), value(row.Version), want)
		}
	}
}

func TestReadSwiftMalformedInputs(t *testing.T) {
	dir := t.TempDir()
	if _, err := Read(dir, "swift"); err == nil || !strings.Contains(err.Error(), swiftManifest) {
		t.Fatalf("missing required manifest: %v", err)
	}
	writeSwiftInput(t, dir, swiftManifest, `let package = Package(name: "Sample"`)
	if _, err := Read(dir, "swift"); err == nil || err.Error() != "invalid Package.swift" {
		t.Fatalf("malformed required manifest: %v", err)
	}
	writeSwiftInput(t, dir, swiftManifest, `let package = Package(name: "Sample", dependencies: [
		.package(url: "https://github.com/owner/exact", exact: "1.2.3")
	])`)
	writeSwiftInput(t, dir, swiftLockfile, `{"version":99,"pins":[]}`)
	result, err := Read(dir, "swift")
	if err != nil || result.Complete || len(result.Packages) != 1 ||
		result.Packages[0].Version != nil || result.Packages[0].Eligible ||
		len(result.Warnings) != 1 || result.Warnings[0] != "Cannot use Package.resolved." {
		t.Fatalf("malformed companion listing: %+v / %v", result, err)
	}
}

func writeSwiftInput(t *testing.T, dir, name, data string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}
