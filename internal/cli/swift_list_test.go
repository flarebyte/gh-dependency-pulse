package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/flarebyte/gh-dependency-pulse/internal/listing"
)

const swiftListManifest = `// swift-tools-version: 5.9
import PackageDescription
let package = Package(
    name: "Example",
    dependencies: [
        .package(url: "https://github.com/Apple/Swift-Sample.git", from: "1.0.0"),
        .package(name: "Local", path: "../private-local"),
    ],
    targets: [.target(name: "Example", dependencies: [
        .product(name: "Library", package: "swift-sample"),
    ])]
)
`

const swiftListResolved = `{
	"version":3,"originHash":"untrusted-opaque-value",
	"pins":[
		{"identity":"swift-sample","kind":"remoteSourceControl","location":"https://github.com/apple/swift-sample",
		 "state":{"revision":"0123456789abcdef0123456789abcdef01234567","version":"1.2.3"}},
		{"identity":"transitive","kind":"remoteSourceControl","location":"https://github.com/other/transitive",
		 "state":{"revision":"0123456789abcdef0123456789abcdef01234567","version":"2.0.0"}}
	]
}`

func TestSwiftListAliasesAndCheckedPins(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", "")
	writeListFixture(t, dir, ".gh-dependency-pulse.cue", `format: "json"`)
	writeListFixture(t, dir, "Package.swift", swiftListManifest)
	writeListFixture(t, dir, "Package.resolved", swiftListResolved)
	writeListFixture(t, dir, "pom.xml", "unrelated invalid Maven")
	for _, selector := range []string{"swift", "swiftpm", "spm"} {
		result := listJSON(t, offlineListTransport(t), selector)
		if result.Ecosystem != "swift" || result.Manifest != "Package.swift" || !result.Complete ||
			!reflect.DeepEqual(listPackages(result), []string{"Local", "https://github.com/apple/swift-sample"}) {
			t.Fatalf("%s plain result = %+v", selector, result)
		}
		pin := result.Packages[1]
		if pin.Version == nil || *pin.Version != "1.2.3" || pin.VersionSource != "locked" ||
			pin.Scope != "unknown" || pin.NativeScope != nil || pin.RowCheck != nil {
			t.Fatalf("plain pin = %+v", pin)
		}
	}
	var requests []string
	transport := swiftCheckTransport(t, "1.2.3", "2025-01-01T00:00:00Z", &requests, nil)
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"list", "swiftpm", "--check"}, nil, &stdout, &stderr, transport, listCheckClock)
	var checked listing.Result
	err := json.Unmarshal(stdout.Bytes(), &checked)
	if code != 1 || err != nil || stderr.Len() != 0 || !checked.Complete || len(checked.Packages) != 2 ||
		strings.Contains(stdout.String(), "private-local") {
		t.Fatalf("exit=%d stdout=%s stderr=%s requests=%v JSON error=%v", code, &stdout, &stderr, requests, err)
	}
	local, pinned := checked.Packages[0], checked.Packages[1]
	if local.RowCheck == nil || local.Status != "review" || !reflect.DeepEqual(local.Reasons, []string{"UNSUPPORTED_SOURCE"}) ||
		pinned.RowCheck == nil || pinned.Status != "pass" || pinned.AgeDays == nil || *pinned.AgeDays != 14 {
		t.Fatalf("local=%+v pinned=%+v", local, pinned)
	}
}

func TestSwiftListRetainsComputedPartialResult(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeListFixture(t, dir, "Package.swift", `import PackageDescription
let version = "1.2.3"
let package = Package(
    name: "Example",
    dependencies: [
        .package(url: "https://github.com/apple/swift-sample", exact: version),
    ]
)
`)
	writeListFixture(t, dir, "Package.resolved", swiftListResolved)
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"list", "swift", "--check", "--format", "json"},
		nil, &stdout, &stderr, offlineListTransport(t), time.Now)
	var checked listing.Result
	err := json.Unmarshal(stdout.Bytes(), &checked)
	if code != 1 || err != nil || checked.Complete || len(checked.Warnings) == 0 ||
		len(checked.Packages) != 1 || stderr.Len() != 0 {
		t.Fatalf("exit=%d stdout=%s stderr=%s JSON error=%v", code, &stdout, &stderr, err)
	}
	row := checked.Packages[0]
	if row.Package != "https://github.com/apple/swift-sample" || row.Version != nil ||
		row.RowCheck == nil || row.Status != "review" || !reflect.DeepEqual(row.Reasons, []string{"EXACT_VERSION_UNKNOWN"}) {
		t.Fatalf("computed row = %+v", row)
	}
}
