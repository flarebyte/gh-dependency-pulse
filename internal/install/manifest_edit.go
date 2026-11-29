package install

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func applyManifestEdit(dir, name string, before, after []byte) (func() error, error) {
	if err := replaceManifest(dir, name, before, after); err != nil {
		return nil, err
	}
	return func() error { return replaceManifest(dir, name, after, before) }, nil
}

func replaceManifest(dir, name string, expected, replacement []byte) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return errors.New("Could not open the installation directory.")
	}
	defer root.Close()
	current, mode, err := readRegularProjectFile(root, name)
	if err != nil || !bytes.Equal(current, expected) {
		return fmt.Errorf("%s changed before the edit could be applied.", name)
	}
	tmp, err := os.CreateTemp(dir, ".dependency-pulse-manifest-*")
	if err != nil {
		return fmt.Errorf("Could not stage the %s edit.", name)
	}
	staged := tmp.Name()
	defer os.Remove(staged)
	defer tmp.Close()
	if _, err := tmp.Write(replacement); err != nil {
		return fmt.Errorf("Could not stage the %s edit.", name)
	}
	if err := tmp.Chmod(mode); err != nil {
		return fmt.Errorf("Could not preserve the %s file mode.", name)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("Could not close the staged %s file.", name)
	}

	current, currentMode, err := readRegularProjectFile(root, name)
	if err != nil || !bytes.Equal(current, expected) || currentMode != mode {
		return fmt.Errorf("%s changed before the edit could be applied.", name)
	}
	if err := os.Rename(staged, filepath.Join(dir, name)); err != nil {
		return fmt.Errorf("Could not replace %s.", name)
	}
	return nil
}

const maxProjectFileSize = 10 << 20

func readRegularProjectFile(root *os.Root, path string) ([]byte, os.FileMode, error) {
	path = filepath.FromSlash(path)
	fi, err := root.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return nil, 0, errors.New("Expected a regular project file.")
	}
	file, err := root.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(fi, opened) {
		return nil, 0, errors.New("Project file changed while opening it.")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxProjectFileSize+1))
	if err != nil || len(data) > maxProjectFileSize {
		return nil, 0, errors.New("Could not read a bounded project file.")
	}
	return data, fi.Mode().Perm(), nil
}
