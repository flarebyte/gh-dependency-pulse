package projectconfig

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadDefaults(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name string
		src  string
		want Defaults
	}{
		{"missing", "", Defaults{14, "markdown"}},
		{"empty", "// empty config\n", Defaults{14, "markdown"}},
		{"age only", "minAgeDays: 0", Defaults{0, "markdown"}},
		{"format only", "format: \"json\"", Defaults{14, "json"}},
		{"self-contained", "let weeks = 2\nminAgeDays: weeks * 7\nformat: \"json\"", Defaults{14, "json"}},
		{"quoted field", "\"minAgeDays\": 3", Defaults{3, "markdown"}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if test.src != "" {
				writeFile(t, dir, filename, test.src)
			}
			got, err := Load(dir)
			if err != nil || got != test.want {
				t.Fatalf("Load = %+v, %v; want %+v", got, err, test.want)
			}
		})
	}
}

func TestLoadSearch(t *testing.T) {
	for _, boundary := range []string{"none", "directory", "worktree"} {
		t.Run(boundary, func(t *testing.T) {
			parent := t.TempDir()
			root := filepath.Join(parent, "root")
			cwd := filepath.Join(root, "a", "b")
			if err := os.MkdirAll(cwd, 0700); err != nil {
				t.Fatal(err)
			}
			switch boundary {
			case "directory":
				if err := os.Mkdir(filepath.Join(root, ".git"), 0700); err != nil {
					t.Fatal(err)
				}
			case "worktree":
				writeFile(t, root, ".git", "gitdir: ../control")
			}
			writeFile(t, parent, filename, "format: \"table\"")
			writeFile(t, root, filename, "minAgeDays: 99\nformat: \"json\"")
			want := Defaults{99, "json"}
			if boundary == "none" {
				want = Defaults{14, "markdown"}
			}
			if got, err := Load(cwd); err != nil || got != want {
				t.Fatalf("boundary: Load = %+v, %v; want %+v", got, err, want)
			}
			writeFile(t, cwd, filename, "minAgeDays: 1")
			if got, err := Load(cwd); err != nil || got != (Defaults{1, "markdown"}) {
				t.Fatalf("nearest file: Load = %+v, %v", got, err)
			}
		})
	}
}

func TestLoadInvalid(t *testing.T) {
	for _, input := range []string{
		"minAgeDays: -1",
		"minAgeDays: 1.5",
		"minAgeDays: 999999999999999999999999999999",
		"minAgeDays: int",
		"minAgeDays: int & >=0",
		"minAgeDays: 1\nminAgeDays: 2",
		"minAgeDays!: 14",
		"minAgeDays?: 14",
		"minAgeDays: missing",
		"format: string",
		"format: \"json\" | \"markdown\"",
		"format: null",
		"format: \"table\"",
		"format: [",
		"format: \xff",
		"[1, 2]",
		"unknown: 1",
		"_unknown: 1",
		"#Unknown: 1",
		"import \"strings\"\nformat: \"json\"",
		"minAgeDays: int @tag(minAgeDays)",
		"minAgeDays: 14 @tag(minAgeDays)",
		"@extern(embed)\nminAgeDays: _ @embed(file=age.txt)",
		"minAgeDays: _ @embed(file=age.txt)",
		"[\"unknown\"]: 1",
	} {
		t.Run(input, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, dir, filename, input)
			if _, err := Load(dir); err == nil {
				t.Fatal("invalid config accepted")
			}
		})
	}
}

func TestLoadInvalidFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, filename), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatal("directory accepted as config")
	}
}

func TestLoadSymlink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, filename)
	target := filepath.Join(dir, "target.cue")
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlinks unavailable: %v", err)
		}
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "cannot inspect") {
		t.Fatalf("dangling config symlink: %v", err)
	}
	writeFile(t, dir, "target.cue", "minAgeDays: 30")
	if got, err := Load(dir); err != nil || got != (Defaults{30, "markdown"}) {
		t.Fatalf("config symlink: Load = %+v, %v", got, err)
	}
}

func TestLoadUnreadableConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, filename)
	writeFile(t, dir, filename, "minAgeDays: 30")
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(path); err == nil {
		t.Skip("current user can read files with zero mode")
	}
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "cannot read") {
		t.Fatalf("unreadable config: %v", err)
	}
}

func TestLoadStopsAtNearestGitBoundary(t *testing.T) {
	outer := t.TempDir()
	inner := filepath.Join(outer, "nested")
	cwd := filepath.Join(inner, "pkg")
	if err := os.MkdirAll(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(outer, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, outer, filename, "minAgeDays: 99")
	writeFile(t, inner, ".git", "gitdir: ../control")
	if got, err := Load(cwd); err != nil || got != (Defaults{14, "markdown"}) {
		t.Fatalf("nested Git boundary: Load = %+v, %v", got, err)
	}
}

func TestLoadReportsUnreadableGitBoundary(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink(".git", filepath.Join(dir, ".git")); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlinks unavailable: %v", err)
		}
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil || err.Error() != "cannot inspect Git boundary" {
		t.Fatalf("invalid Git boundary: %v", err)
	}
}
