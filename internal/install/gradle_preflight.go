package install

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const maxGradleInput = 10 << 20

func gradlePreflight(ctx context.Context, dir string) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", errors.New("Could not open the Gradle project directory.")
	}
	defer root.Close()

	const launcher = "gradlew"
	wrapperPaths := []string{launcher, "gradle/wrapper/gradle-wrapper.jar", "gradle/wrapper/gradle-wrapper.properties"}
	for _, wrapperDir := range []string{"gradle", "gradle/wrapper"} {
		fi, err := root.Lstat(filepath.FromSlash(wrapperDir))
		if err != nil || !fi.IsDir() {
			return "", fmt.Errorf("Required Gradle wrapper directory %s is missing or linked.", wrapperDir)
		}
	}
	path := filepath.Join(dir, launcher)
	if _, err := exec.LookPath(path); err != nil {
		return "", errors.New("An executable ./gradlew is required.")
	}

	prefix, err := gradleGit(ctx, dir, nil, "rev-parse", "--show-prefix")
	if err != nil || len(bytes.TrimSpace(prefix)) != 0 {
		return "", errors.New("Gradle installation requires the root of a Git working tree.")
	}
	for _, name := range wrapperPaths {
		data, _, err := readGradleFile(root, name)
		if err != nil || len(data) == 0 {
			return "", fmt.Errorf("Required Gradle wrapper file %s is missing, linked or unreadable.", name)
		}
		objectID, err := gradleGit(ctx, dir, data, "hash-object", "--no-filters", "--stdin")
		if err != nil {
			return "", fmt.Errorf("Could not verify Gradle wrapper file %s.", name)
		}
		tree, err := gradleGit(ctx, dir, nil, "ls-tree", "-z", "HEAD", "--", name)
		expected := " blob " + strings.TrimSpace(string(objectID)) + "\t" + name + "\x00"
		committedExecutable := string(tree) == "100755"+expected
		committedRegular := string(tree) == "100644"+expected
		if err != nil || !(committedExecutable || name != launcher && committedRegular) {
			return "", fmt.Errorf("Gradle wrapper file %s must match its committed Git version.", name)
		}
	}
	if _, err := exec.LookPath("java"); err != nil {
		return "", errors.New("Java is required on PATH by the Gradle wrapper.")
	}
	if home := os.Getenv("JAVA_HOME"); home != "" {
		if !filepath.IsAbs(home) {
			return "", errors.New("JAVA_HOME must identify an absolute JDK directory.")
		}
		if _, err := exec.LookPath(filepath.Join(home, "bin", "java")); err != nil {
			return "", errors.New("Java is required at JAVA_HOME/bin/java.")
		}
	}
	return path, nil
}

func gradleGit(ctx context.Context, dir string, stdin []byte, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-replace-objects", "--literal-pathspecs"}, args...)...)
	cmd.Dir = dir
	for _, entry := range cmd.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if !strings.HasPrefix(key, "GIT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	return cmd.Output()
}

func readGradleFile(root *os.Root, path string) ([]byte, os.FileMode, error) {
	path = filepath.FromSlash(path)
	fi, err := root.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return nil, 0, errors.New("Expected a regular Gradle file.")
	}
	file, err := root.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(fi, opened) {
		return nil, 0, errors.New("Gradle file changed while opening it.")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxGradleInput+1))
	if err != nil || len(data) > maxGradleInput {
		return nil, 0, errors.New("Could not read a bounded Gradle file.")
	}
	return data, fi.Mode().Perm(), nil
}
