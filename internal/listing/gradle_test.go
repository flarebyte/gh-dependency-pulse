package listing

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestReadGradleMatchesOnlyReferencedEvidence(t *testing.T) {
	dir := t.TempDir()
	writeGradleInputs(t, dir, map[string]string{
		"build.gradle.kts": `dependencies {
			implementation(libs.core.lib)
			add("custom", "org.example:custom:1.2.0")
			runtimeOnly("org.example:stale:2.0.0")
			testImplementation(libs.rich)
			api("org.example:classifier:1.0.0:sources")
		}`,
		"gradle/libs.versions.toml": `[versions]
core = "1.2.0"
[libraries]
core-lib = { module = "org.example:core", version.ref = "core" }
rich = { module = "org.example:rich", version = { strictly = "[1,2)" } }
unused = "org.example:unused:2.0.0"
`,
		"gradle.lockfile": `org.example:core:1.3.0=compileClasspath,runtimeClasspath
org.example:custom:1.2.0=custom
org.example:stale:1.9.0=runtimeClasspath
org.example:unreferenced:9.0.0=runtimeClasspath
empty=`,
	})
	result, err := Read(dir, "gradle")
	if err != nil || result.Complete || result.Ecosystem != "maven" || result.Manifest != "build.gradle.kts" || len(result.Packages) != 5 {
		t.Fatalf("result=%+v error=%v", result, err)
	}
	for i, want := range []struct {
		name, version, scope, provenance string
		eligible, unsupported            bool
	}{
		{"org.example:classifier", "", "prod", "unknown", false, true},
		{"org.example:core", "1.3.0", "prod", "locked", true, false},
		{"org.example:custom", "1.2.0", "unknown", "locked", true, false},
		{"org.example:rich", "", "dev", "unknown", false, false},
		{"org.example:stale", "", "prod", "unknown", false, false},
	} {
		row := result.Packages[i]
		if row.Package != want.name || value(row.Version) != want.version || row.Scope != want.scope ||
			row.VersionSource != want.provenance || row.Eligible != want.eligible || row.UnsupportedSource != want.unsupported {
			t.Errorf("row=%+v want=%+v", row, want)
		}
	}
}

func TestReadGradleRequiredInputErrors(t *testing.T) {
	for _, tc := range []struct {
		name, message string
		files         map[string]string
	}{
		{"missing", "was not found", nil},
		{"invalid", "invalid Gradle build file", map[string]string{"build.gradle.kts": "dependencies { implementation(\"x\""}},
		{"both", "both build.gradle.kts and build.gradle", map[string]string{"build.gradle.kts": "", "build.gradle": ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeGradleInputs(t, dir, tc.files)
			if _, err := Read(dir, "gradle"); err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("expected %q, got %v", tc.message, err)
			}
		})
	}
}

func TestReadGradleMalformedCompanionsKeepRows(t *testing.T) {
	dir := t.TempDir()
	writeGradleInputs(t, dir, map[string]string{
		"build.gradle":              `dependencies { implementation libs.core; runtimeOnly 'org.example:test:1.0.0' }`,
		"gradle/libs.versions.toml": "[versions",
		"gradle.lockfile":           "invalid lock",
	})
	result, err := Read(dir, "gradle")
	wantWarnings := []string{"Cannot use gradle/libs.versions.toml.", "Cannot use gradle.lockfile.", "Cannot identify some Gradle dependencies statically."}
	if err != nil || result.Complete || len(result.Packages) != 2 || !reflect.DeepEqual(result.Warnings, wantWarnings) {
		t.Fatalf("result=%+v error=%v", result, err)
	}
	for _, row := range result.Packages {
		if row.Eligible || row.Version != nil {
			t.Fatalf("malformed companion trusted: %+v", row)
		}
	}
}

func writeGradleInputs(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
}
