package install

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/flarebyte/gh-dependency-pulse/internal/listing"
)

func runSwift(ctx context.Context, executable, name, version string, stdin io.Reader, stdout, stderr io.Writer) int {
	dir, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(stderr, "Could not identify the Swift package directory.")
		return 1
	}
	lockPath := filepath.Join(dir, ".dependency-pulse-swift.lock")
	lock, err := os.OpenFile(lockPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		fmt.Fprintln(stderr, "Could not acquire the Swift installation lock.")
		return 1
	}
	defer os.Remove(lockPath)
	defer lock.Close()

	edit, err := listing.PlanSwiftEdit(dir, name, version)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err := swiftResolutionPreflight(dir); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if ctx.Err() != nil {
		fmt.Fprintln(stderr, "Installation cancelled.")
		return 1
	}
	var undo func() error
	if edit.After != nil {
		undo, err = applyManifestEdit(dir, edit.File, edit.Before, edit.After)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	code, started := runNative(ctx, executable, []string{"package", "resolve"}, "SwiftPM", stdin, stdout, stderr)
	if !started && undo != nil && undo() != nil {
		fmt.Fprintln(stderr, "Could not restore Package.swift. Inspect the working tree.")
	}
	if code != 0 {
		return code
	}
	if !listing.VerifySwiftPin(dir, name, version) {
		fmt.Fprintln(stderr, "Package.resolved does not contain the exact checked Swift dependency.")
		return 1
	}
	return 0
}

func swiftResolutionPreflight(dir string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return errors.New("Could not identify the SwiftPM user configuration directory.")
	}
	for _, path := range []string{
		filepath.Join(dir, ".swiftpm", "configuration", "mirrors.json"),
		filepath.Join(dir, ".swiftpm", "config"),
		filepath.Join(home, ".swiftpm", "configuration", "mirrors.json"),
		filepath.Join(home, "Library", "org.swift.swiftpm", "configuration", "mirrors.json"),
	} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			return errors.New("Swift installation requires a configuration without SwiftPM mirrors.")
		}
	}
	info, err := os.Lstat(filepath.Join(dir, "Package.resolved"))
	if !os.IsNotExist(err) && (err != nil || !info.Mode().IsRegular()) {
		return errors.New("Expected Package.resolved to be a local regular file.")
	}
	return nil
}
