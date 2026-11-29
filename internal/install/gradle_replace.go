package install

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
)

func applyGradleEdit(dir, name string, before, after []byte) (func() error, error) {
	if name != "build.gradle.kts" && name != "build.gradle" {
		return nil, errors.New("Unexpected Gradle build file path.")
	}
	if err := replaceGradleFile(dir, name, before, after); err != nil {
		return nil, err
	}
	return func() error { return replaceGradleFile(dir, name, after, before) }, nil
}

func replaceGradleFile(dir, name string, expected, replacement []byte) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return errors.New("Could not open the Gradle project directory.")
	}
	defer root.Close()
	current, mode, err := readGradleFile(root, name)
	if err != nil || !bytes.Equal(current, expected) {
		return errors.New("Gradle build file changed before the edit could be applied.")
	}
	tmp, err := os.CreateTemp(dir, ".dependency-pulse-gradle-*")
	if err != nil {
		return errors.New("Could not stage the Gradle build file edit.")
	}
	staged := tmp.Name()
	defer os.Remove(staged)
	defer tmp.Close()
	if _, err := tmp.Write(replacement); err != nil {
		return errors.New("Could not stage the Gradle build file edit.")
	}
	if err := tmp.Chmod(mode); err != nil {
		return errors.New("Could not preserve the Gradle build file mode.")
	}
	if err := tmp.Close(); err != nil {
		return errors.New("Could not close the staged Gradle build file.")
	}

	current, currentMode, err := readGradleFile(root, name)
	if err != nil || !bytes.Equal(current, expected) || currentMode != mode {
		return errors.New("Gradle build file changed before the edit could be applied.")
	}
	if err := os.Rename(staged, filepath.Join(dir, name)); err != nil {
		return errors.New("Could not replace the Gradle build file.")
	}
	return nil
}
