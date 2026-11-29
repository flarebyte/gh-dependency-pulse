package listing

import (
	"errors"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/flarebyte/gh-dependency-pulse/internal/ecosystem"
	"github.com/pelletier/go-toml/v2"
)

const cargoManifest = "Cargo.toml"

var cargoGroups = [...]struct{ key, scope string }{
	{"dependencies", "prod"}, {"dev-dependencies", "dev"}, {"build-dependencies", "unknown"},
}

var cargoTarget = regexp.MustCompile(`^[A-Za-z0-9_., ="'()!+-]{1,256}$`)

func listCargo(dir string) (Result, error) {
	src, err := readInput(dir, cargoManifest)
	if err != nil {
		return Result{}, err
	}
	var manifest map[string]any
	if !utf8.Valid(src) || toml.Unmarshal(src, &manifest) != nil {
		return Result{}, errors.New("invalid Cargo.toml")
	}
	root, rootVersion, ok := cargoRoot(manifest)
	if !ok {
		return Result{}, errors.New("invalid Cargo.toml package")
	}
	result := Result{Ecosystem: "cargo", Manifest: cargoManifest, Complete: true}
	lock, badLock := loadCargoLock(dir, root, rootVersion)
	if badLock {
		cargoWarn(&result, "Cannot use Cargo.lock.")
	}

	patched := cargoPatchedNames(manifest)
	addCargoGroups(&result, manifest, "", lock, patched)
	if raw, exists := manifest["target"]; exists {
		if targets, ok := raw.(map[string]any); ok {
			for _, target := range cargoKeys(targets) {
				groups, valid := targets[target].(map[string]any)
				if !valid {
					cargoWarn(&result, "Cannot enumerate some Cargo target dependencies.")
					continue
				}
				label := target
				if !cargoTarget.MatchString(label) {
					label = "[invalid target]"
					cargoWarn(&result, "Cannot identify some Cargo targets.")
				}
				addCargoGroups(&result, groups, "target."+label+".", lock, patched)
			}
		} else {
			cargoWarn(&result, "Cannot enumerate Cargo target dependencies.")
		}
	}
	return result, nil
}

func cargoRoot(manifest map[string]any) (name, version string, valid bool) {
	raw, exists := manifest["package"]
	if !exists {
		// A virtual workspace has no local package lock root.
		_, workspace := manifest["workspace"].(map[string]any)
		return "", "", workspace
	}
	root, ok := raw.(map[string]any)
	if !ok {
		return "", "", false
	}
	name, ok = root["name"].(string)
	if !ok || !cargoLocalName(name) {
		return "", "", false
	}
	switch value := root["version"].(type) {
	case nil:
		return name, "0.0.0", true
	case string:
		descriptor, _ := ecosystem.Resolve("cargo")
		_, valid = descriptor.ExactVersion(value)
		return name, value, valid
	case map[string]any:
		return name, "", value["workspace"] == true
	default:
		return "", "", false
	}
}

func cargoLocalName(name string) bool {
	return name != "" && !strings.ContainsFunc(name, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != '-' && r != '_'
	})
}

func cargoNameValid(name string) bool {
	descriptor, _ := ecosystem.Resolve("cargo")
	_, valid := descriptor.PackageName(name)
	return valid
}

func cargoKeys(table map[string]any) []string {
	keys := make([]string, 0, len(table))
	for key := range table {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func cargoWarn(result *Result, message string) {
	result.Complete = false
	if !slices.Contains(result.Warnings, message) {
		result.Warnings = append(result.Warnings, message)
	}
}

func addCargoGroups(result *Result, table map[string]any, prefix string, lock cargoLock, patched map[string]bool) {
	for _, group := range cargoGroups {
		raw, exists := table[group.key]
		if !exists {
			continue
		}
		dependencies, ok := raw.(map[string]any)
		if !ok {
			cargoWarn(result, "Cannot enumerate some Cargo dependency groups.")
			continue
		}
		for _, name := range cargoKeys(dependencies) {
			row, valid := cargoRow(name, dependencies[name], group.scope, prefix+group.key, lock, patched)
			if !valid {
				cargoWarn(result, "Cannot enumerate some Cargo dependency entries.")
			}
			result.Packages = append(result.Packages, row)
		}
	}
}

type cargoDeclaration struct {
	name, requirement, source string
	optional                  bool
	valid                     bool
}

func parseCargoDeclaration(name string, raw any) cargoDeclaration {
	decl := cargoDeclaration{name: name, valid: cargoLocalName(name)}
	switch value := raw.(type) {
	case string:
		decl.requirement = value
	case map[string]any:
		if rawName, exists := value["package"]; exists {
			name, valid := rawName.(string)
			if !valid || !cargoLocalName(name) {
				decl.valid = false
			} else {
				decl.name = name
			}
		}
		if rawVersion, exists := value["version"]; exists {
			var valid bool
			decl.requirement, valid = rawVersion.(string)
			decl.valid = decl.valid && valid
		}
		if rawOptional, exists := value["optional"]; exists {
			var valid bool
			decl.optional, valid = rawOptional.(bool)
			decl.valid = decl.valid && valid
		}
		if rawWorkspace, exists := value["workspace"]; exists && rawWorkspace != true {
			decl.valid = false
		}
		if value["workspace"] == true {
			decl.source = "workspace"
		} else if value["path"] != nil || value["git"] != nil || value["registry-index"] != nil ||
			value["registry"] != nil && value["registry"] != "crates-io" {
			decl.source = "unsupported"
		}
	default:
		decl.valid = false
	}
	if decl.source == "" && !cargoNameValid(decl.name) {
		decl.source = "unsupported"
	}
	if decl.source == "" && decl.requirement == "" {
		decl.valid = false
	}
	return decl
}

func cargoRow(name string, raw any, scope, native string, lock cargoLock, patched map[string]bool) (Row, bool) {
	decl := parseCargoDeclaration(name, raw)
	row := Row{Package: displayPackage(decl.name), Scope: scope, NativeScope: text(native), VersionSource: "unknown"}
	if decl.optional {
		row.Scope = "optional"
	}
	row.Requirement = displayRequirement(decl.requirement)
	switch {
	case !decl.valid:
		return row, false
	case decl.source == "workspace":
		row.Requirement, row.ReplacementSource, row.UnsupportedSource = text("[workspace dependency]"), "workspace", true
	case decl.source != "" || patched[decl.name]:
		row.Requirement, row.ReplacementSource, row.UnsupportedSource = text("[unsupported source]"), "unsupported", true
	default:
		version, source, conflict, unsupported := lock.checkVersion(decl.name, decl.requirement)
		row.UnsupportedSource = unsupported
		if version != "" {
			row.Version, row.VersionSource, row.Eligible = text(version), source, true
		} else if !conflict {
			if exact := cargoExact(decl.requirement); exact != "" {
				row.Version, row.VersionSource, row.Eligible = text(exact), "declared", true
			}
		}
	}
	return row, true
}

func cargoPatchedNames(manifest map[string]any) map[string]bool {
	patched := make(map[string]bool)
	if patches, ok := manifest["patch"].(map[string]any); ok {
		for _, raw := range patches {
			if entries, ok := raw.(map[string]any); ok {
				for alias, value := range entries {
					patched[parseCargoDeclaration(alias, value).name] = true
				}
			}
		}
	}
	if entries, ok := manifest["replace"].(map[string]any); ok {
		for key := range entries {
			if name, _, ok := strings.Cut(key, ":"); ok {
				patched[name] = true
			}
		}
	}
	return patched
}

func loadCargoLock(dir, root, version string) (cargoLock, bool) {
	src, err := readInput(dir, "Cargo.lock")
	if errors.Is(err, fs.ErrNotExist) {
		return cargoLock{}, false
	}
	if err != nil {
		return cargoLock{conflict: true}, true
	}
	lock, valid := parseCargoLock(src, root, version)
	return lock, !valid
}
