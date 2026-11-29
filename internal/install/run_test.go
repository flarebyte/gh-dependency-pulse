package install

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

const nativeFixtureVariable = "GH_DEPENDENCY_PULSE_INSTALL_FIXTURE"

type nativeInvocation struct {
	Args        []string
	Cwd         string
	Stdin       string
	Environment string
}

func TestMain(m *testing.M) {
	switch os.Getenv(nativeFixtureVariable) {
	case "record":
		cwd, err := os.Getwd()
		if err != nil {
			os.Exit(100)
		}
		stdin, err := io.ReadAll(os.Stdin)
		if err != nil {
			os.Exit(101)
		}
		invocation := nativeInvocation{os.Args[1:], cwd, string(stdin), os.Getenv("GH_DEPENDENCY_PULSE_INSTALL_ENV")}
		if err := json.NewEncoder(os.Stdout).Encode(invocation); err != nil {
			os.Exit(102)
		}
		fmt.Fprintln(os.Stderr, "native diagnostic")
		os.Exit(7)
	case "stream":
		fmt.Fprintln(os.Stdout, "ready for input")
		fmt.Fprintln(os.Stderr, "native progress")
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil {
			os.Exit(103)
		}
		fmt.Fprint(os.Stdout, line)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func setUpNative(t *testing.T, name, mode string) {
	t.Helper()
	binDir := t.TempDir()
	file, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.WriteFile(filepath.Join(binDir, name), binary, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	t.Setenv(nativeFixtureVariable, mode)
}

func TestRunPreservesArgumentsWorkingDirectoryStreamsAndStatus(t *testing.T) {
	for _, tc := range []struct {
		manager, name, version string
		args                   []string
	}{
		{"npm", "@scope/-example", "1.2.3", []string{"install", "--save-exact", "@scope/-example@1.2.3"}},
		{"cargo", "test_crate", "2.3.4", []string{"add", "test_crate@=2.3.4"}},
		{"uv", "some-package", "1.2.3rc1", []string{"add", "some-package==1.2.3rc1"}},
		{"go", "example.com/Module/v2", "v2.0.0-20240101123456-123456789abc", []string{"get", "example.com/Module/v2@v2.0.0-20240101123456-123456789abc"}},
	} {
		t.Run(tc.manager, func(t *testing.T) {
			manager, ok := Resolve(tc.manager)
			if !ok {
				t.Fatal("manager not supported")
			}
			setUpNative(t, tc.manager, "record")
			t.Chdir(t.TempDir())
			cwd, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("GH_DEPENDENCY_PULSE_INSTALL_ENV", "native fixture")
			var stdout, stderr bytes.Buffer
			exit := manager.Run(t.Context(), tc.name, tc.version, strings.NewReader("input"), &stdout, &stderr)
			var got nativeInvocation
			if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
				t.Fatalf("invalid native output %q: %v", stdout.String(), err)
			}
			want := nativeInvocation{tc.args, cwd, "input", "native fixture"}
			if !reflect.DeepEqual(got, want) || exit != 7 || stderr.String() != "native diagnostic\n" {
				t.Fatalf("got %#v, exit=%d stderr=%q; want %#v, exit=7 and original stderr", got, exit, stderr.String(), want)
			}
		})
	}
}

func TestRunStreamsWhileWaitingForInput(t *testing.T) {
	testStreamingNative(t, false)
}

func TestRunCancellation(t *testing.T) {
	testStreamingNative(t, true)
}

func testStreamingNative(t *testing.T, cancelRunning bool) {
	t.Helper()
	manager, _ := Resolve("npm")
	setUpNative(t, "npm", "stream")
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	stdinRead, stdinWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdinRead.Close()
	defer stdinWrite.Close()
	stdoutRead, stdoutWrite := io.Pipe()
	defer stdoutRead.Close()
	defer stdoutWrite.Close()
	stderrRead, stderrWrite := io.Pipe()
	defer stderrRead.Close()
	defer stderrWrite.Close()

	done := make(chan int, 1)
	go func() {
		done <- manager.Run(ctx, "example", "1.2.3", stdinRead, stdoutWrite, stderrWrite)
		_ = stdoutWrite.Close()
		_ = stderrWrite.Close()
	}()
	out := bufio.NewReader(stdoutRead)
	diagnostics := bufio.NewReader(stderrRead)
	if got := readNativeLine(t, ctx, out); got != "ready for input\n" {
		t.Fatalf("stdout before input = %q", got)
	}
	if got := readNativeLine(t, ctx, diagnostics); got != "native progress\n" {
		t.Fatalf("stderr before input = %q", got)
	}

	wantExit := 0
	if cancelRunning {
		cancel()
		wantExit = 1
		if got := readNativeLine(t, t.Context(), diagnostics); got != "Installation cancelled.\n" {
			t.Fatalf("cancellation diagnostic = %q", got)
		}
	} else {
		if _, err := stdinWrite.WriteString("confirm\n"); err != nil {
			t.Fatal(err)
		}
		if got := readNativeLine(t, ctx, out); got != "confirm\n" {
			t.Fatalf("stdout after input = %q", got)
		}
	}
	select {
	case exit := <-done:
		if exit != wantExit {
			t.Fatalf("exit = %d, want %d", exit, wantExit)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("native process did not exit")
	}
}

func readNativeLine(t *testing.T, ctx context.Context, reader *bufio.Reader) string {
	t.Helper()
	lines := make(chan string, 1)
	go func() {
		line, _ := reader.ReadString('\n')
		lines <- line
	}()
	select {
	case line := <-lines:
		return line
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	case <-time.After(8 * time.Second):
		t.Fatal("native stream blocked")
	}
	return ""
}

func TestRunReportsMissingManagerAndRejectsInvalidRelease(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	manager, _ := Resolve("npm")
	var stderr bytes.Buffer
	if exit := manager.Run(t.Context(), "example", "1.2.3", nil, io.Discard, &stderr); exit != 1 ||
		!strings.Contains(stderr.String(), "npm was not found on PATH") ||
		!strings.Contains(stderr.String(), "macOS:") || !strings.Contains(stderr.String(), "https://docs.npmjs.com/") {
		t.Fatalf("missing npm exit=%d stderr=%q", exit, stderr.String())
	}
	for _, name := range []string{"-example", "--example", "path/pkg"} {
		stderr.Reset()
		if exit := manager.Run(t.Context(), name, "1.2.3", nil, io.Discard, &stderr); exit != 1 ||
			stderr.String() != "Cannot install an invalid checked release.\n" {
			t.Fatalf("invalid package %q exit=%d stderr=%q", name, exit, stderr.String())
		}
	}
	if _, ok := Resolve("mvn"); ok {
		t.Fatal("Maven install unexpectedly supported")
	}
}

func TestWindowsLaunchArgs(t *testing.T) {
	manager, _ := Resolve("npm")
	dir := t.TempDir()
	batch := filepath.Join(dir, "npm.cmd")
	if _, _, err := manager.launchArgs("windows", batch, "example", "1.2.3"); err == nil {
		t.Fatal("accepted npm.cmd without its native launcher files")
	}
	node := filepath.Join(dir, "node.exe")
	script := filepath.Join(dir, "node_modules", "npm", "bin", "npm-cli.js")
	if err := os.MkdirAll(filepath.Dir(script), 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{node, script} {
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	path, args, err := manager.launchArgs("windows", batch, "example", "1.2.3")
	if err != nil || path != node || !reflect.DeepEqual(args, []string{script, "install", "--save-exact", "example@1.2.3"}) {
		t.Fatalf("Windows npm.cmd launch = %q %v %v", path, args, err)
	}
	path, args, err = manager.launchArgs("windows", filepath.Join(dir, "npm.exe"), "example", "1.2.3")
	if err != nil || !strings.HasSuffix(path, "npm.exe") || !reflect.DeepEqual(args, []string{"install", "--save-exact", "example@1.2.3"}) {
		t.Fatalf("Windows npm.exe launch = %q %v %v", path, args, err)
	}
	if _, _, err := manager.launchArgs("windows", filepath.Join(dir, "npm.bat"), "example", "1.2.3"); err == nil {
		t.Fatal("accepted unsupported batch launcher")
	}
}

func TestRunReportsLaunchFailure(t *testing.T) {
	dir := t.TempDir()
	name := "npm"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("invalid executable"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	manager, _ := Resolve("npm")
	var stderr bytes.Buffer
	if exit := manager.Run(t.Context(), "example", "1.2.3", nil, io.Discard, &stderr); exit != 1 ||
		!strings.Contains(stderr.String(), "Could not run npm") {
		t.Fatalf("invalid executable exit=%d stderr=%q", exit, stderr.String())
	}
}

func TestRunRejectsNoncanonicalReleaseAndCancelledContext(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	manager, _ := Resolve("uv")
	var stderr bytes.Buffer
	if exit := manager.Run(t.Context(), "example", "01.2", nil, io.Discard, &stderr); exit != 1 ||
		stderr.String() != "Cannot install an invalid checked release.\n" {
		t.Fatalf("noncanonical release exit=%d stderr=%q", exit, stderr.String())
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	stderr.Reset()
	if exit := manager.Run(ctx, "example", "1.2", nil, io.Discard, &stderr); exit != 1 ||
		stderr.String() != "Installation cancelled.\n" {
		t.Fatalf("cancelled context exit=%d stderr=%q", exit, stderr.String())
	}
}
