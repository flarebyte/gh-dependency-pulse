package listing

import (
	"errors"

	"github.com/flarebyte/gh-dependency-pulse/internal/ecosystem"
)

const swiftManifest = "Package.swift"

func listSwift(dir string) (Result, error) {
	src, err := readInput(dir, swiftManifest)
	if err != nil {
		return Result{}, err
	}
	declarations, complete, err := parseSwiftDeclarations(src)
	if err != nil {
		return Result{}, errors.New("invalid Package.swift")
	}
	result := Result{Ecosystem: "swift", Manifest: swiftManifest, Complete: complete}
	if !complete {
		result.Warnings = append(result.Warnings, "Cannot enumerate some SwiftPM dependencies statically.")
	}
	lock, lockErr := loadSwiftLock(dir)
	if lockErr != nil {
		result.Complete = false
		result.Warnings = append(result.Warnings, "Cannot use Package.resolved.")
	}

	descriptor, _ := ecosystem.Resolve("swift")
	for _, decl := range declarations {
		result.Packages = append(result.Packages, swiftRow(decl, descriptor, lock, lockErr == nil))
	}
	return result, nil
}

func swiftRow(decl swiftDeclaration, descriptor ecosystem.Descriptor, lock swiftLock, lockOK bool) Row {
	name, validURL := descriptor.PackageName(decl.URL)
	row := Row{Package: name, Scope: "unknown", VersionSource: "unknown",
		Requirement: swiftManifestRequirement(decl), UnsupportedSource: decl.Unsupported || (!validURL && decl.URL != "")}
	if !validURL {
		switch {
		case decl.Name != "":
			row.Package = displayPackage(decl.Name)
		case row.UnsupportedSource:
			row.Package = "[unsupported SwiftPM dependency]"
		default:
			row.Package = "[unresolved SwiftPM dependency]"
		}
	}
	if row.UnsupportedSource {
		row.Requirement = text("[unsupported source]")
		return row
	}
	if decl.Computed || !validURL || !lockOK {
		return row
	}
	version, conflict, unsupported := lock.resolve(name, decl.Kind, decl.Requirement)
	row.UnsupportedSource = unsupported
	switch {
	case version != "":
		row.Version, row.VersionSource, row.Eligible = text(version), "locked", true
	case !conflict && !unsupported && decl.Kind == "exact":
		if exact, ok := descriptor.ExactVersion(decl.Requirement); ok && descriptor.ValidRelease(name, exact) {
			row.Version, row.VersionSource, row.Eligible = text(exact), "declared", true
		}
	}
	return row
}

func swiftManifestRequirement(decl swiftDeclaration) *string {
	requirement := displayRequirement(decl.Requirement)
	if requirement == nil || *requirement != decl.Requirement {
		return requirement
	}
	switch decl.Kind {
	case "from", "upToNextMajor":
		return text("from " + *requirement)
	case "upToNextMinor":
		return text("up to next minor from " + *requirement)
	default:
		return requirement
	}
}
