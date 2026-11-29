package listing

import (
	"strings"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
)

type cargoPackage struct {
	Name         string
	Version      string
	Source       string
	Dependencies []string
}

type cargoLock struct {
	packages map[string][]cargoPackage
	edges    map[string][]cargoEdge
	conflict bool
}

type cargoEdge struct {
	name, version, source string
}

func parseCargoLock(src []byte, name, version string) (cargoLock, bool) {
	var document struct {
		Packages []cargoPackage `toml:"package"`
		Root     *cargoPackage  `toml:"root"`
	}
	if !utf8.Valid(src) || toml.Unmarshal(src, &document) != nil || document.Packages == nil && document.Root == nil {
		return cargoLock{conflict: true}, false
	}
	lock := cargoLock{packages: make(map[string][]cargoPackage), edges: make(map[string][]cargoEdge)}
	candidates := 0
	register := func(pkg cargoPackage) {
		lock.packages[pkg.Name] = append(lock.packages[pkg.Name], pkg)
		if name != "" && version != "" && pkg.Name == name && pkg.Version == version && pkg.Source == "" {
			candidates++
			for _, raw := range pkg.Dependencies {
				edge, valid := parseCargoEdge(raw)
				if !valid {
					lock.conflict = true
					continue
				}
				lock.edges[edge.name] = append(lock.edges[edge.name], edge)
			}
		}
	}
	for _, pkg := range document.Packages {
		register(pkg)
	}
	if document.Root != nil {
		register(*document.Root)
	}
	if candidates != 1 {
		lock.conflict = true
	}
	return lock, true
}

func parseCargoEdge(raw string) (cargoEdge, bool) {
	fields := strings.Fields(raw)
	if len(fields) == 0 || len(fields) > 3 {
		return cargoEdge{}, false
	}
	edge := cargoEdge{name: fields[0]}
	if len(fields) > 1 {
		edge.version = fields[1]
	}
	if len(fields) == 3 {
		source := fields[2]
		if len(source) <= 2 || !strings.HasPrefix(source, "(") || !strings.HasSuffix(source, ")") {
			return cargoEdge{}, false
		}
		edge.source = source[1 : len(source)-1]
	}
	return edge, true
}

func (lock cargoLock) checkVersion(name, constraint string) (version, source string, conflict, unsupported bool) {
	if lock.conflict {
		return "", "", true, false
	}
	edges := lock.edges[name]
	if len(edges) == 0 {
		return "", "", false, false
	}
	for _, edge := range edges {
		var match *cargoPackage
		for _, pkg := range lock.packages[name] {
			if edge.version != "" && edge.version != pkg.Version || edge.source != "" && edge.source != pkg.Source {
				continue
			}
			if match != nil {
				return "", "", true, false
			}
			match = &pkg
		}
		if match == nil {
			return "", "", true, false
		}
		if !cargoMatches(constraint, match.Version) {
			continue
		}
		if !cargoRegistry(match.Source) {
			unsupported = true
			continue
		}
		if version != "" {
			return "", "", true, false
		}
		version = match.Version
	}
	if version == "" {
		return "", "", true, unsupported
	}
	return version, "locked", false, false
}

func cargoRegistry(source string) bool {
	switch source {
	case "registry+https://github.com/rust-lang/crates.io-index", "sparse+https://index.crates.io/":
		return true
	default:
		return false
	}
}
