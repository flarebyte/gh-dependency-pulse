package listing

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func npmFixture(t *testing.T, dir, filename, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, filename), []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func npmRow(t *testing.T, result Result, name, scope string) Row {
	t.Helper()
	for _, row := range result.Packages {
		if row.Package == name && row.Scope == scope {
			return row
		}
	}
	t.Fatalf("missing %s/%s in %+v", name, scope, result)
	return Row{}
}

func checkNPMVersion(t *testing.T, row Row, version, source string, eligible bool) {
	t.Helper()
	got := ""
	if row.Version != nil {
		got = *row.Version
	}
	if version != got || row.VersionSource != source || row.Eligible != eligible {
		t.Fatalf("row %s/%s has version %q, source %q and eligibility %t", row.Package, row.Scope, got, row.VersionSource, row.Eligible)
	}
}

func TestNPMMatchesOnlyRootLocksInEachScope(t *testing.T) {
	dir := t.TempDir()
	npmFixture(t, dir, "package.json", `{
		"name":"root", "version":"1.0.0",
		"dependencies":{"@scope/alpha":"^1.0.0","source":"https://user:secret@example.test/source.tgz","archive":"secret.tgz"},
		"devDependencies":{"@scope/alpha":"^2.0.0", "missing":"2.2.0"},
		"peerDependencies":{"peer":"1.x"},
		"optionalDependencies":{"optional":"~3.4.0"}
	}`)
	npmFixture(t, dir, "package-lock.json", `{
		"lockfileVersion":3,
		"packages":{
			"":{"name":"root","version":"1.0.0","dependencies":{"@scope/alpha":"^1.0.0","archive":"secret.tgz"},"devDependencies":{"@scope/alpha":"^2.0.0"},"optionalDependencies":{"optional":"~3.4.0"},"peerDependencies":{"peer":"1.x"}},
			"node_modules/@scope/alpha":{"version":"1.2.3","resolved":"https://registry.npmjs.org/@scope/alpha/-/alpha-1.2.3.tgz"},
			"node_modules/optional":{"version":"3.4.9"},
			"node_modules/other/node_modules/peer":{"version":"1.2.3"},
			"node_modules/other":{"version":"3.4.9"},
			"node_modules/archive":{"version":"3.4.9"},
			"node_modules/source":{"version":"2.0.0","resolved":"https://user:secret@example.test/source.tgz"}
		}
	}`)
	result, err := listNPM(dir)
	if err != nil || !result.Complete || len(result.Packages) != 7 {
		t.Fatalf("list = %+v, %v", result, err)
	}
	prod := npmRow(t, result, "@scope/alpha", "prod")
	checkNPMVersion(t, prod, "1.2.3", "locked", true)
	if prod.Requirement == nil || *prod.Requirement != "^1.0.0" || prod.NativeScope == nil || *prod.NativeScope != "dependencies" {
		t.Fatalf("missing declaration metadata: %+v", prod)
	}
	checkNPMVersion(t, npmRow(t, result, "@scope/alpha", "dev"), "", "unknown", false)
	checkNPMVersion(t, npmRow(t, result, "missing", "dev"), "2.2.0", "declared", true)
	checkNPMVersion(t, npmRow(t, result, "optional", "optional"), "3.4.9", "locked", true)
	checkNPMVersion(t, npmRow(t, result, "peer", "peer"), "", "unknown", false)
	source := npmRow(t, result, "source", "prod")
	checkNPMVersion(t, source, "", "unknown", false)
	if source.Requirement == nil || strings.Contains(*source.Requirement, "secret") {
		t.Fatalf("source requirement is not safe: %v", source.Requirement)
	}
	archive := npmRow(t, result, "archive", "prod")
	checkNPMVersion(t, archive, "", "unknown", false)
	if archive.Requirement == nil || *archive.Requirement != "[unsupported source]" {
		t.Fatalf("archive requirement is not safe: %v", archive.Requirement)
	}
}

func TestNPMSelectedLockConflictsAndShrinkwrapPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name, lock, wantVersion, source string
		complete                        bool
	}{
		{"shrinkwrap preferred", `{"packages":{"":{"dependencies":{"alpha":"^1.0.0"}},"node_modules/alpha":{"version":"1.2.0"}}}`, "1.2.0", "locked", true},
		{"stale root requirement", `{"packages":{"":{"dependencies":{"alpha":"^0.0.0"}},"node_modules/alpha":{"version":"1.7.0"}}}`, "", "unknown", true},
		{"stale root project", `{"name":"wrong","packages":{"":{"dependencies":{"alpha":"^1.0.0"}},"node_modules/alpha":{"version":"1.7.0"}}}`, "", "unknown", true},
		{"missing root entry", `{"packages":{"node_modules/alpha":{"version":"1.7.0"}}}`, "", "unknown", false},
		{"malformed root dependency group", `{"packages":{"":{"dependencies":[]},"node_modules/alpha":{"version":"1.7.0"}}}`, "", "unknown", false},
		{"malformed legacy group", `{"lockfileVersion":1,"dependencies":[]}`, "", "unknown", false},
		{"invalid lock version", `{"packages":{"":{"dependencies":{"alpha":"^1.0.0"}},"node_modules/alpha":{"version":"latest"}}}`, "", "unknown", true},
		{"invalid lock entry", `{"packages":{"":{"dependencies":{"alpha":"^1.0.0"}},"node_modules/alpha":[]}}`, "", "unknown", true},
		{"linked source", `{"packages":{"":{"dependencies":{"alpha":"^1.0.0"}},"node_modules/alpha":{"version":"1.7.0","link":true}}}`, "", "unknown", true},
		{"custom registry", `{"packages":{"":{"dependencies":{"alpha":"^1.0.0"}},"node_modules/alpha":{"version":"1.7.0","resolved":"https://example.test/alpha/-/alpha-1.7.0.tgz"}}}`, "", "unknown", true},
		{"tarball identity mismatch", `{"packages":{"":{"dependencies":{"alpha":"^1.0.0"}},"node_modules/alpha":{"version":"1.7.0","resolved":"https://registry.npmjs.org/beta/-/beta-1.7.0.tgz"}}}`, "", "unknown", true},
		{"alias identity", `{"packages":{"":{"dependencies":{"alpha":"^1.0.0"}},"node_modules/alpha":{"version":"1.7.0","name":"beta"}}}`, "", "unknown", true},
		{"duplicate node", `{"packages":{"":{"dependencies":{"alpha":"^1.0.0"}},"node_modules/alpha":{"version":"1.7.0"},"node_modules/alpha":{"version":"1.8.0"}}}`, "", "unknown", false},
		{"invalid companion", `null`, "", "unknown", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			npmFixture(t, dir, "package.json", `{"name":"root","dependencies":{"alpha":"^1.0.0","exact":"1.0.0"}}`)
			npmFixture(t, dir, "package-lock.json", `{"packages":{"":{"dependencies":{"alpha":"^1.0.0"}},"node_modules/alpha":{"version":"1.9.0"}}}`)
			npmFixture(t, dir, "npm-shrinkwrap.json", tc.lock)
			result, err := listNPM(dir)
			if err != nil || result.Complete != tc.complete || len(result.Packages) != 2 {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			checkNPMVersion(t, npmRow(t, result, "alpha", "prod"), tc.wantVersion, tc.source, tc.wantVersion != "")
			if !tc.complete {
				checkNPMVersion(t, npmRow(t, result, "exact", "prod"), "", "unknown", false)
				if len(result.Warnings) == 0 || !strings.Contains(result.Warnings[0], "npm-shrinkwrap.json") {
					t.Fatalf("missing selected-lock warning: %+v", result.Warnings)
				}
			}
		})
	}
}

func TestNPMV1DoesNotInferDirectProvenance(t *testing.T) {
	dir := t.TempDir()
	npmFixture(t, dir, "package.json", `{"dependencies":{"range":"^1.0.0","exact":"1.0.0","stale":"1.0.0"}}`)
	npmFixture(t, dir, "package-lock.json", `{"lockfileVersion":1,"dependencies":{"range":{"version":"1.2.0"},"exact":{"version":"1.0.0"},"stale":{"version":"2.0.0"},"transitive":{"version":"1.0.0"}}}`)
	result, err := listNPM(dir)
	if err != nil || !result.Complete || len(result.Packages) != 3 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	checkNPMVersion(t, npmRow(t, result, "range", "prod"), "", "unknown", false)
	checkNPMVersion(t, npmRow(t, result, "exact", "prod"), "1.0.0", "declared", true)
	checkNPMVersion(t, npmRow(t, result, "stale", "prod"), "", "unknown", false)
}

func TestNPMPrimaryAndPartialManifest(t *testing.T) {
	dir := t.TempDir()
	if _, err := listNPM(dir); err == nil {
		t.Fatal("accepted missing manifest")
	}
	for _, content := range []string{`null`, `{}[]`, `{"dependencies":{}}`, `{"name":"a","name":"b"}`} {
		npmFixture(t, dir, "package.json", content)
		result, err := listNPM(dir)
		if content == `{"dependencies":{}}` {
			if err != nil || !result.Complete || len(result.Packages) != 0 {
				t.Fatalf("empty result=%+v err=%v", result, err)
			}
		} else if err == nil {
			t.Errorf("accepted invalid primary %q", content)
		}
	}
	npmFixture(t, dir, "package.json", `{"dependencies":{"alpha":42,"beta":"1.2.3"},"devDependencies":[]}`)
	result, err := listNPM(dir)
	if err != nil || result.Complete || len(result.Packages) != 2 || len(result.Warnings) != 2 {
		t.Fatalf("partial result=%+v err=%v", result, err)
	}
	checkNPMVersion(t, npmRow(t, result, "alpha", "prod"), "", "unknown", false)
	checkNPMVersion(t, npmRow(t, result, "beta", "prod"), "1.2.3", "declared", true)
}

func TestNPMRequirementMatches(t *testing.T) {
	for _, tc := range []struct {
		requirement, version string
		want                 bool
	}{
		{"^1.2.3", "1.9.0", true},
		{"^1.2.3", "2.0.0", false},
		{"^0.2.3", "0.3.0", false},
		{"^0.0.3", "0.0.4", false},
		{"~1.2.3", "1.2.4", true},
		{"~1.2.3", "1.3.0", false},
		{"~1.2.3", "1.2.2", false},
		{"1.x", "1.2.3", true},
		{"1.x.3", "1.2.3", false},
		{"1.2", "1.2.3+build", true},
		{"*", "1.2.3", true},
		{"", "1.2.3", true},
		{"*", "1.2.3-beta", false},
		{"1.2.3-beta", "1.2.3-beta", true},
		{"latest", "1.2.3", true},
		{"v1.2.3", "1.2.3", true},
		{"v1.2.3", "2.0.0", false},
		{"v1.2", "1.2.3", true},
		{"v1.2", "1.3.0", false},
		{"x.x", "1.0.0", true},
		{"x.1", "1.0.0", false},
		{"= 1.2.3", "1.2.3", true},
		{"< 2.0.0", "1.2.3", true},
		{">1.0.0 <=2.0.0", "2.0.0", true},
		{"1.0.0 - 1.9.9", "1.9.9", false},
		{"1.99999999999999999999999999999", "1.0.0", false},
		{"^1.x.3", "1.0.0", false},
		{"~", "1.0.0", false},
		{"^0.0", "0.0.8", true},
		{"^0.0", "0.1.0", false},
		{"^0", "0.3.0", true},
		{"~1", "1.9.0", true},
		{"file:../alpha", "1.2.3", false},
		{"^1.0.0 || ^2.0.0", "2.1.0", true},
		{"^1.0.0 || unknown", "1.2.3", false},
		{">=1.0.0 <2.0.0", "1.2.0", true},
		{">=1.0.0 <2.0.0", "2.0.0", false},
	} {
		if got := npmRequirementMatches(tc.requirement, tc.version); got != tc.want {
			t.Errorf("npmRequirementMatches(%q, %q) = %t, want %t", tc.requirement, tc.version, got, tc.want)
		}
	}
}
