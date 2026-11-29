package listing

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	swiftEditRepo    = "https://github.com/apple/swift-argument-parser"
	swiftEditVersion = "1.2.3"
	swiftEditHeader  = "// swift-tools-version: 5.6\nimport PackageDescription\n"
	swiftEditPin     = `.package(url: "https://github.com/apple/swift-argument-parser", exact: "1.2.3")`
)

func TestPlanSwiftEditPreservesManifestBytes(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
	}{
		{"empty inline", `let package = Package(name: "Example", dependencies: [])`,
			`let package = Package(name: "Example", dependencies: [` + swiftEditPin + `])`},
		{"existing inline", `let package = Package(name: "Example", dependencies: [.package(url: "https://github.com/swiftlang/swift-syntax", from: "600.0.0")])`,
			`let package = Package(name: "Example", dependencies: [` + swiftEditPin + `, .package(url: "https://github.com/swiftlang/swift-syntax", from: "600.0.0")])`},
		{"missing before targets", "let package = Package(\n    name: \"Example\",\n    targets: []\n)\n",
			"let package = Package(\n    name: \"Example\",\n    dependencies: [" + swiftEditPin + "],\n    targets: []\n)\n"},
		{"missing terminal", "let package = Package(\n    name: \"Example\"\n)\n",
			"let package = Package(\n    name: \"Example\",\n    dependencies: [" + swiftEditPin + "]\n)\n"},
		{"empty multiline", "let package = Package(\n    name: \"Example\",\n    dependencies: [\n        // keep this note\n    ]\n)\n",
			"let package = Package(\n    name: \"Example\",\n    dependencies: [\n        " + swiftEditPin + "\n        // keep this note\n    ]\n)\n"},
		{"multiline CRLF", "let package = Package(\r\n\tname: \"Example\",\r\n\tdependencies: [\r\n\t\t// existing entry\r\n\t\t.package(url: \"https://github.com/swiftlang/swift-syntax\", from: \"600.0.0\"),\r\n\t]\r\n)\r\n",
			"let package = Package(\r\n\tname: \"Example\",\r\n\tdependencies: [\r\n\t\t" + swiftEditPin + ",\r\n\t\t// existing entry\r\n\t\t.package(url: \"https://github.com/swiftlang/swift-syntax\", from: \"600.0.0\"),\r\n\t]\r\n)\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := swiftEditHeader + tc.body
			dir := swiftEditFixture(t, src)
			edit, err := PlanSwiftEdit(dir, swiftEditRepo, swiftEditVersion)
			if err != nil || edit.File != swiftManifest || string(edit.Before) != src || string(edit.After) != swiftEditHeader+tc.want {
				t.Fatalf("manifest=%q error=%v", edit.After, err)
			}
			current, err := os.ReadFile(filepath.Join(dir, swiftManifest))
			if err != nil || !bytes.Equal(current, edit.Before) {
				t.Fatalf("planner changed the project, error=%v", err)
			}
			// The resulting exact source is itself a supported, idempotent input.
			dir = swiftEditFixture(t, string(edit.After))
			next, err := PlanSwiftEdit(dir, swiftEditRepo, swiftEditVersion)
			if err != nil || next.After != nil {
				t.Fatalf("second manifest=%q error=%v", next.After, err)
			}
		})
	}
}

func TestPlanSwiftEditIdempotentRemoteSpellings(t *testing.T) {
	for _, dependency := range []string{
		swiftEditPin,
		`.package(url: "https://github.com/Apple/Swift-Argument-Parser.git", .exact("1.2.3"))`,
	} {
		source := swiftEditHeader + `let package: PackageDescription.Package = PackageDescription.Package(name: "Example", dependencies: [` + dependency + `]);`
		edit, err := PlanSwiftEdit(swiftEditFixture(t, source), swiftEditRepo, swiftEditVersion)
		if err != nil || edit.After != nil || string(edit.Before) != source {
			t.Fatalf("manifest=%q error=%v", edit.After, err)
		}
	}
}

func TestPlanSwiftEditRefusesUnsafeOrConflictingSources(t *testing.T) {
	for _, tc := range []struct {
		name, source string
	}{
		{"old manifest", strings.Replace(swiftEditHeader, "5.6", "5.5", 1) + `let package = Package(name: "Example")`},
		{"missing tools version", `import PackageDescription
let package = Package(name: "Example")`},
		{"computed array", swiftEditHeader + `let package = Package(name: "Example", dependencies: [] + extra)`},
		{"duplicate array", swiftEditHeader + `let package = Package(name: "Example", dependencies: [], dependencies: [])`},
		{"conditional", swiftEditHeader + `let package = Package(name: "Example", dependencies: [
#if os(macOS)
.package(url: "https://github.com/apple/swift-argument-parser", exact: "1.2.3")
#endif
])`},
		{"mutation", swiftEditHeader + `var package = Package(name: "Example", dependencies: [])
package.dependencies = []`},
		{"alternate URL", swiftEditHeader + `let package = Package(name: "Example", dependencies: [.package(url: "https://github.com/fork/swift-argument-parser", exact: "1.2.3")])`},
		{"alternate version", swiftEditHeader + `let package = Package(name: "Example", dependencies: [.package(url: "https://github.com/apple/swift-argument-parser", exact: "1.2.4")])`},
		{"range", swiftEditHeader + `let package = Package(name: "Example", dependencies: [.package(url: "https://github.com/apple/swift-argument-parser", from: "1.2.3")])`},
		{"duplicate identity", swiftEditHeader + `let package = Package(name: "Example", dependencies: [` + swiftEditPin + `, ` + swiftEditPin + `])`},
		{"local path", swiftEditHeader + `let package = Package(name: "Example", dependencies: [.package(path: "../swift-argument-parser")])`},
		{"branch", swiftEditHeader + `let package = Package(name: "Example", dependencies: [.package(url: "https://github.com/swiftlang/swift-syntax", branch: "main")])`},
		{"computed URL", swiftEditHeader + `let package = Package(name: "Example", dependencies: [.package(url: remote, exact: "1.2.3")])`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			edit, err := PlanSwiftEdit(swiftEditFixture(t, tc.source), swiftEditRepo, swiftEditVersion)
			if err == nil || edit.After != nil {
				t.Fatalf("manifest=%q error=%v", edit.After, err)
			}
		})
	}
}

func TestPlanSwiftEditRefusesAlternateOrSymlinkedManifest(t *testing.T) {
	src := swiftEditHeader + `let package = Package(name: "Example")`
	dir := swiftEditFixture(t, src)
	if err := os.WriteFile(filepath.Join(dir, "Package@swift-6.swift"), []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := PlanSwiftEdit(dir, swiftEditRepo, swiftEditVersion); err == nil {
		t.Fatal("accepted an alternate SwiftPM manifest")
	}
	project := t.TempDir()
	if err := os.Symlink(filepath.Join(dir, swiftManifest), filepath.Join(project, swiftManifest)); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := PlanSwiftEdit(project, swiftEditRepo, swiftEditVersion); err == nil {
		t.Fatal("accepted a symlinked SwiftPM manifest")
	}
}

func swiftEditFixture(t *testing.T, source string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, swiftManifest), []byte(source), 0644); err != nil {
		t.Fatal(err)
	}
	return dir
}
