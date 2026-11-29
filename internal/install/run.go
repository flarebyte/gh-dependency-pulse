package install

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Run launches one installation with the version returned by a passing check.
func (m Manager) Run(ctx context.Context, name, version string, stdin io.Reader, stdout, stderr io.Writer) int {
	if !m.ValidateOperand(name) || !m.descriptor.ValidRelease(name, version) {
		fmt.Fprintln(stderr, "Cannot install an invalid checked release.")
		return 1
	}
	canonical, _ := m.descriptor.ExactVersion(version)
	if version != canonical {
		fmt.Fprintln(stderr, "Cannot install an invalid checked release.")
		return 1
	}
	if err := m.ValidateEnvironment(); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if ctx.Err() != nil {
		fmt.Fprintln(stderr, "Installation cancelled.")
		return 1
	}

	if m.executable == "gradlew" {
		return m.runGradle(ctx, name, version, stdin, stdout, stderr)
	}

	path, err := exec.LookPath(m.executable)
	if err != nil {
		fmt.Fprintf(stderr, "%s was not found on PATH.\n", m.executable)
		m.writeGuidance(stderr)
		return 1
	}
	if m.executable == "swift" {
		return runSwift(ctx, path, name, version, stdin, stdout, stderr)
	}
	executable, args, err := m.launchArgs(runtime.GOOS, path, name, version)
	if err != nil {
		fmt.Fprintln(stderr, err)
		m.writeGuidance(stderr)
		return 1
	}

	code, _ := runNative(ctx, executable, args, m.executable, stdin, stdout, stderr)
	return code
}

func runNative(ctx context.Context, executable string, args []string, label string, stdin io.Reader, stdout, stderr io.Writer) (code int, started bool) {
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	if err := cmd.Start(); err != nil {
		if ctx.Err() != nil {
			fmt.Fprintln(stderr, "Installation cancelled.")
		} else {
			fmt.Fprintf(stderr, "Could not run %s.\n", label)
		}
		return 1, false
	}
	err := cmd.Wait()
	if ctx.Err() != nil {
		fmt.Fprintln(stderr, "Installation cancelled.")
		return 1, true
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() > 0 {
			return exit.ExitCode(), true
		}
		fmt.Fprintf(stderr, "Could not run %s.\n", label)
		return 1, true
	}
	return 0, true
}

func (m Manager) writeGuidance(w io.Writer) {
	fmt.Fprintf(w, "macOS: %s\nOfficial installation: %s\n", m.setup, m.setupURL)
}

func (m Manager) launchArgs(goos, path, name, version string) (string, []string, error) {
	args := m.args(name, version)
	if goos != "windows" {
		return path, args, nil
	}
	extension := strings.ToLower(filepath.Ext(path))
	if extension != ".cmd" && extension != ".bat" {
		return path, args, nil
	}
	if m.executable != "npm" || !strings.EqualFold(filepath.Base(path), "npm.cmd") {
		return "", nil, fmt.Errorf("Cannot launch the %s batch wrapper without a shell.", m.executable)
	}

	// The standard Node.js distribution ships npm as a batch wrapper alongside
	// Node and npm-cli.js. Launch the JavaScript entry point directly.
	dir, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return "", nil, errors.New("Cannot resolve the directory containing npm.cmd.")
	}
	nodePath := filepath.Join(dir, "node.exe")
	scriptPath := filepath.Join(dir, "node_modules", "npm", "bin", "npm-cli.js")
	for _, path := range []string{nodePath, scriptPath} {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return "", nil, errors.New("npm.cmd requires node.exe and npm-cli.js in the standard Node.js layout.")
		}
	}
	return nodePath, append([]string{scriptPath}, args...), nil
}
