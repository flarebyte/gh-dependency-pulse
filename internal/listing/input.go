package listing

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

const maxInputBytes = 10 << 20

// readInput accepts conventional manifest paths and confines symlink resolution
// to the invocation directory. Only an absent entry is eligible for fallback.
func readInput(dir, name string) ([]byte, error) {
	if name == "" || name == "." || name == ".." ||
		(filepath.Base(name) != name && name != "gradle/libs.versions.toml") {
		return nil, errors.New("invalid manifest filename")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errors.New("cannot open the invocation directory")
	}
	defer root.Close()
	path := filepath.FromSlash(name)
	if _, err := root.Lstat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%s was not found: %w", name, fs.ErrNotExist)
		}
		return nil, fmt.Errorf("cannot inspect %s", name)
	}

	info, err := root.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a readable local regular file", name)
	}
	if info.Size() > maxInputBytes {
		return nil, fmt.Errorf("%s exceeds the manifest size limit", name)
	}
	f, err := root.Open(path)
	if err != nil {
		return nil, fmt.Errorf("cannot open %s", name)
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a readable local regular file", name)
	}
	src, err := io.ReadAll(io.LimitReader(f, maxInputBytes+1))
	if err != nil {
		return nil, fmt.Errorf("cannot read %s", name)
	}
	if len(src) > maxInputBytes {
		return nil, fmt.Errorf("%s exceeds the manifest size limit", name)
	}
	return src, nil
}
