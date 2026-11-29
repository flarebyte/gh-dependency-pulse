package listing

import (
	"os"
	"path/filepath"
	"testing"
)

func TestListGoDirectRequiresAndReplaceEvidence(t *testing.T) {
	dir := t.TempDir()
	writeGoFixture(t, dir, goManifest, `module example.com/Root
go 1.24.1
require (
	example.com/exact/v2 v2.1.0
	example.com/other v1.2.0 // indirect
	example.com/alias v1.1.0
	example.com/newer v1.1.0
	example.com/unchanged v1.1.0
	example.com/local v1.1.0
	example.com/conflict v1.1.0
	example.com/pseudo v0.0.0-20241128000000-abcdef123456
)
replace (
	example.com/exact/v2 v2.0.0 => ../unused
	example.com/alias => example.com/alternate v1.1.0
	example.com/newer => example.com/newer v1.2.0
	example.com/unchanged => ../shadowed
	example.com/unchanged v1.1.0 => example.com/unchanged v1.1.0
	example.com/local => "../directory with private names"
	example.com/conflict => ../first
	example.com/conflict => ../second
)
`)
	writeGoFixture(t, dir, "go.sum", "example.com/exact/v2 v2.99.0 h1:ignored\n")
	writeGoFixture(t, dir, "go.work", "invalid and ignored\n")
	result, err := listGo(dir)
	if err != nil || !result.Complete || result.Manifest != "go.mod" || result.Ecosystem != "go" ||
		len(result.Warnings) != 0 || len(result.Packages) != 7 {
		t.Fatalf("result = %+v, error = %v", result, err)
	}

	for i, want := range []struct {
		name, requirement, version, replacement string
		eligible                                bool
	}{
		{"example.com/exact/v2", "v2.1.0", "v2.1.0", "", true},
		{"example.com/alias", "v1.1.0", "", "module", false},
		{"example.com/newer", "v1.1.0", "", "module", false},
		{"example.com/unchanged", "v1.1.0", "v1.1.0", "module", false},
		{"example.com/local", "v1.1.0", "", "local", false},
		{"example.com/conflict", "v1.1.0", "", "ambiguous", false},
		{"example.com/pseudo", "v0.0.0-20241128000000-abcdef123456", "v0.0.0-20241128000000-abcdef123456", "", true},
	} {
		row := result.Packages[i]
		if row.Package != want.name || row.Requirement == nil || *row.Requirement != want.requirement ||
			row.Eligible != want.eligible || row.ReplacementSource != want.replacement ||
			row.Scope != "unknown" || row.NativeScope != nil {
			t.Fatalf("row %d = %+v, want %+v", i, row, want)
		}
		switch {
		case want.version == "":
			if row.Version != nil || row.VersionSource != "unknown" {
				t.Errorf("row %d has version %v with source %s", i, row.Version, row.VersionSource)
			}
		default:
			if row.Version == nil || *row.Version != want.version || row.VersionSource != "declared" {
				t.Errorf("row %d has version %v with source %s, want %s", i, row.Version, row.VersionSource, want.version)
			}
		}
	}
}

func TestListGoRejectsMissingOrInvalidPrimary(t *testing.T) {
	for _, tc := range []struct{ name, content string }{
		{"missing", ""},
		{"unterminated block", "module example.com/root\nrequire (\n"},
		{"missing module directive", "go 1.24.1\n"},
		{"invalid module path", "module example.com/root\nrequire \"https://user:secret@example.com/module\" v1.0.0\n"},
		{"noncanonical exact version", "module example.com/root\nrequire example.com/mod v1.1\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.content != "" {
				writeGoFixture(t, dir, goManifest, tc.content)
			}
			if _, err := listGo(dir); err == nil {
				t.Fatal("list accepted missing or invalid manifest")
			}
		})
	}
}

func TestListGoEmptyModule(t *testing.T) {
	dir := t.TempDir()
	writeGoFixture(t, dir, goManifest, "module example.com/root\n")
	result, err := listGo(dir)
	if err != nil || !result.Complete || len(result.Packages) != 0 {
		t.Fatalf("result = %+v, error = %v", result, err)
	}
}

func writeGoFixture(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}
