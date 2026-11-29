package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const swiftInstallURL = "https://github.com/apple/swift-sample"

const swiftInstallManifest = `// swift-tools-version: 5.9
import PackageDescription
let package = Package(
    name: "Fixture",
    dependencies: [/* keep */],
    targets: []
)
`

func TestSwiftInstallResolvesCheckedPin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture uses a POSIX executable stub")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	home := t.TempDir()
	t.Setenv("HOME", home)
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	writeListFixture(t, dir, "Package.swift", swiftInstallManifest)
	swift := filepath.Join(bin, "swift")
	var previous []byte
	for _, tc := range []struct {
		selector, pin, nativeExit string
		want                      int
	}{
		{"swift", "1.2.3", "0", 0},
		{"swiftpm", "1.3.0", "0", 1},
		{"spm", "1.2.3", "7", 7},
	} {
		stub := `#!/bin/sh
[ "$#" = 2 ] && [ "$1" = package ] && [ "$2" = resolve ] || exit 98
/usr/bin/grep -Fq '.package(url: "https://github.com/apple/swift-sample", exact: "1.2.3")' Package.swift || exit 99
IFS= read -r line
printf '%s\n' "$line"
printf 'native stderr\n' >&2
printf '%s' '{"version":3,"pins":[{"identity":"swift-sample","kind":"remoteSourceControl","location":"https://GitHub.com/Apple/Swift-Sample.git","state":{"version":"` + tc.pin + `","revision":"1111111111111111111111111111111111111111"}}]}' > Package.resolved
exit ` + tc.nativeExit + "\n"
		if err := os.WriteFile(swift, []byte(stub), 0700); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		var calls []string
		transport := swiftCheckTransport(t, "1.2.3", "2025-01-01T00:00:00Z", &calls, nil)
		args := []string{"install", tc.selector, "https://GitHub.com/Apple/Swift-Sample.git/", "--version", "1.2.3"}
		code := run(context.Background(), args, strings.NewReader("native stdout\n"), &stdout, &stderr, transport, listCheckClock)
		if code != tc.want || stdout.String() != "native stdout\n" ||
			!strings.HasPrefix(stderr.String(), "native stderr\n") ||
			strings.Contains(stderr.String(), "does not contain the exact checked") != (tc.pin != "1.2.3") ||
			strings.Count(strings.Join(calls, "\n"), "/v1/query") != 1 {
			t.Fatalf("selector=%s code=%d stdout=%q stderr=%q requests=%v", tc.selector, code, &stdout, &stderr, calls)
		}
		body, err := os.ReadFile("Package.swift")
		if err != nil || !bytes.Contains(body, []byte("/* keep */")) || bytes.Count(body, []byte(swiftInstallURL)) != 1 {
			t.Fatalf("edited manifest=%q err=%v", body, err)
		}
		if previous != nil && !bytes.Equal(previous, body) {
			t.Fatalf("reinstall modified the exact declaration: %q", body)
		}
		previous = body
	}
}

func TestSwiftInstallPreflightLeavesManifestUntouched(t *testing.T) {
	for _, tc := range []struct {
		name, publication, manifest, diagnostic string
		path, mirror                            bool
	}{
		{"blocked", "", swiftInstallManifest, "Age", false, false},
		{"missing host", "2025-01-01T00:00:00Z", swiftInstallManifest, "macOS:", false, false},
		{"computed manifest", "2025-01-01T00:00:00Z", swiftInstallManifest + "\npackage.dependencies = []\n", "Package.swift", true, false},
		{"mirror", "2025-01-01T00:00:00Z", swiftInstallManifest, "mirrors", true, true},
		{"failed startup", "2025-01-01T00:00:00Z", swiftInstallManifest, "Could not run SwiftPM", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			t.Setenv("HOME", t.TempDir())
			t.Setenv("PATH", "")
			if tc.path {
				if runtime.GOOS == "windows" {
					t.Skip("the fixture uses a POSIX executable stub")
				}
				bin := t.TempDir()
				t.Setenv("PATH", bin)
				script := "#!/bin/sh\nexit 99\n"
				if tc.name == "failed startup" {
					script = "#!/nonexistent-swift-fixture-interpreter\n"
				}
				if err := os.WriteFile(filepath.Join(bin, "swift"), []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if tc.mirror {
				if err := os.MkdirAll(".swiftpm/configuration", 0700); err != nil {
					t.Fatal(err)
				}
				writeListFixture(t, dir, ".swiftpm/configuration/mirrors.json", "{}")
			}
			writeListFixture(t, dir, "Package.swift", tc.manifest)
			var calls []string
			transport := swiftCheckTransport(t, "1.2.3", tc.publication, &calls, nil)
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), []string{"install", "swift", swiftInstallURL, "--version", "1.2.3"},
				nil, &stdout, &stderr, transport, listCheckClock)
			body, err := os.ReadFile("Package.swift")
			if code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), tc.diagnostic) ||
				(tc.name == "missing host" && !strings.Contains(stderr.String(), "https://www.swift.org/install/macos/")) ||
				(tc.name == "blocked" && strings.Contains(stderr.String(), "PATH")) || err != nil || string(body) != tc.manifest {
				t.Fatalf("code=%d stdout=%q stderr=%q manifest=%q err=%v", code, &stdout, &stderr, body, err)
			}
		})
	}
}
