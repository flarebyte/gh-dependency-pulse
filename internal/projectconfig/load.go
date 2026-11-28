// Package projectconfig loads optional policy defaults from a project.
package projectconfig

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"unicode/utf8"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/cuecontext"
	"cuelang.org/go/cue/parser"
)

const filename = ".gh-dependency-pulse.cue"

const schema = `close({
	minAgeDays?: int & >=0
	format?: "json" | "markdown"
})`

// Defaults contains project defaults with built-in values filled in.
type Defaults struct {
	MinAgeDays int
	Format     string
}

// Load finds and validates a single configuration relative to cwd.
func Load(cwd string) (Defaults, error) {
	defaults := Defaults{MinAgeDays: 14, Format: "markdown"}
	dirs, err := searchDirs(cwd)
	if err != nil {
		return Defaults{}, err
	}
	for _, dir := range dirs {
		path := filepath.Join(dir, filename)
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return Defaults{}, fmt.Errorf("cannot inspect %s", filename)
		}
		// A dangling symlink is a present but unreadable configuration.
		if info.Mode()&os.ModeSymlink != 0 {
			info, err = os.Stat(path)
			if err != nil {
				return Defaults{}, fmt.Errorf("cannot inspect %s", filename)
			}
		}
		if !info.Mode().IsRegular() {
			return Defaults{}, fmt.Errorf("%s must be a regular file", filename)
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return Defaults{}, fmt.Errorf("cannot read %s", filename)
		}
		return decode(src, defaults)
	}
	return defaults, nil
}

func searchDirs(cwd string) ([]string, error) {
	dirs := []string{cwd}
	for dir := cwd; ; {
		info, err := os.Stat(filepath.Join(dir, ".git"))
		if err == nil && (info.IsDir() || info.Mode().IsRegular()) {
			return dirs, nil
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, errors.New("cannot inspect Git boundary")
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return dirs[:1], nil
		}
		dir = parent
		dirs = append(dirs, dir)
	}
}

func decode(src []byte, defaults Defaults) (Defaults, error) {
	if !utf8.Valid(src) {
		return Defaults{}, fmt.Errorf("%s must be valid UTF-8", filename)
	}
	file, err := parser.ParseFile(filename, src)
	if err != nil {
		return Defaults{}, fmt.Errorf("invalid %s syntax", filename)
	}
	if len(file.Imports) != 0 {
		return Defaults{}, fmt.Errorf("%s cannot contain imports", filename)
	}
	forbidden := false
	ast.Walk(file, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.Attribute:
			forbidden = true
		case *ast.Field:
			if _, pattern := node.Label.(*ast.ListLit); pattern {
				forbidden = true
			}
		}
		return !forbidden
	}, nil)
	if forbidden {
		return Defaults{}, fmt.Errorf("%s cannot contain attributes or pattern fields", filename)
	}
	ctx := cuecontext.New()
	value := ctx.BuildFile(file)
	if err := value.Validate(cue.Concrete(true)); err != nil {
		return Defaults{}, fmt.Errorf("invalid or nonconcrete fields in %s", filename)
	}
	fields, err := value.Fields(cue.All())
	if err != nil {
		return Defaults{}, fmt.Errorf("invalid or nonconcrete fields in %s", filename)
	}
	for fields.Next() {
		sel := fields.Selector()
		if sel.ConstraintType() != 0 || (sel.String() != "minAgeDays" && sel.String() != "format") {
			return Defaults{}, fmt.Errorf("%s supports only concrete minAgeDays and format fields", filename)
		}
	}
	if err := value.Unify(ctx.CompileString(schema)).Err(); err != nil {
		return Defaults{}, fmt.Errorf("invalid or nonconcrete fields in %s", filename)
	}
	if age := value.LookupPath(cue.MakePath(cue.Str("minAgeDays"))); age.Exists() {
		var n int
		if err := age.Decode(&n); err != nil {
			return Defaults{}, fmt.Errorf("invalid minAgeDays in %s", filename)
		}
		defaults.MinAgeDays = n
	}
	if format := value.LookupPath(cue.MakePath(cue.Str("format"))); format.Exists() {
		defaults.Format, err = format.String()
		if err != nil {
			return Defaults{}, fmt.Errorf("invalid format in %s", filename)
		}
	}
	return defaults, nil
}
