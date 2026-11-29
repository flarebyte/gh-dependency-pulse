package listing

import (
	"reflect"
	"strings"
	"testing"
)

func TestSwiftParsesOnlyDirectDependencies(t *testing.T) {
	source := `// swift-tools-version: 6.0
import PackageDescription
let help = #"let package = Package(dependencies: [.package(url: "unrelated", exact: "1.0.0")])"#
let help2 = """
let package = Package(dependencies: [.package(path: "fake")])
"""
/* outer
  /* nested */ let package = Package(dependencies: [.package(path: "fake")])
*/
let package: PackageDescription.Package = PackageDescription.Package(
  name: "Fixture",
  products: [.library(name: "Foo", targets: ["Fixture"])],
  dependencies: [
    .package(name: "Explicit", url: "https://github.com/owner/explicit", exact: "1.2.3"),
    .package(url: #"https://github.com/owner/compatible"#, from: "1.0.0"),
    .package(url: "https://github.com/owner/range", "1.0.0"..<"2.0.0"),
    Package.Dependency.package(url: "https://github.com/owner/minor", .upToNextMinor(from: "1.2.3")),
    .package(url: "https://github.com/owner/major", .upToNextMajor(from: "1.2.3")),
    .package(url: "https://github.com/owner/closed", "1.0.0"..."2.0.0"),
    .package(url: "https://github.com/owner/old", .exact("1.2.3")),
    .package(url: "https://github.com/owner/unpinned", branch: "secret-branch"),
    .package(url: "https://github.com/owner/oldbranch", .branch("private-branch")),
    .package(url: "https://github.com/owner/revision", revision: "private-sha"),
    .package(id: "private.registry", from: "1.0.0"),
    .package(path: "../private/path"),
  ],
  targets: [.target(name: "Fixture", dependencies: [.product(name: "Thing", package: "same-package")])]
)`
	rows, complete, err := parseSwiftDeclarations([]byte(source))
	want := []swiftDeclaration{
		{URL: "https://github.com/owner/explicit", Name: "Explicit", Requirement: "1.2.3", Kind: "exact"},
		{URL: "https://github.com/owner/compatible", Requirement: "1.0.0", Kind: "from"},
		{URL: "https://github.com/owner/range", Requirement: "1.0.0..<2.0.0", Kind: "range"},
		{URL: "https://github.com/owner/minor", Requirement: "1.2.3", Kind: "upToNextMinor"},
		{URL: "https://github.com/owner/major", Requirement: "1.2.3", Kind: "upToNextMajor"},
		{URL: "https://github.com/owner/closed", Requirement: "1.0.0...2.0.0", Kind: "range"},
		{URL: "https://github.com/owner/old", Requirement: "1.2.3", Kind: "exact"},
		{URL: "https://github.com/owner/unpinned", Unsupported: true},
		{URL: "https://github.com/owner/oldbranch", Requirement: "branch", Kind: "branch", Unsupported: true},
		{URL: "https://github.com/owner/revision", Unsupported: true},
		{Requirement: "1.0.0", Kind: "from", Unsupported: true},
		{Unsupported: true},
	}
	if err != nil || !complete || !reflect.DeepEqual(want, rows) {
		t.Fatalf("rows=%+v complete=%t error=%v", rows, complete, err)
	}
}

func TestSwiftPreservesReadableRowsForComputedDependencies(t *testing.T) {
	source := `let package = Package(dependencies: [
 .package(url: "https://github.com/owner/dynamic", exact: release),
 .package(url: "\(prefix + "github.com")/owner/repo", from: "1.0.0"),
 makeDependency(),
 .package(url: "https://github.com/owner/stable", exact: "2.0.0"),
])`
	rows, complete, err := parseSwiftDeclarations([]byte(source))
	if err != nil || complete || len(rows) != 4 || rows[0].URL == "" || !rows[0].Computed ||
		!rows[1].Computed || rows[1].URL != "" || !rows[2].Computed || rows[3].Computed {
		t.Fatalf("rows=%+v complete=%t error=%v", rows, complete, err)
	}
}

func TestSwiftDoesNotTrustMutableOrConditionalPackage(t *testing.T) {
	for _, source := range []string{
		`let package = Package(dependencies: [.package(url: "https://github.com/owner/package", exact: "1.0.0")])
package.dependencies += more`,
		`var package = Package(dependencies: [.package(url: "https://github.com/owner/package", exact: "1.0.0")])
if debug { package.dependencies = [] }`,
		`#if os(Linux)
let package = Package(dependencies: [.package(url: "https://github.com/owner/package", exact: "1.0.0")])
#endif`,
		`let package = Package(dependencies: [.package(url: "https://github.com/owner/package", exact: "1.0.0")]).adjusted()`,
	} {
		rows, complete, err := parseSwiftDeclarations([]byte(source))
		if err != nil || complete || len(rows) != 1 || !rows[0].Computed {
			t.Fatalf("rows=%+v complete=%t error=%v", rows, complete, err)
		}
	}
}

func TestSwiftComputedRootAndEmptyPackage(t *testing.T) {
	for _, tc := range []struct {
		source   string
		complete bool
	}{
		{`let package = Package(name: "Fixture", targets: [.target(name: "Fixture", dependencies: ["Other"])])`, true},
		{`let package = Package(dependencies: [])`, true},
		{`let package = Package(dependencies: local)`, false},
		{`let package = makePackage()`, false},
		{`let package = Package(dependencies: [] + extra)`, false},
	} {
		rows, complete, err := parseSwiftDeclarations([]byte(tc.source))
		if err != nil || complete != tc.complete || len(rows) != 0 {
			t.Fatalf("source=%s rows=%+v complete=%t error=%v", tc.source, rows, complete, err)
		}
	}
}

func TestSwiftRejectsMalformedOrOverdeepSource(t *testing.T) {
	for _, source := range []string{
		"\xff",
		`let package = Package(dependencies: [}`,
		`let package = Package(dependencies: [`,
		`let string = "unterminated`,
		`let string = "text \(interpolated`,
		`/* unterminated`,
		`let regex = #/unterminated`,
		strings.Repeat("(", 257),
		strings.Repeat("#", 65),
		strings.Repeat("x ", 200001),
	} {
		if _, _, err := parseSwiftDeclarations([]byte(source)); err == nil {
			t.Fatalf("invalid manifest accepted (length %d)", len(source))
		}
	}
}

func TestSwiftPreservesPrefixOfComputedDependencyArray(t *testing.T) {
	source := `let package = Package(dependencies: [.package(url: "https://github.com/owner/visible", exact: "1.2.3")] + others)`
	rows, complete, err := parseSwiftDeclarations([]byte(source))
	if err != nil || complete || len(rows) != 1 || !rows[0].Computed || rows[0].URL != "https://github.com/owner/visible" {
		t.Fatalf("rows=%+v complete=%t error=%v", rows, complete, err)
	}
}
