package listing

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestReadInputBounds(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"", ".", "..", "../package.json", "sub/package.json"} {
		if _, err := readInput(dir, name); err == nil {
			t.Errorf("accepted name %q", name)
		}
	}
	name := "package.json"
	if _, err := readInput(dir, name); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing file error = %v", err)
	}
	if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := readInput(dir, name); err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("directory error = %v", err)
	}
	file, err := os.Create(filepath.Join(dir, "oversize.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := file.Truncate(maxInputBytes + 1); err != nil {
		t.Fatal(err)
	}
	if _, err := readInput(dir, "oversize.json"); err == nil {
		t.Fatal("read oversized manifest")
	}
}

func TestReadInputConfinesSymlinks(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "project")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, location := range []string{dir, parent} {
		if err := os.WriteFile(filepath.Join(location, "target.json"), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, link := range []struct{ name, target string }{
		{"inside.json", "target.json"}, {"outside.json", "../target.json"}, {"dangling.json", "missing.json"},
	} {
		if err := os.Symlink(link.target, filepath.Join(dir, link.name)); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("symlinks unavailable: %v", err)
			}
			t.Fatal(err)
		}
	}
	if src, err := readInput(dir, "inside.json"); err != nil || string(src) != "{}" {
		t.Fatalf("inside = %q, %v", src, err)
	}
	for _, link := range []string{"outside.json", "dangling.json"} {
		if _, err := readInput(dir, link); err == nil || errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s error = %v", link, err)
		}
	}
}

func TestReadInputConfinesGradleCatalogPath(t *testing.T) {
	const catalog = "gradle/libs.versions.toml"
	parent := t.TempDir()
	dir := filepath.Join(parent, "project")
	catalogDir := filepath.Join(dir, "gradle")
	if err := os.MkdirAll(catalogDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, catalog), []byte("[versions]"), 0600); err != nil {
		t.Fatal(err)
	}
	if data, err := readInput(dir, catalog); err != nil || string(data) != "[versions]" {
		t.Fatalf("local catalog = %q, %v", data, err)
	}
	external := filepath.Join(parent, "external")
	if err := os.Mkdir(external, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(external, "libs.versions.toml"), []byte("[versions]"), 0600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(parent, "linked-project")
	if err := os.Mkdir(other, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../external", filepath.Join(other, "gradle")); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlinks unavailable: %v", err)
		}
		t.Fatal(err)
	}
	if _, err := readInput(other, catalog); err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("catalog through external link has wrong error: %v", err)
	}
}
