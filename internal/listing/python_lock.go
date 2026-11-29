package listing

import (
	"errors"
	"io/fs"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/flarebyte/gh-dependency-pulse/internal/ecosystem"
	"github.com/pelletier/go-toml/v2"
)

type pythonLock struct {
	root     *pythonLockPackage
	packages []pythonLockPackage
	present  bool
}

type pythonLockPackage struct {
	pythonLockEdge
	Dependencies []pythonLockEdge            `toml:"dependencies"`
	Optional     map[string][]pythonLockEdge `toml:"optional-dependencies"`
	Dev          map[string][]pythonLockEdge `toml:"dev-dependencies"`
	Markers      []string                    `toml:"resolution-markers"`
	Metadata     struct {
		Requires []pythonLockEdge            `toml:"requires-dist"`
		Dev      map[string][]pythonLockEdge `toml:"requires-dev"`
	}
}

type pythonLockEdge struct {
	Name, Version, Marker, Specifier string
	Source                           map[string]string
	Extra                            []string
	Extras                           []string
}

func (edge pythonLockEdge) extras() []string {
	return append(slices.Clone(edge.Extra), edge.Extras...)
}

func loadPythonLock(dir string, project map[string]any, descriptor ecosystem.Descriptor) (pythonLock, error) {
	data, err := readInput(dir, "uv.lock")
	if errors.Is(err, fs.ErrNotExist) {
		return pythonLock{}, nil
	}
	var raw struct {
		Version  int
		Packages []pythonLockPackage `toml:"package"`
	}
	if err != nil || !utf8.Valid(data) || toml.Unmarshal(data, &raw) != nil || raw.Version != 1 {
		return pythonLock{}, errors.New("invalid uv.lock")
	}
	lock := pythonLock{packages: raw.Packages, present: true}
	name, _ := project["name"].(string)
	canonical, ok := descriptor.PackageName(name)
	if !ok {
		return lock, nil
	}
	version, _ := project["version"].(string)
	for i := range lock.packages {
		pkg := &lock.packages[i]
		candidate, _ := descriptor.PackageName(pkg.Name)
		if candidate != canonical || len(pkg.Source) != 1 || (pkg.Source["editable"] != "." && pkg.Source["virtual"] != ".") {
			continue
		}
		if lock.root != nil || (version != "" && pkg.Version != version) {
			lock.root = nil
			return lock, nil
		}
		lock.root = pkg
	}
	return lock, nil
}

// version uses only the matching root edge and an unambiguous public target.
// A present but incompatible lock cannot corroborate an exact declaration.
func (l pythonLock) version(d pythonDeclaration, descriptor ecosystem.Descriptor) (string, bool, bool) {
	if !l.present {
		return "", false, false
	}
	if l.root == nil {
		return "", true, false
	}
	edges, metadata := l.root.Dependencies, l.root.Metadata.Requires
	var edgeConflict, metadataConflict bool
	switch d.scope {
	case "optional":
		edges, edgeConflict = pythonLockGroup(l.root.Optional, d.group, descriptor)
		// uv expresses optional metadata by appending an extra marker.
		// The group-specific edge plus matching declared constraint supplies evidence.
		metadata = nil
	case "dev", "unknown":
		edges, edgeConflict = pythonLockGroup(l.root.Dev, d.group, descriptor)
		metadata, metadataConflict = pythonLockGroup(l.root.Metadata.Dev, d.group, descriptor)
	}
	if edgeConflict || metadataConflict || (metadata != nil && !pythonMetadataMatches(metadata, d, descriptor)) {
		return "", true, false
	}
	var versions []string
	seen := false
	for _, edge := range edges {
		name, _ := descriptor.PackageName(edge.Name)
		if name != d.name {
			continue
		}
		seen = true
		if !pythonMarkersAgree(edge.Marker, d.marker) || !pythonExtrasAgree(edge.extras(), d.extra, descriptor) {
			continue
		}
		version, ok, unsupported := l.target(edge, descriptor)
		if !ok || !pythonVersionMatches(d.spec, version, descriptor) {
			return "", true, unsupported
		}
		versions = append(versions, version)
	}
	if len(versions) == 1 {
		return versions[0], false, false
	}
	if len(versions) > 1 {
		return "", true, false
	}
	// A same-name root edge for another condition is not a fallback pin.
	return "", seen, false
}

func pythonLockGroup(groups map[string][]pythonLockEdge, group string, descriptor ecosystem.Descriptor) ([]pythonLockEdge, bool) {
	canonical, _ := descriptor.PackageName(group)
	var matched []pythonLockEdge
	found := false
	for name, edges := range groups {
		if normalized, _ := descriptor.PackageName(name); normalized == canonical {
			if found {
				return nil, true
			}
			matched, found = edges, true
		}
	}
	return matched, false
}

func pythonMetadataMatches(metadata []pythonLockEdge, d pythonDeclaration, descriptor ecosystem.Descriptor) bool {
	for _, item := range metadata {
		name, _ := descriptor.PackageName(item.Name)
		if name == d.name && len(item.Source) == 0 && pythonMarkersAgree(item.Marker, d.marker) &&
			pythonExtrasAgree(item.extras(), d.extra, descriptor) &&
			strings.Join(strings.Fields(item.Specifier), "") == strings.Join(strings.Fields(d.spec), "") {
			return true
		}
	}
	return false
}

func pythonMarkersAgree(a, b string) bool {
	// uv may normalize quote style and whitespace between marker tokens.
	// Keep whitespace inside quoted literals meaningful.
	canonical := func(raw string) string {
		var result strings.Builder
		var quote rune
		for _, r := range raw {
			switch {
			case quote != 0:
				if r == quote {
					result.WriteByte('"')
					quote = 0
				} else {
					result.WriteRune(r)
				}
			case r == '\'' || r == '"':
				quote = r
				result.WriteByte('"')
			case r != ' ' && r != '\t':
				result.WriteRune(r)
			}
		}
		return result.String()
	}
	return canonical(a) == canonical(b)
}

func pythonExtrasAgree(extras []string, declaration string, descriptor ecosystem.Descriptor) bool {
	if len(extras) == 0 {
		return declaration == ""
	}
	wanted := strings.Split(strings.Trim(declaration, "[]"), ",")
	if len(wanted) != len(extras) {
		return false
	}
	normalized := make([]string, 0, len(extras))
	for i, extra := range extras {
		name, ok := descriptor.PackageName(extra)
		if !ok {
			return false
		}
		normalized = append(normalized, name)
		name, ok = descriptor.PackageName(strings.TrimSpace(wanted[i]))
		if !ok {
			return false
		}
		wanted[i] = name
	}
	slices.Sort(wanted)
	slices.Sort(normalized)
	return slices.Equal(wanted, normalized)
}

func (l pythonLock) target(edge pythonLockEdge, descriptor ecosystem.Descriptor) (string, bool, bool) {
	name, _ := descriptor.PackageName(edge.Name)
	if len(edge.Source) != 0 && !pythonPublicSource(edge.Source) {
		return "", false, true
	}
	var version string
	for _, pkg := range l.packages {
		candidate, _ := descriptor.PackageName(pkg.Name)
		if candidate != name || (edge.Version != "" && pkg.Version != edge.Version) {
			continue
		}
		if len(pkg.Markers) > 0 && !slices.ContainsFunc(pkg.Markers, func(marker string) bool {
			return pythonMarkersAgree(marker, edge.Marker)
		}) {
			continue
		}
		if version != "" {
			return "", false, false
		}
		if !pythonPublicSource(pkg.Source) {
			return "", false, true
		}
		exact, ok := descriptor.ExactVersion(pkg.Version)
		if !ok {
			return "", false, false
		}
		version = exact
	}
	return version, version != "", false
}

func pythonPublicSource(source map[string]string) bool {
	if len(source) != 1 {
		return false
	}
	host := strings.TrimSuffix(source["registry"], "/")
	return host == "https://pypi.org/simple"
}
