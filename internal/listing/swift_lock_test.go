package listing

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	swiftLockedURL   = "https://github.com/apple/swift-sample"
	swiftGitRevision = "0123456789abcdef0123456789abcdef01234567"
)

func swiftLockPin(identity, kind, location, state string) string {
	return fmt.Sprintf(`{"identity":%q,"kind":%q,"location":%q,"state":%s}`, identity, kind, location, state)
}

func swiftLockFixture(version string, pins ...string) string {
	return `{"version":` + version + `,"pins":[` + strings.Join(pins, ",") + `]}`
}

func TestSwiftResolvedSchemas(t *testing.T) {
	state := `{"version":"1.2.3","revision":"` + swiftGitRevision + `","branch":null}`
	legacy := `{"version":1,"object":{"pins":[{"package":"Sample","repositoryURL":"https://github.com/Apple/Swift-Sample.git","state":` + state + `}]}}`
	modern := swiftLockPin("swift-sample", "remoteSourceControl", "https://GitHub.com/Apple/Swift-Sample.git/", state)
	for _, fixture := range []string{legacy, swiftLockFixture("2", modern), swiftLockFixture("3", modern)} {
		lock, err := parseSwiftLock([]byte(fixture))
		if err != nil {
			t.Fatal(err)
		}
		if version, conflict, unsupported := lock.resolve(swiftLockedURL, "from", "1.0.0"); version != "1.2.3" || conflict || unsupported {
			t.Fatalf("got pin %q, conflict %t, unsupported %t", version, conflict, unsupported)
		}
	}
}

func TestSwiftResolvedRejectsConflictingPins(t *testing.T) {
	state := `{"version":"1.2.3","revision":"` + swiftGitRevision + `"}`
	valid := swiftLockPin("swift-sample", "remoteSourceControl", swiftLockedURL, state)
	mirror := strings.TrimSuffix(valid, "}") + `,"originalLocation":"https://github.com/other/private"}`
	for _, tc := range []struct {
		name                  string
		pins                  []string
		requirement           string
		version               string
		conflict, unsupported bool
	}{
		{"no pin", nil, "1.2.3", "", false, false},
		{"matching exact", []string{valid}, "1.2.3", "1.2.3", false, false},
		{"wrong exact", []string{valid}, "1.2.4", "", true, false},
		{"different source", []string{swiftLockPin("swift-sample", "remoteSourceControl", "https://github.com/other/swift-sample", state)}, "1.2.3", "", true, false},
		{"unrelated pin", []string{swiftLockPin("swift-other", "remoteSourceControl", "https://github.com/other/swift-other", state)}, "1.2.3", "", false, false},
		{"registry identity collision", []string{swiftLockPin("swift-sample", "registry", "example.swift-sample", state)}, "1.2.3", "", true, true},
		{"ambiguous identity", []string{valid, swiftLockPin("swift-sample", "remoteSourceControl", "https://github.com/other/swift-sample", state)}, "1.2.3", "", true, false},
		{"duplicate URL", []string{valid, valid}, "1.2.3", "", true, false},
		{"wrong identity", []string{swiftLockPin("other", "remoteSourceControl", swiftLockedURL, state)}, "1.2.3", "", true, false},
		{"branch", []string{swiftLockPin("swift-sample", "remoteSourceControl", swiftLockedURL, `{"branch":"main","revision":"`+swiftGitRevision+`"}`)}, "1.2.3", "", true, true},
		{"bad revision", []string{swiftLockPin("swift-sample", "remoteSourceControl", swiftLockedURL, `{"version":"1.2.3","revision":"abc"}`)}, "1.2.3", "", true, false},
		{"bad sha", []string{swiftLockPin("swift-sample", "remoteSourceControl", swiftLockedURL, strings.ReplaceAll(state, swiftGitRevision, strings.Repeat("x", 40)))}, "1.2.3", "", true, false},
		{"alternate original location", []string{mirror}, "1.2.3", "", true, true},
		{"wrong kind", []string{swiftLockPin("swift-sample", "localSourceControl", swiftLockedURL, state)}, "1.2.3", "", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lock, err := parseSwiftLock([]byte(swiftLockFixture("3", tc.pins...)))
			if err != nil {
				t.Fatal(err)
			}
			version, conflict, unsupported := lock.resolve(swiftLockedURL, "exact", tc.requirement)
			if version != tc.version || conflict != tc.conflict || unsupported != tc.unsupported {
				t.Fatalf("got pin %q, conflict %t, unsupported %t", version, conflict, unsupported)
			}
		})
	}
}

func TestSwiftResolvedRejectsMalformedLock(t *testing.T) {
	for _, fixture := range []string{
		"\xff", "{", `{"version":4,"pins":[]}`, `{"version":1}`, `{"version":3,"pins":null}`,
		`{"version":3,"pins":[null]}`, `{"version":2,"version":3,"pins":[]}`,
		swiftLockFixture("3", swiftLockPin("swift-sample", "remoteSourceControl", swiftLockedURL, `{"version":"1.2.3","version":"1.2.4"}`)),
		swiftLockFixture("3", swiftLockPin("swift-sample", "remoteSourceControl", swiftLockedURL, `null`)),
	} {
		if _, err := parseSwiftLock([]byte(fixture)); err == nil {
			t.Errorf("accepted malformed fixture %q", fixture)
		}
	}
}

func TestLoadSwiftResolved(t *testing.T) {
	dir := t.TempDir()
	if _, err := loadSwiftLock(dir); err != nil {
		t.Fatalf("absent lock: %v", err)
	}
	file := filepath.Join(dir, swiftLockfile)
	if err := os.WriteFile(file, []byte(`{"version":3,"pins":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSwiftLock(dir); err != nil {
		t.Fatalf("empty lock: %v", err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(file, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSwiftLock(dir); err == nil {
		t.Fatal("directory accepted as Package.resolved")
	}
}

func TestSwiftResolvedVersionEvidence(t *testing.T) {
	for _, tc := range []struct {
		kind, requirement, version string
		match                      bool
	}{
		{"from", "0.1.2", "0.2.0", true},
		{"from", "1.2.3", "2.0.0", false},
		{"from", "1.2.3", "1.2.2", false},
		{"upToNextMajor", "1.2.3", "1.8.0", true},
		{"upToNextMinor", "1.2.3", "1.2.4", true},
		{"upToNextMinor", "1.2.3", "1.3.0", false},
		{"range", "1.2.3 ..< 2.0.0", "1.8.0", true},
		{"range", "1.2.3..<2.0.0", "2.0.0", false},
		{"range", "1.2.3...2.0.0", "2.0.0", true},
		{"range", "1.2.3...2.0.0", "1.2.2", false},
		{"range", "1.2.3", "1.2.4", false},
		{"range", "someother...2.0.0", "1.2.4", false},
		{"branch", "main", "1.2.3", false},
		{"exact", "1.2.3-rc.1", "1.2.3-rc.1", true},
		{"from", "1.2.3-rc.1", "1.2.3", false},
		{"from", "1.2.3", "1.3.0-rc.1", false},
	} {
		if got := swiftRequirementMatches(tc.kind, tc.requirement, tc.version); got != tc.match {
			t.Errorf("swiftRequirementMatches(%q, %q, %q) = %t, want %t", tc.kind, tc.requirement, tc.version, got, tc.match)
		}
	}
}
