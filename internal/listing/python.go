package listing

import (
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/flarebyte/gh-dependency-pulse/internal/ecosystem"
	"github.com/pelletier/go-toml/v2"
)

const pythonManifest = "pyproject.toml"

var pythonRequirement = regexp.MustCompile(`^([a-zA-Z0-9][a-zA-Z0-9._-]*)(\s*\[[a-zA-Z0-9._, -]+\])?\s*(.*)$`)

type pythonDeclaration struct {
	name, extra, spec, marker, group, scope string
	unsupported                             bool
}

func listPython(dir string) (Result, error) {
	data, err := readInput(dir, pythonManifest)
	if err != nil {
		return Result{}, err
	}
	var manifest map[string]any
	if !utf8.Valid(data) || toml.Unmarshal(data, &manifest) != nil {
		return Result{}, errors.New("invalid pyproject.toml")
	}
	project, ok := manifest["project"].(map[string]any)
	if _, present := manifest["project"]; present && !ok {
		return Result{}, errors.New("invalid project table in pyproject.toml")
	}
	descriptor, _ := ecosystem.Resolve("pypi")
	declarations, complete := pythonDeclarations(manifest, project, descriptor)
	result := Result{Ecosystem: "pypi", Manifest: pythonManifest, Complete: complete}
	if !complete {
		result.Warnings = append(result.Warnings, "Cannot enumerate some Python dependencies.")
	}
	lock, lockErr := loadPythonLock(dir, project, descriptor)
	if lockErr != nil {
		result.Complete = false
		result.Warnings = append(result.Warnings, "Cannot use uv.lock.")
	}
	for _, dep := range declarations {
		row := Row{Package: dep.name, Requirement: dep.display(), Scope: dep.scope,
			NativeScope: text(dep.group), VersionSource: "unknown", UnsupportedSource: dep.unsupported}
		if !dep.unsupported && lockErr == nil {
			pin, _ := pythonExactPin(dep.spec, descriptor)
			locked, conflict, unsupported := lock.version(dep, descriptor)
			row.UnsupportedSource = unsupported
			switch {
			case locked != "":
				row.Version, row.VersionSource, row.Eligible = text(locked), "locked", true
			case !conflict && pin != "":
				row.Version, row.VersionSource, row.Eligible = text(pin), "declared", true
			}
		}
		result.Packages = append(result.Packages, row)
	}
	return result, nil
}

func pythonDeclarations(manifest, project map[string]any, descriptor ecosystem.Descriptor) ([]pythonDeclaration, bool) {
	var deps []pythonDeclaration
	complete := true
	tool, _ := manifest["tool"].(map[string]any)
	uv, _ := tool["uv"].(map[string]any)
	sources, _ := uv["sources"].(map[string]any)
	custom := make(map[string]bool)
	for name := range sources {
		canonical, ok := descriptor.PackageName(name)
		if ok {
			custom[canonical] = true
		}
	}
	customIndex := uv["index"] != nil || uv["index-url"] != nil || uv["extra-index-url"] != nil ||
		uv["default-index"] != nil || uv["find-links"] != nil || uv["no-index"] == true

	add := func(raw any, group, scope string) {
		req, ok := raw.(string)
		if !ok {
			complete = false
			return
		}
		dep, ok := parsePythonDeclaration(req, group, scope, descriptor)
		if !ok {
			complete = false
			return
		}
		dep.unsupported = dep.unsupported || custom[dep.name] || customIndex
		deps = append(deps, dep)
	}
	if raw, exists := project["dependencies"]; exists {
		if entries, ok := raw.([]any); ok {
			for _, req := range entries {
				add(req, "dependencies", "prod")
			}
		} else {
			complete = false
		}
	}
	if dynamic, _ := project["dynamic"].([]any); slices.Contains(dynamic, any("dependencies")) || slices.Contains(dynamic, any("optional-dependencies")) {
		complete = false
	}
	for _, grouped := range []struct {
		table        map[string]any
		field, scope string
	}{
		{project, "optional-dependencies", "optional"},
		{manifest, "dependency-groups", "unknown"},
	} {
		raw, exists := grouped.table[grouped.field]
		if !exists {
			continue
		}
		groups, ok := raw.(map[string]any)
		if !ok {
			complete = false
			continue
		}
		count := 0
		names := slices.Sorted(maps.Keys(groups))
		var includes map[string]string
		if grouped.field == "dependency-groups" {
			includes = make(map[string]string, len(groups))
			for _, name := range names {
				canonical, ok := descriptor.PackageName(name)
				if !ok || len(name) > 256 {
					continue
				}
				if _, duplicate := includes[canonical]; duplicate {
					includes[canonical] = ""
					complete = false
				} else {
					includes[canonical] = name
				}
			}
		}
		resolve := func(raw string) string {
			canonical, _ := descriptor.PackageName(raw)
			return includes[canonical]
		}
		for _, name := range names {
			canonical, ok := descriptor.PackageName(name)
			if !ok || len(name) > 256 {
				complete = false
				continue
			}
			scope := grouped.scope
			if scope == "unknown" && (canonical == "dev" || canonical == "test" || canonical == "tests") {
				scope = "dev"
			}
			if grouped.field == "dependency-groups" {
				if !walkPythonGroup(name, groups, resolve, map[string]bool{}, &count, func(req any) { add(req, name, scope) }) {
					complete = false
				}
				if count > 10000 {
					break
				}
				continue
			}
			entries, ok := groups[name].([]any)
			if !ok {
				complete = false
				continue
			}
			for _, req := range entries {
				add(req, name, scope)
			}
		}
	}
	return deps, complete
}

func walkPythonGroup(group string, groups map[string]any, resolve func(string) string, active map[string]bool, count *int, add func(any)) bool {
	if group == "" || active[group] || len(active) >= 64 {
		return false
	}
	entries, ok := groups[group].([]any)
	if !ok {
		return false
	}
	active[group] = true
	defer delete(active, group)
	complete := true
	for _, entry := range entries {
		(*count)++
		if *count > 10000 {
			return false
		}
		if table, ok := entry.(map[string]any); ok {
			target, ok := table["include-group"].(string)
			if !ok || len(table) != 1 || !walkPythonGroup(resolve(target), groups, resolve, active, count, add) {
				complete = false
			}
			continue
		}
		add(entry)
	}
	return complete
}

func parsePythonDeclaration(raw, group, scope string, descriptor ecosystem.Descriptor) (pythonDeclaration, bool) {
	body, marker, _ := strings.Cut(strings.TrimSpace(raw), ";")
	body = strings.TrimSpace(body)
	match := pythonRequirement.FindStringSubmatch(body)
	if match == nil {
		return pythonDeclaration{}, false
	}
	name, ok := descriptor.PackageName(match[1])
	if !ok || len(name) > 256 {
		return pythonDeclaration{}, false
	}
	spec := strings.TrimSpace(match[3])
	dep := pythonDeclaration{name: name, extra: strings.TrimSpace(match[2]), spec: spec,
		marker: strings.TrimSpace(marker), group: group, scope: scope}
	dep.unsupported = spec != "" && !strings.ContainsRune("<>=!~(", rune(spec[0]))
	return dep, true
}

func (d pythonDeclaration) display() *string {
	if d.unsupported {
		return text("[unsupported source]")
	}
	requirement := strings.TrimSpace(d.extra + d.spec)
	if d.marker != "" {
		requirement += "; " + d.marker
	}
	if requirement == "" {
		return nil
	}
	if len(requirement) > 512 || strings.ContainsFunc(requirement, func(r rune) bool {
		return !asciiLetterOrDigit(r) && !strings.ContainsRune(" .-+_*~=^<>![]();,\"'", r)
	}) {
		return text("[unresolved requirement]")
	}
	return text(requirement)
}

func pythonExactPin(spec string, descriptor ecosystem.Descriptor) (string, bool) {
	spec = strings.TrimSpace(spec)
	if strings.HasPrefix(spec, "(") && strings.HasSuffix(spec, ")") {
		spec = strings.TrimSpace(spec[1 : len(spec)-1])
	}
	if !strings.HasPrefix(spec, "==") {
		return "", false
	}
	return descriptor.ExactVersion(strings.TrimSpace(spec[2:]))
}
