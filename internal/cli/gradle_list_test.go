package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/flarebyte/gh-dependency-pulse/internal/listing"
)

func TestGradleListSelectsDSLAndConfinedEvidence(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", "")
	transport := offlineListTransport(t)
	if err := os.Mkdir("gradle", 0700); err != nil {
		t.Fatal(err)
	}
	writeListFixture(t, dir, "gradle/libs.versions.toml", `[versions]
used = "1.0.0"
[libraries]
runtime-lib = { module = "org.example:runtime", version.ref = "used" }
unused = { module = "org.example:unused", version = "9.0.0" }
`)
	writeListFixture(t, dir, "gradle.lockfile", `org.example:runtime:1.0.0=runtimeClasspath
org.example:test:1.2.3=testRuntimeClasspath
org.example:unreferenced:9.0.0=compileClasspath
empty=`)
	writeListFixture(t, dir, "pom.xml", "invalid Maven")
	for _, tc := range []struct{ file, content string }{
		{"build.gradle.kts", `dependencies {
  runtimeOnly(libs.runtime.lib)
  testImplementation("org.example:test:1.2.3")
}
subprojects { dependencies { implementation("org.example:nested:1.0.0") } }`},
		{"build.gradle", `dependencies {
  runtimeOnly libs.runtime.lib
  testImplementation 'org.example:test:1.2.3'
}
subprojects { dependencies { implementation 'org.example:nested:1.0.0' } }`},
	} {
		t.Run(tc.file, func(t *testing.T) {
			writeListFixture(t, dir, tc.file, tc.content)
			t.Cleanup(func() {
				if err := os.Remove(filepath.Join(dir, tc.file)); err != nil {
					t.Error(err)
				}
			})
			for _, selector := range []string{"gradle", "kotlin", "kt"} {
				var stdout, stderr bytes.Buffer
				code := run(context.Background(), []string{"list", selector, "--format", "json"}, nil,
					&stdout, &stderr, transport, time.Now)
				var result listing.Result
				err := json.Unmarshal(stdout.Bytes(), &result)
				if code != 0 || err != nil || stderr.Len() != 0 || !result.Complete || result.Ecosystem != "maven" ||
					result.Manifest != tc.file || !reflect.DeepEqual(listPackages(result), []string{"org.example:runtime", "org.example:test"}) {
					t.Fatalf("selector=%s exit=%d stdout=%s stderr=%s JSON error=%v", selector, code, &stdout, &stderr, err)
				}
				for i, row := range result.Packages {
					if row.VersionSource != "locked" || row.NativeScope == nil || row.Scope != []string{"prod", "dev"}[i] {
						t.Fatalf("unexpected row: %+v", row)
					}
				}
			}
		})
	}
}

func TestGradleListAmbiguousAndComputedInputs(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	transport := offlineListTransport(t)
	writeListFixture(t, dir, "build.gradle.kts", `dependencies {
  implementation("org.example:computed:$version")
  implementation(files("local/private.jar"))
  api("org.example:literal:1.2.3")
}`)
	writeListFixture(t, dir, "build.gradle", "dependencies {}")
	var stdout, stderr bytes.Buffer
	args := []string{"list", "gradle", "--format", "json"}
	if code := run(context.Background(), args, nil, &stdout, &stderr, transport, time.Now); code != 2 ||
		stdout.Len() != 0 || !strings.Contains(stderr.String(), "both build.gradle.kts and build.gradle") {
		t.Fatalf("ambiguous Gradle files: exit=%d stdout=%s stderr=%s", code, &stdout, &stderr)
	}
	if err := os.Remove(filepath.Join(dir, "build.gradle")); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	code := run(context.Background(), args, nil, &stdout, &stderr, transport, time.Now)
	var result listing.Result
	err := json.Unmarshal(stdout.Bytes(), &result)
	if code != 1 || err != nil || result.Complete || len(result.Warnings) == 0 || stderr.Len() != 0 ||
		strings.Contains(stdout.String(), "private.jar") ||
		!reflect.DeepEqual(listPackages(result), []string{"[unsupported Gradle dependency]", "org.example:computed", "org.example:literal"}) {
		t.Fatalf("partial Gradle file: exit=%d stdout=%s stderr=%s JSON error=%v", code, &stdout, &stderr, err)
	}
	if result.Packages[1].Version != nil || result.Packages[2].VersionSource != "declared" {
		t.Fatalf("wrong computed/literal evidence: %+v", result.Packages)
	}
}

func TestCheckedGradleListRejectsUnverifiedDeclarations(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeListFixture(t, dir, "build.gradle.kts", `repositories { mavenLocal() }
dependencies { implementation("org.example:sample:1.2.3") }`)
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"list", "gradle", "--check", "--format", "json"}, nil,
		&stdout, &stderr, offlineListTransport(t), time.Now)
	var result listing.Result
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil || len(result.Packages) != 1 {
		t.Fatalf("stdout=%s JSON error=%v", &stdout, err)
	}
	row := result.Packages[0]
	if code != 1 || stderr.Len() != 0 || row.Version != nil || row.Status != "review" ||
		!reflect.DeepEqual(row.Reasons, []string{"UNSUPPORTED_SOURCE"}) {
		t.Fatalf("exit=%d stdout=%s stderr=%s", code, &stdout, &stderr)
	}
}
