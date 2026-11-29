package install

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestGradlePreflightRequiresCleanCommittedWrapperAndJava(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Gradle wrapper execution requires Linux or macOS")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git is required for this fixture")
	}
	dir := t.TempDir()
	gitFixture := func(args ...string) {
		t.Helper()
		cmd := exec.Command(git, append([]string{"-c", "core.hooksPath=/dev/null", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
	gitFixture("init", "--template=")
	makeGradleFile(t, dir, "gradlew", "#!/bin/sh\nexit 21\n", 0700)
	makeGradleFile(t, dir, "gradle/wrapper/gradle-wrapper.jar", "committed test bytes", 0600)
	makeGradleFile(t, dir, "gradle/wrapper/gradle-wrapper.properties", "distributionUrl=fixture\n", 0600)
	javaHome := t.TempDir()
	makeGradleFile(t, javaHome, "bin/java", "#!/bin/sh\nexit 22\n", 0700)
	if err := os.Symlink(git, filepath.Join(javaHome, "bin", "git")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Join(javaHome, "bin"))
	t.Setenv("JAVA_HOME", javaHome)
	if _, err := gradlePreflight(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "committed Git version") {
		t.Fatalf("untracked wrapper accepted: %v", err)
	}
	gitFixture("add", "gradlew", "gradle/wrapper")
	gitFixture("-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "-m", "fixture")
	if path, err := gradlePreflight(t.Context(), dir); err != nil || path != filepath.Join(dir, "gradlew") {
		t.Fatalf("clean wrapper failed: %s, %v", path, err)
	}

	subdir := filepath.Join(dir, "nested")
	makeGradleFile(t, subdir, "gradlew", "#!/bin/sh\nexit 21\n", 0700)
	makeGradleFile(t, subdir, "gradle/wrapper/gradle-wrapper.jar", "nested", 0600)
	if _, err := gradlePreflight(t.Context(), subdir); err == nil || !strings.Contains(err.Error(), "root of a Git") {
		t.Fatalf("nested wrapper error: %v", err)
	}
	t.Setenv("JAVA_HOME", filepath.Join(javaHome, "absent"))
	if _, err := gradlePreflight(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "Java is required") {
		t.Fatalf("missing Java error: %v", err)
	}
	makeGradleFile(t, dir, "gradle/wrapper/gradle-wrapper.jar", "modified after commit", 0600)
	if _, err := gradlePreflight(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "committed Git version") {
		t.Fatalf("modified wrapper accepted: %v", err)
	}
}

func TestGradleRunRestoresEditWhenWrapperCannotStart(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("Gradle wrapper execution requires Linux or macOS")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git is required for this fixture")
	}
	const build = "plugins { kotlin(\"jvm\") version \"2.1.20\" }\n" +
		"repositories { mavenCentral() }\ndependencies {}\n"
	dir := t.TempDir()
	makeGradleFile(t, dir, "gradlew", "#!/missing-fixture-interpreter\n", 0700)
	makeGradleFile(t, dir, "gradle/wrapper/gradle-wrapper.jar", "fixture", 0600)
	makeGradleFile(t, dir, "gradle/wrapper/gradle-wrapper.properties", "distributionUrl=fixture\n", 0600)
	makeGradleFile(t, dir, "settings.gradle.kts", "rootProject.name = \"fixture\"\n", 0640)
	makeGradleFile(t, dir, "build.gradle.kts", build, 0640)
	javaHome := t.TempDir()
	makeGradleFile(t, javaHome, "bin/java", "#!/bin/sh\nexit 22\n", 0700)
	t.Setenv("JAVA_HOME", javaHome)
	t.Setenv("PATH", filepath.Join(javaHome, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, args := range [][]string{
		{"init", "--template="},
		{"add", "gradlew", "gradle/wrapper"},
		{"-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "-m", "fixture"},
	} {
		cmd := exec.Command(git, append([]string{"-c", "core.hooksPath=/dev/null", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	t.Chdir(dir)
	var stdout, stderr bytes.Buffer
	if code := (Manager{}).runGradle(t.Context(), "org.example:artifact", "1.2.3", nil, &stdout, &stderr); code != 1 {
		t.Fatalf("exit code %d; want 1, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
	if stderr.String() != "Could not run the Gradle wrapper.\n" {
		t.Fatalf("expected wrapper startup failure, got %q", stderr.String())
	}
	assertGradleEdit(t, filepath.Join(dir, "build.gradle.kts"), build)
	if _, err := os.Stat(filepath.Join(dir, ".dependency-pulse-gradle.lock")); !os.IsNotExist(err) {
		t.Fatalf("installation lock remains: %v", err)
	}
}

func TestApplyGradleEditPreservesModeAndGuardsRollback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Gradle installation requires Linux or macOS")
	}
	dir := t.TempDir()
	const name = "build.gradle.kts"
	path := filepath.Join(dir, name)
	makeGradleFile(t, dir, name, "original", 0640)
	undo, err := applyGradleEdit(dir, name, []byte("original"), []byte("edited"))
	if err != nil {
		t.Fatal(err)
	}
	assertGradleEdit(t, path, "edited")
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	assertGradleEdit(t, path, "original")
	undo, err = applyGradleEdit(dir, name, []byte("original"), []byte("edited"))
	if err != nil {
		t.Fatal(err)
	}
	makeGradleFile(t, dir, name, "concurrent", 0640)
	if err := undo(); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("rollback overwrote another change: %v", err)
	}
	assertGradleEdit(t, path, "concurrent")
}

func assertGradleEdit(t *testing.T, path, want string) {
	t.Helper()
	src, err := os.ReadFile(path)
	if err != nil || string(src) != want {
		t.Fatalf("edit = %q, %v; want %q", src, err, want)
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0640 {
		t.Fatalf("edit did not preserve file mode: %v %v", fi, err)
	}
}

func makeGradleFile(t *testing.T, dir, path, content string, mode os.FileMode) {
	t.Helper()
	file := filepath.Join(dir, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func TestWriteGradleResolveScriptUsesExactModuleAndVersion(t *testing.T) {
	path, err := writeGradleResolveScript("org.example:artifact", "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"root.tasks.register('dependencyPulseResolve')", "getByName('compileClasspath')",
		"requested.group == 'org.example'", "requested.module == 'artifact'",
		"selected.version != '1.2.3'", "!edge.constraint", "classpath.resolve()",
	} {
		if !strings.Contains(string(src), want) {
			t.Errorf("init script missing %q", want)
		}
	}
}
