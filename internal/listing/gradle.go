package listing

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/flarebyte/gh-dependency-pulse/internal/ecosystem"
)

func listGradle(dir string) (Result, error) {
	manifest, err := gradleBuildFile(dir)
	if err != nil {
		return Result{}, err
	}
	source, err := readInput(dir, manifest)
	if err != nil {
		return Result{}, err
	}
	declarations, complete, err := parseGradleDeclarations(source)
	if err != nil {
		return Result{}, errors.New("invalid Gradle build file")
	}
	result := Result{Ecosystem: "maven", Manifest: manifest, Complete: complete}
	if !complete {
		result.Warnings = append(result.Warnings, "Cannot enumerate some Gradle dependencies statically.")
	}

	var catalog gradleCatalog
	if slices.ContainsFunc(declarations, func(d gradleDeclaration) bool { return d.Alias != "" }) {
		catalog, err = loadGradleCatalog(dir)
		if err != nil {
			gradleWarning(&result, "Cannot use gradle/libs.versions.toml.")
		}
	}
	lock, lockErr := loadGradleLock(dir)
	if lockErr != nil {
		gradleWarning(&result, "Cannot use gradle.lockfile.")
	}
	descriptor, _ := ecosystem.Resolve("gradle")
	for _, decl := range declarations {
		row, known := gradleRow(decl, descriptor, catalog, lock, lockErr == nil)
		if !known {
			gradleWarning(&result, "Cannot identify some Gradle dependencies statically.")
		}
		result.Packages = append(result.Packages, row)
	}
	return result, nil
}

func gradleBuildFile(dir string) (string, error) {
	found := ""
	for _, name := range []string{"build.gradle.kts", "build.gradle"} {
		_, err := os.Lstat(filepath.Join(dir, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", errors.New("cannot inspect Gradle build file")
		}
		if found != "" {
			return "", errors.New("both build.gradle.kts and build.gradle are present")
		}
		found = name
	}
	if found == "" {
		return "", errors.New("build.gradle.kts or build.gradle was not found")
	}
	return found, nil
}

func gradleWarning(result *Result, message string) {
	result.Complete = false
	if !slices.Contains(result.Warnings, message) {
		result.Warnings = append(result.Warnings, message)
	}
}

func gradleRow(decl gradleDeclaration, descriptor ecosystem.Descriptor, catalog gradleCatalog, lock gradleLock, lockOK bool) (Row, bool) {
	row := Row{
		Package: "[unresolved Gradle dependency]", VersionSource: "unknown",
		Scope: gradleScope(decl.Configuration), NativeScope: displayRequirement(decl.Configuration),
		UnsupportedSource: decl.Unsupported,
	}
	var coordinate, requirement string
	unresolvedCatalogVersion := false
	if decl.Alias != "" {
		var ok bool
		coordinate, requirement, ok, unresolvedCatalogVersion = catalog.resolve(decl.Alias)
		if !ok {
			row.Package = displayPackage("libs." + decl.Alias)
			return row, false
		}
	} else {
		parts := strings.SplitN(decl.Literal, ":", 3)
		if len(parts) >= 2 {
			coordinate = parts[0] + ":" + parts[1]
		}
		if len(parts) == 3 {
			requirement = parts[2]
			if strings.ContainsAny(requirement, ":@/\\") {
				row.UnsupportedSource = true
			}
		}
	}
	name, valid := descriptor.PackageName(coordinate)
	if !valid || len(name) > 256 {
		if row.UnsupportedSource {
			row.Package = "[unsupported Gradle dependency]"
			return row, true
		}
		return row, false
	}
	row.Package, row.Requirement = name, displayRequirement(requirement)
	minimum, strict := strings.CutSuffix(requirement, "!!")
	exactRequirement, validRequirement := descriptor.ExactVersion(minimum)
	if strict && exactRequirement != minimum {
		validRequirement = false
	}
	if strict && validRequirement && !decl.Computed {
		row.Requirement = text(requirement)
	}
	if unresolvedCatalogVersion {
		return row, false
	}
	if row.UnsupportedSource || decl.Computed || !lockOK {
		return row, true
	}
	if version, conflict := lock.resolve(name, decl.Configuration, requirement); version != "" {
		if exact, ok := descriptor.ExactVersion(version); ok && descriptor.ValidRelease(name, exact) {
			row.Version, row.VersionSource, row.Eligible = text(exact), "locked", true
		}
	} else if !conflict {
		if validRequirement && descriptor.ValidRelease(name, exactRequirement) {
			row.Version, row.VersionSource, row.Eligible = text(exactRequirement), "declared", true
		}
	}
	return row, true
}

func gradleScope(configuration string) string {
	switch configuration {
	case "implementation", "api", "runtimeOnly":
		return "prod"
	case "testImplementation", "testApi", "testCompileOnly", "testRuntimeOnly", "testCompileClasspath", "testRuntimeClasspath":
		return "dev"
	default:
		return "unknown"
	}
}
