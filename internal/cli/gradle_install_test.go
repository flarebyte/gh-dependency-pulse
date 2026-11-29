package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
)

const gradleInstallBuild = `plugins {
    kotlin("jvm") version "2.2.21"
}
repositories { mavenCentral() }
dependencies {
    implementation("org.example:existing:1.0.0")
}
`

func TestGradleInstallUsesOneCheckAndRetainsFailedNativeEdit(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("the Gradle install adapter uses the Unix wrapper")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is required for a committed-wrapper fixture")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("JAVA_HOME", "")
	writeListFixture(t, bin, "java", "#!/bin/sh\nexit 99\n")
	if err := os.Chmod(filepath.Join(bin, "java"), 0700); err != nil {
		t.Fatal(err)
	}
	writeListFixture(t, dir, "build.gradle.kts", gradleInstallBuild)
	writeListFixture(t, dir, "settings.gradle.kts", `rootProject.name = "fixture"`)
	if err := os.MkdirAll(filepath.Join(dir, "gradle", "wrapper"), 0700); err != nil {
		t.Fatal(err)
	}
	writeListFixture(t, dir, "gradle/wrapper/gradle-wrapper.jar", "fixture jar")
	writeListFixture(t, dir, "gradle/wrapper/gradle-wrapper.properties", "fixture properties")
	writeListFixture(t, dir, "gradlew", `#!/bin/sh
if [ "$1" != "--no-configuration-cache" ] || [ "$2" != "--init-script" ] || [ "$4" != ":dependencyPulseResolve" ]; then
  exit 90
fi
if ! /usr/bin/grep -q 'org.example' "$3" || ! /usr/bin/grep -q '3.17.0' "$3"; then
  exit 91
fi
if ! /usr/bin/grep -Fq 'implementation("org.example:sample:3.17.0!!")' build.gradle.kts; then
  exit 92
fi
IFS= read -r line
printf '%s\n' "$line"
printf 'native Gradle failure\n' >&2
exit 7
`)
	if err := os.Chmod(filepath.Join(dir, "gradlew"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "--quiet", "--template="},
		{"add", "gradlew", "gradle/wrapper/gradle-wrapper.jar", "gradle/wrapper/gradle-wrapper.properties"},
		{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "-c", "commit.gpgsign=false", "commit", "--quiet", "--no-verify", "-m", "wrapper"},
	} {
		cmd := exec.Command(git, args...)
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, output)
		}
	}
	var previous []byte
	for _, alias := range []string{"kotlin", "gradle", "kt"} {
		var stdout, stderr bytes.Buffer
		transport, paths := gradleInstallTransport(t, false)
		args := []string{"install", alias, "org.example:sample", "--version", "3.17.0"}
		code := run(context.Background(), args, strings.NewReader("input\n"), &stdout, &stderr, transport, listCheckClock)
		wantPaths := []string{"/v3/systems/MAVEN/packages/org.example:sample/versions/3.17.0", "/v1/query"}
		if code != 7 || stdout.String() != "input\n" || stderr.String() != "native Gradle failure\n" || !reflect.DeepEqual(*paths, wantPaths) {
			t.Fatalf("alias=%s code=%d stdout=%q stderr=%q paths=%v", alias, code, &stdout, &stderr, *paths)
		}
		content, err := os.ReadFile(filepath.Join(dir, "build.gradle.kts"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(string(content), `implementation("org.example:sample:3.17.0!!")`) != 1 {
			t.Fatalf("strict pin missing or repeated: %s", content)
		}
		if previous != nil && !bytes.Equal(previous, content) {
			t.Fatalf("same pin changed build bytes: %s", content)
		}
		previous = content
	}
}

func TestGradleInstallBlockedBeforePreflight(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("the Gradle install adapter uses the Unix wrapper")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", "")
	writeListFixture(t, dir, "build.gradle.kts", gradleInstallBuild)
	transport, _ := gradleInstallTransport(t, true)
	var stdout, stderr bytes.Buffer
	args := []string{"install", "kt", "org.example:sample", "--version", "3.17.0"}
	code := run(context.Background(), args, nil, &stdout, &stderr, transport, listCheckClock)
	if code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "Advisories") ||
		strings.Contains(stderr.String(), "Gradle wrapper") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, &stdout, &stderr)
	}
	content, err := os.ReadFile(filepath.Join(dir, "build.gradle.kts"))
	if err != nil || string(content) != gradleInstallBuild {
		t.Fatalf("blocked check changed manifest: %q / %v", content, err)
	}
}

func gradleInstallTransport(t *testing.T, advisory bool) (fixtureTransport, *[]string) {
	t.Helper()
	var mu sync.Mutex
	var paths []string
	transport := fixtureTransport(func(req *http.Request) (*http.Response, error) {
		path := req.URL.Path
		mu.Lock()
		paths = append(paths, path)
		mu.Unlock()
		var body string
		switch path {
		case "/v3/systems/MAVEN/packages/org.example:sample/versions/3.17.0":
			body = `{"versionKey":{"system":"MAVEN","name":"org.example:sample","version":"3.17.0"},"publishedAt":"2025-01-01T00:00:00Z"}`
		case "/v1/query":
			body = "{}"
			if advisory {
				body = `{"vulns":[{"id":"TEST-1","summary":"Fixture finding"}]}`
			}
		default:
			return nil, fmt.Errorf("unexpected request path %s", path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	return transport, &paths
}
