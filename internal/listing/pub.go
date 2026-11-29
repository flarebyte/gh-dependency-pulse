package listing

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/cuecontext"
	"cuelang.org/go/encoding/yaml"
	"github.com/flarebyte/gh-dependency-pulse/internal/ecosystem"
	"golang.org/x/mod/semver"
)

const pubManifest = "pubspec.yaml"
const pubLockfile = "pubspec.lock"

type pubDeclaration struct {
	requirement string
	unsupported bool
	valid       bool
}

func listPub(dir string) (Result, error) {
	manifest, err := readPubYAML(dir, pubManifest)
	if err != nil {
		return Result{}, err
	}
	result := Result{Ecosystem: "pub", Manifest: pubManifest, Complete: true}
	overrides, overrideOK := pubSection(manifest, "dependency_overrides", &result)
	_, sidecarErr := os.Lstat(filepath.Join(dir, "pubspec_overrides.yaml"))
	if !errors.Is(sidecarErr, fs.ErrNotExist) {
		pubWarning(&result, "Cannot verify Pub dependency sources with local override sidecar.")
		overrideOK = false
	}
	workspace := manifest["resolution"] == "workspace" || manifest["workspace"] != nil

	var locked map[string]any
	lockOK := true
	lock, err := readPubYAML(dir, pubLockfile)
	if err == nil {
		locked, lockOK = lock["packages"].(map[string]any)
		if !lockOK {
			pubWarning(&result, "Cannot use "+pubLockfile+".")
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		pubWarning(&result, "Cannot use "+pubLockfile+".")
		lockOK = false
	}

	descriptor, _ := ecosystem.Resolve("pub")
	for _, group := range []struct{ key, scope, lockScope string }{
		{"dependencies", "prod", "direct main"},
		{"dev_dependencies", "dev", "direct dev"},
	} {
		deps, _ := pubSection(manifest, group.key, &result)
		for name, raw := range deps {
			if effective, exists := overrides[name]; exists {
				raw = effective
			}
			decl := parsePubDeclaration(name, raw)
			_, validName := descriptor.PackageName(name)
			validName = validName && len(name) <= 256
			row := Row{
				Package: displayPackage(name), Scope: group.scope, NativeScope: text(group.key),
				VersionSource: "unknown", UnsupportedSource: !validName || decl.unsupported,
				Requirement: displayRequirement(decl.requirement),
			}
			if decl.unsupported {
				row.Requirement = text("[unsupported source]")
			}
			switch {
			case !validName || !decl.valid:
				pubWarning(&result, "Cannot enumerate some Pub dependency entries.")
			case row.UnsupportedSource || !overrideOK || !lockOK || workspace:
				// Source or version evidence is unavailable for this row.
			default:
				if entry, exists := locked[name]; exists {
					row.Version, row.UnsupportedSource = pubLockedVersion(name, group.lockScope, decl.requirement, entry, descriptor)
					if row.Version != nil {
						row.VersionSource, row.Eligible = "locked", true
					}
				} else if _, exact := descriptor.ExactVersion(decl.requirement); exact {
					row.Version, row.VersionSource, row.Eligible = text(decl.requirement), "declared", true
				}
			}
			result.Packages = append(result.Packages, row)
		}
	}
	return result, nil
}

func readPubYAML(dir, name string) (map[string]any, error) {
	src, err := readInput(dir, name)
	if err != nil {
		return nil, err
	}
	invalid := fmt.Errorf("invalid %s", name)
	if !utf8.Valid(src) {
		return nil, invalid
	}
	file, err := yaml.Extract(name, src)
	if err != nil || !pubUniqueLabels(file) {
		return nil, invalid
	}
	var data map[string]any
	if err := cuecontext.New().BuildFile(file).Decode(&data); err != nil || data == nil {
		return nil, invalid
	}
	return data, nil
}

// Compiling duplicate YAML keys with CUE would unify their values, which
// could turn incompatible manifests or lockfiles into apparently valid pins.
func pubUniqueLabels(file *ast.File) bool {
	valid := true
	ast.Walk(file, func(node ast.Node) bool {
		if !valid {
			return false
		}
		var declarations []ast.Decl
		switch node := node.(type) {
		case *ast.File:
			declarations = node.Decls
		case *ast.StructLit:
			declarations = node.Elts
		default:
			return true
		}
		seen := make(map[string]bool)
		for _, declaration := range declarations {
			field, ok := declaration.(*ast.Field)
			if !ok {
				continue
			}
			label, _, err := ast.LabelName(field.Label)
			if err != nil || seen[label] {
				valid = false
				return false
			}
			seen[label] = true
		}
		return true
	}, nil)
	return valid
}

func pubSection(doc map[string]any, name string, result *Result) (map[string]any, bool) {
	raw, exists := doc[name]
	if !exists || raw == nil {
		return nil, true
	}
	section, ok := raw.(map[string]any)
	if !ok {
		pubWarning(result, "Cannot read Pub "+name+".")
	}
	return section, ok
}

func pubWarning(result *Result, message string) {
	result.Complete = false
	if !slices.Contains(result.Warnings, message) {
		result.Warnings = append(result.Warnings, message)
	}
}

func parsePubDeclaration(name string, raw any) pubDeclaration {
	switch content := raw.(type) {
	case nil:
		// An omitted hosted constraint permits any version.
		return pubDeclaration{valid: true}
	case string:
		return pubDeclaration{requirement: strings.TrimSpace(content), valid: true}
	case map[string]any:
		var decl pubDeclaration
		decl.valid = true
		for key, val := range content {
			switch key {
			case "version":
				version, ok := val.(string)
				decl.valid = decl.valid && ok
				decl.requirement = strings.TrimSpace(version)
			case "hosted":
				decl.unsupported = decl.unsupported || !pubHostedDescriptor(name, val)
			default:
				// SDK, Git, path, and unfamiliar source descriptions stay visible.
				decl.unsupported = true
			}
		}
		return decl
	default:
		return pubDeclaration{}
	}
}

func pubHostedDescriptor(name string, raw any) bool {
	switch hosted := raw.(type) {
	case string:
		return pubPublicHost(hosted)
	case map[string]any:
		host, _ := hosted["url"].(string)
		declared, named := hosted["name"]
		return (!named || declared == name) && pubPublicHost(host)
	default:
		return false
	}
}

func pubPublicHost(host string) bool {
	switch strings.TrimSuffix(host, "/") {
	case "https://pub.dev", "https://pub.dartlang.org":
		return true
	default:
		return false
	}
}

func pubLockedVersion(name, scope, requirement string, raw any, descriptor ecosystem.Descriptor) (*string, bool) {
	entry, ok := raw.(map[string]any)
	if !ok || entry["dependency"] != scope {
		return nil, false
	}
	source, haveSource := entry["source"].(string)
	if !haveSource {
		return nil, false
	}
	if source != "hosted" {
		return nil, true
	}
	description, ok := entry["description"].(map[string]any)
	if !ok || description["name"] != name {
		return nil, false
	}
	host, ok := description["url"].(string)
	if !ok || !pubPublicHost(host) {
		return nil, true
	}
	version, ok := entry["version"].(string)
	if !ok || !pubMatches(requirement, version, descriptor) {
		return nil, false
	}
	return text(version), false
}

func pubMatches(requirement, version string, descriptor ecosystem.Descriptor) bool {
	if _, ok := descriptor.ExactVersion(version); !ok {
		return false
	}
	switch requirement {
	case "", "any":
		return true
	case version:
		return true
	}
	// Range comparisons intentionally cover stable versions only. Dart's
	// prerelease and build ordering has additional rules beyond Go SemVer.
	if strings.ContainsAny(version, "-+") || len(requirement) > 4096 {
		return false
	}
	if base, caret := strings.CutPrefix(requirement, "^"); caret {
		if _, ok := descriptor.ExactVersion(base); !ok || strings.ContainsAny(base, "-+") {
			return false
		}
		prefix := semver.Major("v" + base)
		if prefix == "v0" {
			prefix = semver.MajorMinor("v" + base)
		}
		return strings.HasPrefix("v"+version, prefix+".") && semver.Compare("v"+version, "v"+base) >= 0
	}
	fields := strings.Fields(requirement)
	for i := 0; i < len(fields); i++ {
		op := ""
		bound := fields[i]
		for _, token := range []string{">=", "<=", ">", "<"} {
			if rest, found := strings.CutPrefix(bound, token); found {
				op, bound = token, rest
				break
			}
		}
		if bound == "" && i+1 < len(fields) {
			i++
			bound = fields[i]
		}
		if _, ok := descriptor.ExactVersion(bound); !ok || strings.ContainsAny(bound, "-+") {
			return false
		}
		compare := semver.Compare("v"+version, "v"+bound)
		switch op {
		case ">":
			if compare <= 0 {
				return false
			}
		case ">=":
			if compare < 0 {
				return false
			}
		case "<":
			if compare >= 0 {
				return false
			}
		case "<=":
			if compare > 0 {
				return false
			}
		default:
			return false
		}
	}
	return len(fields) > 0
}
