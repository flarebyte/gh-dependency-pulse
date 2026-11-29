package install

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/flarebyte/gh-dependency-pulse/internal/listing"
)

func (m Manager) runGradle(ctx context.Context, name, version string, stdin io.Reader, stdout, stderr io.Writer) int {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		fmt.Fprintln(stderr, "Gradle installation requires the Linux or macOS project wrapper.")
		return 1
	}
	dir, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(stderr, "Could not identify the Gradle project directory.")
		return 1
	}
	path, err := gradlePreflight(ctx, dir)
	if err != nil {
		fmt.Fprintln(stderr, err)
		m.writeGuidance(stderr)
		return 1
	}
	lockPath := filepath.Join(dir, ".dependency-pulse-gradle.lock")
	lock, err := os.OpenFile(lockPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		fmt.Fprintln(stderr, "Could not acquire the Gradle installation lock.")
		return 1
	}
	defer os.Remove(lockPath)
	defer lock.Close()

	edit, err := listing.PlanGradleEdit(dir, name, version)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if ctx.Err() != nil {
		fmt.Fprintln(stderr, "Installation cancelled.")
		return 1
	}

	script, err := writeGradleResolveScript(name, version)
	if err != nil {
		fmt.Fprintln(stderr, "Could not prepare the Gradle resolution task.")
		return 1
	}
	defer os.Remove(script)

	var undo func() error
	if edit.After != nil {
		undo, err = applyGradleEdit(dir, edit.File, edit.Before, edit.After)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	args := []string{"--no-configuration-cache", "--init-script", script, gradleResolveTask}
	code, started := runNative(ctx, path, args, "the Gradle wrapper", stdin, stdout, stderr)
	if !started && undo != nil && undo() != nil {
		fmt.Fprintln(stderr, "Could not restore the Gradle build file. Inspect the working tree.")
	}
	return code
}
