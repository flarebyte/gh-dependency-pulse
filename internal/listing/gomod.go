package listing

import (
	"errors"

	"github.com/flarebyte/gh-dependency-pulse/internal/ecosystem"
	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
)

const goManifest = "go.mod"

func listGo(dir string) (Result, error) {
	content, err := readInput(dir, goManifest)
	if err != nil {
		return Result{}, err
	}
	file, err := modfile.Parse(goManifest, content, func(_ string, version string) (string, error) {
		if version == "" || module.CanonicalVersion(version) != version {
			return "", errors.New("version must be canonical")
		}
		return version, nil
	})
	if err != nil || file.Module == nil {
		return Result{}, errors.New("invalid go.mod")
	}

	result := Result{
		Ecosystem: "go",
		Manifest:  goManifest,
		Complete:  true,
	}
	descriptor, _ := ecosystem.Resolve("go")
	replacements := goReplacements(file.Replace)
	for _, req := range file.Require {
		if req.Indirect {
			continue
		}
		name, valid := descriptor.PackageName(req.Mod.Path)
		if !valid {
			return Result{}, errors.New("invalid module path in go.mod")
		}
		row := Row{
			Package:       name,
			Requirement:   text(req.Mod.Version),
			Scope:         "unknown",
			VersionSource: "unknown",
		}
		if descriptor.ValidRelease(name, req.Mod.Version) {
			row.Version = text(req.Mod.Version)
			row.VersionSource = "declared"
			row.Eligible = true
		}
		if replacement, ok := replacements.match(req.Mod); ok {
			row.Eligible = false
			row.UnsupportedSource = true
			row.ReplacementSource = replacement.source()
			if replacement.ambiguous || replacement.target != req.Mod {
				row.Version = nil
				row.VersionSource = "unknown"
			}
		}
		result.Packages = append(result.Packages, row)
	}
	return result, nil
}

type goReplacement struct {
	target    module.Version
	ambiguous bool
}

func (r goReplacement) source() string {
	switch {
	case r.ambiguous:
		return "ambiguous"
	case r.target.Version == "":
		return "local"
	default:
		return "module"
	}
}

type goReplacementIndex map[module.Version]goReplacement

func goReplacements(records []*modfile.Replace) goReplacementIndex {
	index := make(goReplacementIndex)
	for _, record := range records {
		previous, found := index[record.Old]
		index[record.Old] = goReplacement{
			target:    record.New,
			ambiguous: found && (previous.ambiguous || previous.target != record.New),
		}
	}
	return index
}

func (r goReplacementIndex) match(req module.Version) (goReplacement, bool) {
	if replacement, found := r[req]; found {
		return replacement, true
	}
	replacement, found := r[module.Version{Path: req.Path}]
	return replacement, found
}
