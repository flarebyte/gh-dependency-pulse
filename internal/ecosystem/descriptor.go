// Package ecosystem resolves supported selectors and validates package coordinates.
package ecosystem

// Descriptor defines the provider, manager and manifest identities for a selector.
type Descriptor struct {
	Ecosystem              string
	DepsSystem             string
	OSVEcosystem           string
	Manager                string
	Manifest               string
	ValidName              func(string) bool
	ValidVersion           func(string) bool
	RequireVerifiedRelease bool

	normalizeName    func(string) string
	normalizeVersion func(string) string
	advisoryName     func(string) string
	validPair        func(string, string) bool
}

// Resolve returns the descriptor for a supported CLI selector.
func Resolve(selector string) (Descriptor, bool) {
	switch selector {
	case "npm", "javascript", "js", "typescript", "ts":
		return Descriptor{
			Ecosystem: "npm", DepsSystem: "NPM", OSVEcosystem: "npm", Manager: "npm", Manifest: "npm",
			ValidName: ValidNPMName, ValidVersion: ValidNPMVersion,
		}, true
	case "go", "golang":
		return Descriptor{
			Ecosystem: "go", DepsSystem: "GO", OSVEcosystem: "Go", Manager: "go", Manifest: "go",
			RequireVerifiedRelease: true,
			ValidName:              validGoName, ValidVersion: validGoVersion, validPair: validGoRelease,
		}, true
	case "python", "py", "pypi", "uv":
		return Descriptor{
			Ecosystem: "pypi", DepsSystem: "PYPI", OSVEcosystem: "PyPI", Manager: "uv", Manifest: "pypi",
			RequireVerifiedRelease: true,
			ValidName:              pypiName.MatchString, ValidVersion: validPyPIVersion,
			normalizeName: normalizePyPIName, normalizeVersion: normalizePyPIVersion,
		}, true
	case "cargo", "rust":
		return Descriptor{
			Ecosystem: "cargo", DepsSystem: "CARGO", OSVEcosystem: "crates.io", Manager: "cargo", Manifest: "cargo",
			RequireVerifiedRelease: true,
			ValidName:              cargoName.MatchString, ValidVersion: validSemVer,
		}, true
	case "swift", "swiftpm", "spm":
		return Descriptor{
			Ecosystem: "swift", OSVEcosystem: "SwiftURL", Manager: "swift", Manifest: "swift",
			RequireVerifiedRelease: true,
			ValidName:              validSwiftName, ValidVersion: validSemVer,
			normalizeName: canonicalSwiftName, advisoryName: swiftAdvisoryName,
		}, true
	case "dart", "pub":
		return Descriptor{
			Ecosystem: "pub", OSVEcosystem: "Pub", Manager: "dart", Manifest: "pub",
			RequireVerifiedRelease: true,
			ValidName:              pubName.MatchString, ValidVersion: validSemVer,
		}, true
	case "java", "mvn", "maven":
		return mavenDescriptor("mvn", "maven"), true
	case "gradle", "kotlin", "kt":
		return mavenDescriptor("gradle", "gradle"), true
	}
	return Descriptor{}, false
}

func mavenDescriptor(manager, manifest string) Descriptor {
	return Descriptor{
		Ecosystem: "maven", DepsSystem: "MAVEN", OSVEcosystem: "Maven", Manager: manager, Manifest: manifest,
		RequireVerifiedRelease: true,
		ValidName:              mavenName.MatchString, ValidVersion: validMavenVersion,
	}
}

// PackageName validates a package name and gives its canonical provider spelling.
func (d Descriptor) PackageName(raw string) (string, bool) {
	if !d.ValidName(raw) {
		return "", false
	}
	if d.normalizeName != nil {
		raw = d.normalizeName(raw)
	}
	return raw, true
}

// ExactVersion validates a single release version and normalizes the spelling if needed.
func (d Descriptor) ExactVersion(raw string) (string, bool) {
	if d.normalizeVersion != nil {
		version := d.normalizeVersion(raw)
		return version, version != ""
	}
	if !d.ValidVersion(raw) {
		return "", false
	}
	return raw, true
}

// ValidRelease also checks ecosystem-specific relationships between name and version.
func (d Descriptor) ValidRelease(name, version string) bool {
	return d.ValidVersion(version) && (d.validPair == nil || d.validPair(name, version))
}

// AdvisoryName maps a canonical package name to its OSV spelling.
func (d Descriptor) AdvisoryName(name string) string {
	if d.advisoryName == nil {
		return name
	}
	return d.advisoryName(name)
}
