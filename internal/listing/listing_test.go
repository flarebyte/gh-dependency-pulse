package listing

import (
	"reflect"
	"testing"
)

func TestReadSortsRowsAndNormalizesEmptyResults(t *testing.T) {
	dir := t.TempDir()
	npmFixture(t, dir, "package.json", `{
		"dependencies":{"zed":"","a":"1.2.3"},
		"devDependencies":{"a":"^1.0.0"},
		"peerDependencies":{"a":"2.0.0"},
		"optionalDependencies":{"a":"2.0.0"}
	}`)
	got, err := Read(dir, "npm")
	if err != nil || !got.Complete || got.Warnings == nil || len(got.Packages) != 5 {
		t.Fatalf("listing = %+v, %v", got, err)
	}
	var order []string
	for _, row := range got.Packages {
		order = append(order, row.Package+"/"+row.Scope)
	}
	want := []string{"a/dev", "a/optional", "a/peer", "a/prod", "zed/prod"}
	if !reflect.DeepEqual(order, want) || got.Packages[4].Requirement != nil {
		t.Fatalf("order = %v, want %v, rows = %+v", order, want, got.Packages)
	}

	writeGoFixture(t, dir, goManifest, "module example.com/project\n")
	got, err = Read(dir, "go")
	if err != nil || !got.Complete || got.Packages == nil || got.Warnings == nil || len(got.Packages) != 0 {
		t.Fatalf("empty listing = %+v, %v", got, err)
	}
	if _, err := Read(dir, "unknown"); err == nil {
		t.Fatal("accepted an unsupported adapter")
	}
}

func TestReadOmitsSensitiveManifestDetails(t *testing.T) {
	dir := t.TempDir()
	npmFixture(t, dir, "package.json", `{"dependencies":{
		"https://user:secret@host/p":"1.2.3",
		"unscoped/path":"1.2.3",
		"safe":"git@private.test:project",
		"safe_archive":"private.tgz"
	}}`)
	got, err := Read(dir, "npm")
	if err != nil || got.Complete || len(got.Warnings) != 1 || len(got.Packages) != 4 {
		t.Fatalf("listing = %+v, %v", got, err)
	}
	for _, row := range got.Packages {
		if row.Eligible || row.Version != nil {
			t.Fatalf("unsafe row is eligible: %+v", row)
		}
		if row.Package != "[invalid package name]" &&
			(row.Requirement == nil || *row.Requirement != "[unsupported source]") {
			t.Fatalf("unsafe row was not redacted: %+v", row)
		}
	}
}
