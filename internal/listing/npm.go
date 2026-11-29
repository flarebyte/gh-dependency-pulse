package listing

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/flarebyte/gh-dependency-pulse/internal/ecosystem"
	"golang.org/x/mod/semver"
)

var npmScopes = [...]struct{ key, scope string }{
	{"dependencies", "prod"},
	{"devDependencies", "dev"},
	{"optionalDependencies", "optional"},
	{"peerDependencies", "peer"},
}

var errInvalidNPMObject = errors.New("invalid npm JSON object")

type npmDocument map[string]json.RawMessage

// npmObject checks uniqueness at the object boundaries used as evidence.
func npmObject(data []byte) (npmDocument, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if start, err := dec.Token(); err != nil || start != json.Delim('{') {
		return nil, errInvalidNPMObject
	}
	object := npmDocument{}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, errInvalidNPMObject
		}
		name, ok := key.(string)
		if !ok {
			return nil, errInvalidNPMObject
		}
		if _, exists := object[name]; exists {
			return nil, errInvalidNPMObject
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, errInvalidNPMObject
		}
		object[name] = value
	}
	if end, err := dec.Token(); err != nil || end != json.Delim('}') {
		return nil, errInvalidNPMObject
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errInvalidNPMObject
	}
	return object, nil
}

func (doc npmDocument) string(key string) string {
	var value string
	_ = json.Unmarshal(doc[key], &value)
	return value
}

type npmLock struct {
	rootGroups map[string]npmDocument
	nodes      npmDocument
	legacy     bool
	conflict   bool
}

func loadNPMLock(dir string, manifest npmDocument) (npmLock, string) {
	for _, name := range []string{"npm-shrinkwrap.json", "package-lock.json"} {
		data, err := readInput(dir, name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err == nil {
			if lock, err := parseNPMLock(data, manifest); err == nil {
				return lock, ""
			}
		}
		return npmLock{conflict: true}, "Cannot use " + name + "."
	}
	return npmLock{}, ""
}

func parseNPMLock(data []byte, manifest npmDocument) (npmLock, error) {
	doc, err := npmObject(data)
	if err != nil {
		return npmLock{}, err
	}
	if _, hasPackages := doc["packages"]; hasPackages {
		nodes, err := npmObject(doc["packages"])
		if err != nil {
			return npmLock{}, err
		}
		root, err := npmObject(nodes[""])
		if err != nil {
			return npmLock{}, err
		}
		if npmRootConflict(manifest, doc) || npmRootConflict(manifest, root) {
			return npmLock{conflict: true}, nil
		}
		groups := make(map[string]npmDocument, len(npmScopes))
		for _, group := range npmScopes {
			if raw, ok := root[group.key]; ok {
				deps, err := npmObject(raw)
				if err != nil {
					return npmLock{}, err
				}
				groups[group.key] = deps
			}
		}
		return npmLock{rootGroups: groups, nodes: nodes}, nil
	}
	// npm v1 top-level entries may be hoisted transitive dependencies.
	// Their source/version can rule out a manifest pin, but cannot confirm a lock.
	if string(bytes.TrimSpace(doc["lockfileVersion"])) != "1" {
		return npmLock{}, errInvalidNPMObject
	}
	var nodes npmDocument
	if raw, exists := doc["dependencies"]; exists {
		nodes, err = npmObject(raw)
		if err != nil {
			return npmLock{}, err
		}
	}
	return npmLock{legacy: true, nodes: nodes, conflict: npmRootConflict(manifest, doc)}, nil
}

func npmRootConflict(manifest, lock npmDocument) bool {
	for _, key := range []string{"name", "version"} {
		left, right := manifest.string(key), lock.string(key)
		if left != "" && right != "" && left != right {
			return true
		}
	}
	return false
}

func listNPM(dir string) (Result, error) {
	data, err := readInput(dir, "package.json")
	if err != nil {
		return Result{}, err
	}
	doc, err := npmObject(data)
	if err != nil {
		return Result{}, errors.New("invalid package.json")
	}
	result := Result{Ecosystem: "npm", Manifest: "package.json", Complete: true}
	lock, warning := loadNPMLock(dir, doc)
	if warning != "" {
		result.Complete = false
		result.Warnings = append(result.Warnings, warning)
	}
	for _, group := range npmScopes {
		raw, exists := doc[group.key]
		if !exists {
			continue
		}
		deps, err := npmObject(raw)
		if err != nil {
			result.Complete = false
			result.Warnings = append(result.Warnings, "Cannot enumerate npm "+group.key+".")
			continue
		}
		badEntry := false
		for name, rawRequirement := range deps {
			var requirement *string
			validRequirement := json.Unmarshal(rawRequirement, &requirement) == nil && requirement != nil
			validName := ecosystem.ValidNPMName(name)
			row := Row{
				Package: displayPackage(name), Scope: group.scope, NativeScope: text(group.key),
				VersionSource: "unknown", UnsupportedSource: !validName,
			}
			if validRequirement {
				if npmUnsupportedRequirement(*requirement) {
					row.UnsupportedSource = true
					row.Requirement = text("[unsupported source]")
				} else {
					row.Requirement = displayRequirement(*requirement)
				}
			}
			if validName && validRequirement {
				if !row.UnsupportedSource {
					version, source, unsupported := lock.version(name, group.key, *requirement)
					row.UnsupportedSource = unsupported
					if version != "" {
						row.Version, row.VersionSource, row.Eligible = text(version), source, true
					}
				}
			} else {
				badEntry = true
			}
			result.Packages = append(result.Packages, row)
		}
		if badEntry {
			result.Complete = false
			result.Warnings = append(result.Warnings, "Cannot enumerate some npm "+group.key+" entries.")
		}
	}
	return result, nil
}

func (lock npmLock) version(name, group, requirement string) (string, string, bool) {
	if lock.conflict {
		return "", "", false
	}
	path := "node_modules/" + name
	if lock.legacy {
		path = name
	}
	raw, exists := lock.nodes[path]
	if lock.rootGroups != nil {
		deps := lock.rootGroups[group]
		groupRequirement, hasDep := deps[name]
		if hasDep {
			var locked *string
			if json.Unmarshal(groupRequirement, &locked) != nil || locked == nil || *locked != requirement {
				return "", "", false
			}
		} else if exists {
			return "", "", false
		}
	}
	if exists {
		version, unsupported := npmRegistryPin(raw, name)
		if unsupported {
			return "", "", true
		}
		if version == "" || !npmRequirementMatches(requirement, version) {
			return "", "", false
		}
		if !lock.legacy {
			return version, "locked", false
		}
	}
	if exact := npmExactRequirement(requirement); exact != "" {
		return exact, "declared", false
	}
	return "", "", false
}

func npmRegistryPin(raw []byte, name string) (string, bool) {
	node, err := npmObject(raw)
	if err != nil {
		return "", false
	}
	for _, key := range []string{"link", "inBundle", "bundled"} {
		if flag, exists := node[key]; exists && string(flag) != "false" {
			return "", true
		}
	}
	version := node.string("version")
	if !ecosystem.ValidNPMVersion(version) {
		return "", false
	}
	if value, exists := node["name"]; exists && (len(value) == 0 || node.string("name") != name) {
		return "", false
	}
	if _, exists := node["resolved"]; exists {
		source, err := url.Parse(node.string("resolved"))
		if err != nil || source.Scheme != "https" || !strings.EqualFold(source.Host, "registry.npmjs.org") ||
			source.User != nil || source.RawQuery != "" || source.ForceQuery || source.Fragment != "" {
			return "", true
		}
		base := name[strings.LastIndexByte(name, '/')+1:]
		if source.Path != "/"+name+"/-/"+base+"-"+version+".tgz" {
			return "", false
		}
	}
	return version, false
}

var npmDistTag = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]*$`)

func npmExactRequirement(requirement string) string {
	if len(requirement) > 4096 {
		return ""
	}
	version := strings.TrimSpace(requirement)
	version = strings.TrimSpace(strings.TrimPrefix(version, "="))
	version = strings.TrimPrefix(version, "v")
	if ecosystem.ValidNPMVersion(version) {
		return version
	}
	return ""
}

func npmUnsupportedRequirement(requirement string) bool {
	return npmLocalRequirement(requirement) || strings.ContainsAny(requirement, "/:@\\")
}

func npmLocalRequirement(requirement string) bool {
	name := strings.ToLower(strings.TrimSpace(requirement))
	return strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".tgz") ||
		strings.HasSuffix(name, ".tar.gz") || strings.HasSuffix(name, ".tar")
}

func npmRequirementMatches(requirement, version string) bool {
	if len(requirement) > 4096 || npmLocalRequirement(requirement) {
		return false
	}
	if exact := npmExactRequirement(requirement); exact != "" {
		return exact == version
	}
	requirement = strings.TrimSpace(requirement)
	if npmDistTag.MatchString(requirement) {
		lower := strings.ToLower(requirement)
		startsWithVersion := len(lower) > 1 && lower[0] == 'v' &&
			lower[1] >= '0' && lower[1] <= '9'
		if lower != "x" && !strings.HasPrefix(lower, "x.") && !startsWithVersion {
			// A matching root declaration records which release this tag selected.
			return true
		}
	}
	if semver.Prerelease("v"+version) != "" {
		// Prerelease range eligibility requires npm's prerelease-set semantics.
		return false
	}
	if requirement == "" {
		return true
	}
	match := false
	for _, alternative := range strings.Split(requirement, "||") {
		ok, known := npmStableConjunction(strings.TrimSpace(alternative), version)
		if !known {
			return false
		}
		match = match || ok
	}
	return match
}

func npmStableConjunction(requirement, version string) (bool, bool) {
	if parts, ok := npmNumericPrefix(strings.TrimPrefix(requirement, "v")); ok {
		return strings.HasPrefix(strings.SplitN(version, "+", 2)[0]+".", strings.Join(parts, ".")+".") || len(parts) == 0, true
	}
	if strings.HasPrefix(requirement, "^") || strings.HasPrefix(requirement, "~") {
		requestedBase := strings.TrimPrefix(strings.TrimSpace(requirement[1:]), "v")
		base := requestedBase
		components := 3
		if parts, ok := npmNumericPrefix(requestedBase); ok && len(parts) > 0 {
			components = len(parts)
			base = strings.Join(parts, ".") + strings.Repeat(".0", 3-components)
		}
		if !ecosystem.ValidNPMVersion(base) || semver.Prerelease("v"+base) != "" {
			return false, false
		}
		if semver.Compare("v"+version, "v"+base) < 0 {
			return false, true
		}
		parts := strings.Split(strings.SplitN(base, "+", 2)[0], ".")
		switch {
		case requirement[0] == '~':
			parts = parts[:min(components, 2)]
		case parts[0] != "0":
			parts = parts[:1]
		case parts[1] != "0":
			parts = parts[:2]
		default:
			parts = parts[:components]
		}
		return strings.HasPrefix(strings.SplitN(version, "+", 2)[0]+".", strings.Join(parts, ".")+"."), true
	}
	fields := strings.Fields(requirement)
	if len(fields) == 0 {
		return false, false
	}
	match := true
	for i := 0; i < len(fields); i++ {
		field := fields[i]
		op := ""
		for _, prefix := range []string{">=", "<=", ">", "<", "="} {
			if strings.HasPrefix(field, prefix) {
				op, field = prefix, field[len(prefix):]
				break
			}
		}
		if field == "" && i+1 < len(fields) {
			i++
			field = fields[i]
		}
		field = strings.TrimPrefix(field, "v")
		if !ecosystem.ValidNPMVersion(field) || semver.Prerelease("v"+field) != "" {
			return false, false
		}
		cmp := semver.Compare("v"+version, "v"+field)
		switch op {
		case ">=":
			match = match && cmp >= 0
		case "<=":
			match = match && cmp <= 0
		case ">":
			match = match && cmp > 0
		case "<":
			match = match && cmp < 0
		default:
			match = match && cmp == 0
		}
	}
	return match, true
}

func npmNumericPrefix(requirement string) ([]string, bool) {
	parts := strings.Split(requirement, ".")
	if len(parts) > 3 {
		return nil, false
	}
	end := len(parts)
	for i, part := range parts {
		switch strings.ToLower(part) {
		case "*", "x":
			end = min(end, i)
			continue
		}
		if i >= end || len(part) == 0 || len(part) > 1 && part[0] == '0' ||
			strings.Trim(part, "0123456789") != "" {
			return nil, false
		}
		if _, err := strconv.ParseUint(part, 10, 64); err != nil {
			return nil, false
		}
	}
	return parts[:end], true
}
