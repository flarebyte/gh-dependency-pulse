package listing

import (
	"errors"
	"io/fs"
	"strings"
	"unicode/utf8"

	"github.com/flarebyte/gh-dependency-pulse/internal/ecosystem"
	"golang.org/x/mod/semver"
)

type gradleLock struct {
	entries map[string]map[string][]string
	empty   map[string]bool
}

func loadGradleLock(dir string) (gradleLock, error) {
	src, err := readInput(dir, "gradle.lockfile")
	if errors.Is(err, fs.ErrNotExist) {
		return gradleLock{}, nil
	}
	if err != nil {
		return gradleLock{}, err
	}
	return parseGradleLock(src)
}

func parseGradleLock(src []byte) (gradleLock, error) {
	result := gradleLock{entries: make(map[string]map[string][]string), empty: make(map[string]bool)}
	invalid := errors.New("invalid gradle.lockfile")
	if !utf8.Valid(src) {
		return gradleLock{}, invalid
	}
	descriptor, _ := ecosystem.Resolve("gradle")
	for _, line := range strings.Split(string(src), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		literal, rawConfigs, ok := strings.Cut(line, "=")
		if !ok {
			return gradleLock{}, invalid
		}
		if literal == "empty" && rawConfigs == "" {
			continue
		}
		var coordinate, version string
		if literal != "empty" {
			index := strings.LastIndexByte(literal, ':')
			if index < 0 {
				return gradleLock{}, invalid
			}
			coordinate, version = literal[:index], literal[index+1:]
			if _, ok := descriptor.PackageName(coordinate); !ok || version == "" {
				return gradleLock{}, invalid
			}
		}
		for _, config := range strings.Split(rawConfigs, ",") {
			config = strings.TrimSpace(config)
			if !gradleAlias.MatchString(config) {
				return gradleLock{}, invalid
			}
			if literal == "empty" {
				result.empty[config] = true
				continue
			}
			if result.entries[config] == nil {
				result.entries[config] = make(map[string][]string)
			}
			result.entries[config][coordinate] = append(result.entries[config][coordinate], version)
		}
	}
	return result, nil
}

func (l gradleLock) resolve(coordinate, configuration, requirement string) (version string, conflict bool) {
	configs := []string{configuration}
	switch configuration {
	case "implementation", "api":
		configs = append(configs, "compileClasspath", "runtimeClasspath")
	case "runtimeOnly":
		configs = append(configs, "runtimeClasspath")
	case "compileOnly", "compileOnlyApi":
		configs = append(configs, "compileClasspath")
	case "testImplementation":
		configs = append(configs, "testCompileClasspath", "testRuntimeClasspath")
	case "testRuntimeOnly":
		configs = append(configs, "testRuntimeClasspath")
	case "testCompileOnly":
		configs = append(configs, "testCompileClasspath")
	}
	for _, config := range configs {
		if l.empty[config] {
			return "", true
		}
		for _, candidate := range l.entries[config][coordinate] {
			if version != "" && candidate != version {
				return "", true
			}
			version = candidate
		}
	}
	if version != "" && !gradleRequirementMatches(requirement, version) {
		return "", true
	}
	return version, false
}

func gradleRequirementMatches(requirement, version string) bool {
	descriptor, _ := ecosystem.Resolve("gradle")
	if _, valid := descriptor.ExactVersion(version); !valid {
		return false
	}
	if strict, ok := strings.CutSuffix(requirement, "!!"); ok {
		return strict == version
	}
	switch requirement {
	case "", version:
		return true
	}
	// Gradle's simple required version allows a higher version selected by
	// dependency resolution. A lower lock version conflicts with that minimum.
	if gradleNumericVersion(requirement) && gradleNumericVersion(version) {
		return compareGradleNumericVersions(version, requirement) >= 0
	}
	// Accept only range forms whose compatibility can be verified from numeric
	// SemVer bounds. Other Gradle constraint forms remain unresolved.
	if prefix, dynamic := strings.CutSuffix(requirement, ".+"); dynamic && gradleNumericVersion(prefix) {
		return strings.HasPrefix(version, prefix+".") && gradleNumericVersion(version)
	}
	if len(requirement) < 3 || !strings.ContainsRune("[(", rune(requirement[0])) ||
		!strings.ContainsRune("])", rune(requirement[len(requirement)-1])) || !gradleNumericVersion(version) {
		return false
	}
	lower, upper, ok := strings.Cut(requirement[1:len(requirement)-1], ",")
	if !ok {
		return false
	}
	lower, upper = strings.TrimSpace(lower), strings.TrimSpace(upper)
	for index, bound := range []string{lower, upper} {
		if bound == "" {
			continue
		}
		if !gradleNumericVersion(bound) {
			return false
		}
		cmp := compareGradleNumericVersions(version, bound)
		if index == 0 && (cmp < 0 || cmp == 0 && requirement[0] == '(') ||
			index == 1 && (cmp > 0 || cmp == 0 && requirement[len(requirement)-1] == ')') {
			return false
		}
	}
	return lower != "" || upper != ""
}

func compareGradleNumericVersions(version, bound string) int {
	if cmp := semver.Compare("v"+version, "v"+bound); cmp != 0 {
		return cmp
	}
	// Gradle ranks additional numeric components higher, including zeros.
	return strings.Count(version, ".") - strings.Count(bound, ".")
}

func gradleNumericVersion(version string) bool {
	return semver.IsValid("v"+version) && !strings.ContainsAny(version, "-+")
}
