package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/flarebyte/gh-dependency-pulse/internal/listing"
)

func TestOfflineListMixedProject(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "child")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	writeListFixture(t, root, ".gh-dependency-pulse.cue", `format: "json"`)
	writeListFixture(t, root, "package.json", `{"dependencies":{"ancestor":"1.0.0"}}`)
	writeListFixture(t, root, "go.mod", "module example.com/root\nrequire example.com/ancestor v1.0.0\n")
	writeListFixture(t, child, "package.json", `{
		"dependencies":{"zeta":"^2.0.0 || ^3.0.0","alpha":"1.2.3","external":"git+https://user:secret@example.test/secret-path"},
		"devDependencies":{"alpha":"1.2.3"}
	}`)
	writeListFixture(t, child, "go.mod", "module example.com/child\nrequire example.com/direct v1.2.3\nrequire example.com/indirect v1.0.0 // indirect\n")
	writeListFixture(t, child, "go.sum", "unreadable as go.sum")
	t.Chdir(child)
	transport := offlineListTransport(t)
	t.Setenv("PATH", "")

	got := listJSON(t, transport, "typescript")
	if got.Ecosystem != "npm" || got.Manifest != "package.json" || !got.Complete ||
		!reflect.DeepEqual(listPackages(got), []string{"alpha", "alpha", "external", "zeta"}) {
		t.Fatalf("npm result = %+v", got)
	}
	if got.Packages[0].Scope != "dev" || *got.Packages[0].NativeScope != "devDependencies" ||
		got.Packages[1].Scope != "prod" || *got.Packages[1].Version != "1.2.3" ||
		got.Packages[1].VersionSource != "declared" || got.Packages[2].Version != nil ||
		*got.Packages[2].Requirement != "[unsupported source]" {
		t.Fatalf("npm rows = %+v", got.Packages)
	}
	for _, format := range []string{"markdown", "table"} {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"list", "npm", "--format", format}, nil, &stdout, &stderr, transport, time.Now)
		out := stdout.String()
		needle := "^2.0.0 || ^3.0.0"
		if format == "markdown" {
			needle = escapeMarkdown(needle)
		}
		if code != 0 || stderr.Len() != 0 || !strings.Contains(out, needle) ||
			!strings.Contains(out, "devDependencies") || !strings.Contains(out, "—") || strings.Contains(out, "secret") {
			t.Fatalf("%s exit=%d stdout=%q stderr=%q", format, code, out, stderr.String())
		}
	}
	got = listJSON(t, transport, "golang")
	if got.Ecosystem != "go" || got.Manifest != "go.mod" || !got.Complete ||
		!reflect.DeepEqual(listPackages(got), []string{"example.com/direct"}) ||
		got.Packages[0].NativeScope != nil || got.Packages[0].Scope != "unknown" {
		t.Fatalf("Go result = %+v", got)
	}
	if cwd, err := os.Getwd(); err != nil || cwd != child {
		// Temp locations may be symlinked (for example, /var on macOS).
		sameDirectory, _ := filepath.EvalSymlinks(child)
		if err != nil || cwd != sameDirectory {
			t.Fatalf("listing changed cwd: %s, %v", cwd, err)
		}
	}
}

func TestListEmptyPartialAndInvalidOutcomes(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	transport := offlineListTransport(t)
	for _, fixture := range []struct {
		src, format, fragment string
		code                  int
	}{
		{"{}", "json", `"warnings":[],"packages":[]`, 0},
		{`{"dependencies":{"ok":"1.2.3"},"devDependencies":[]}`, "json", `"complete":false`, 1},
		{`{"dependencies":{"ok":"1.2.3"},"devDependencies":[]}`, "table", "Partial listing.", 1},
		{"[]", "json", "", 2},
	} {
		writeListFixture(t, dir, "package.json", fixture.src)
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"list", "npm", "--format", fixture.format}, nil, &stdout, &stderr, transport, time.Now)
		if code != fixture.code || !strings.Contains(stdout.String(), fixture.fragment) ||
			(code == 2 && (stdout.Len() != 0 || stderr.Len() == 0)) || (code < 2 && stderr.Len() != 0) {
			t.Fatalf("%s exit=%d stdout=%q stderr=%q", fixture.src, code, stdout.String(), stderr.String())
		}
	}
	if code := run(context.Background(), []string{"list", "npm"}, nil, failingWriter{}, &bytes.Buffer{}, transport, time.Now); code != 2 {
		t.Fatalf("invalid manifest must fail before writing: %d", code)
	}
	writeListFixture(t, dir, "package.json", "{}")
	if code := run(context.Background(), []string{"list", "npm"}, nil, failingWriter{}, &bytes.Buffer{}, transport, time.Now); code != 1 {
		t.Fatalf("output failure exit = %d", code)
	}
}

func TestListRejectsInvalidUsageAndMissingLocalManifest(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "child")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	writeListFixture(t, root, "package.json", "{}")
	writeListFixture(t, child, "go.mod", "module example.com/local\n")
	t.Chdir(child)
	transport := offlineListTransport(t)
	for _, args := range [][]string{
		{"list"}, {"list", "npm", "go"}, {"list", "npm"}, {"list", "gradle"},
		{"list", "go", "--format", "yaml"}, {"list", "go", "--min-age-days", "0"},
		{"list", "go", "--check", "--min-age-days", "-1"}, {"check", "npm", "example", "--format", "table"},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(context.Background(), args, nil, &stdout, &stderr, transport, time.Now); code != 2 ||
			stdout.Len() != 0 || stderr.Len() == 0 {
			t.Fatalf("args=%v exit=%d stdout=%q stderr=%q", args, code, stdout.String(), stderr.String())
		}
	}
	writeListFixture(t, child, ".gh-dependency-pulse.cue", `format: "table"`)
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"list", "go", "--format", "table"}, nil, &stdout, &stderr, transport, time.Now); code != 2 ||
		stdout.Len() != 0 || !strings.Contains(stderr.String(), ".gh-dependency-pulse.cue") {
		t.Fatalf("invalid config exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run(context.Background(), []string{"list", "--help"}, nil, &stdout, &stderr, transport, time.Now); code != 0 ||
		!strings.Contains(stdout.String(), "Usage:") || stderr.Len() != 0 {
		t.Fatalf("list help exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func TestListRejectsExternalPrimaryLink(t *testing.T) {
	dir := t.TempDir()
	external := t.TempDir()
	writeListFixture(t, external, "package.json", `{"dependencies":{"outside":"1.0.0"}}`)
	if err := os.Symlink(filepath.Join(external, "package.json"), filepath.Join(dir, "package.json")); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlinks unavailable: %v", err)
		}
		t.Fatal(err)
	}
	t.Chdir(dir)
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"list", "npm", "--format", "json"}, nil, &stdout, &stderr, offlineListTransport(t), time.Now)
	if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "package.json") || strings.Contains(stderr.String(), external) {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func offlineListTransport(t *testing.T) fixtureTransport {
	t.Helper()
	return func(*http.Request) (*http.Response, error) {
		t.Fatal("offline list called a provider")
		return nil, nil
	}
}

func listJSON(t *testing.T, transport fixtureTransport, selector string) listing.Result {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"list", selector}, nil, &stdout, &stderr, transport, time.Now)
	var result listing.Result
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil || code != 0 || stderr.Len() != 0 {
		t.Fatalf("exit=%d stdout=%q stderr=%q JSON error=%v", code, stdout.String(), stderr.String(), err)
	}
	return result
}

func listPackages(result listing.Result) []string {
	names := make([]string, 0, len(result.Packages))
	for _, row := range result.Packages {
		names = append(names, row.Package)
	}
	return names
}

func writeListFixture(t *testing.T, dir, file, src string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, file), []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestListTOMLAdaptersSelectLocalInputs(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "local")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	writeListFixture(t, root, "uv.lock", "not TOML")
	writeListFixture(t, root, "Cargo.lock", "not TOML")
	writeListFixture(t, dir, ".gh-dependency-pulse.cue", `format: "json"`)
	writeListFixture(t, dir, "package.json", "not JSON")
	writeListFixture(t, dir, "go.mod", "not a module")
	writeListFixture(t, dir, "pyproject.toml", `[project]
name = "test-project"
dependencies = ["Typing_Extensions==4.12.2"]
[project.optional-dependencies]
docs = ["sphinx>=7"]
[dependency-groups]
test = ["pytest==8.3.2"]
`)
	writeListFixture(t, dir, "Cargo.toml", `[package]
name = "test-project"
version = "1.0.0"
[dependencies]
serde_json = "=1.0.140"
[build-dependencies]
cc = ">=1.2, <2"
[target.'cfg(unix)'.dependencies]
libc = { version = "=0.2.172", optional = true }
`)
	t.Chdir(dir)
	t.Setenv("PATH", "")
	transport := offlineListTransport(t)
	for _, tc := range []struct {
		aliases                   []string
		ecosystem, manifest       string
		names                     []string
		pinnedName, pinnedVersion string
	}{
		{[]string{"pypi", "python", "py", "uv"}, "pypi", "pyproject.toml",
			[]string{"pytest", "sphinx", "typing-extensions"}, "typing-extensions", "4.12.2"},
		{[]string{"cargo", "rust"}, "cargo", "Cargo.toml",
			[]string{"cc", "libc", "serde_json"}, "serde_json", "1.0.140"},
	} {
		for _, alias := range tc.aliases {
			got := listJSON(t, transport, alias)
			if got.Ecosystem != tc.ecosystem || got.Manifest != tc.manifest || !got.Complete ||
				!reflect.DeepEqual(listPackages(got), tc.names) {
				t.Fatalf("alias %q listing = %+v", alias, got)
			}
			if tc.ecosystem == "cargo" && (got.Packages[0].Requirement == nil || *got.Packages[0].Requirement != ">=1.2, <2") {
				t.Fatalf("Cargo comparator requirement was not preserved: %+v", got.Packages[0])
			}
			pin := got.Packages[len(got.Packages)-1]
			if pin.Package != tc.pinnedName || pin.Version == nil || *pin.Version != tc.pinnedVersion || pin.VersionSource != "declared" {
				t.Fatalf("alias %q missing declared pin %+v", alias, pin)
			}
		}
		for _, format := range []string{"markdown", "table"} {
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), []string{"list", tc.aliases[0], "--format", format}, nil,
				&stdout, &stderr, transport, time.Now)
			if code != 0 || stderr.Len() != 0 || !strings.Contains(stdout.String(), "declared") ||
				!strings.Contains(stdout.String(), "—") {
				t.Fatalf("%s %s exit=%d stdout=%s stderr=%s", tc.ecosystem, format, code, &stdout, &stderr)
			}
		}
	}
}
