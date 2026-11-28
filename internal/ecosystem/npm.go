// Package ecosystem resolves supported selectors and validates package coordinates.
package ecosystem

import (
	"regexp"
	"strings"
)

var (
	npmPart = regexp.MustCompile(`^[a-zA-Z0-9_~.-]+$`)
	semver  = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-([0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*))?(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)
)

// Descriptor defines the canonical provider mappings and validators for an ecosystem.
type Descriptor struct {
	Ecosystem    string
	DepsSystem   string
	OSVEcosystem string
	ValidName    func(string) bool
	ValidVersion func(string) bool
}

// Resolve returns the descriptor for a supported CLI selector.
func Resolve(selector string) (Descriptor, bool) {
	switch selector {
	case "npm", "javascript", "js", "typescript", "ts":
		return Descriptor{
			Ecosystem: "npm", DepsSystem: "NPM", OSVEcosystem: "npm",
			ValidName: ValidNPMName, ValidVersion: ValidNPMVersion,
		}, true
	}
	return Descriptor{}, false
}

func ValidNPMName(name string) bool {
	if len(name) > 214 {
		return false
	}
	if strings.HasPrefix(name, "@") {
		scope, packageName, found := strings.Cut(name[1:], "/")
		return found && validNPMPart(scope) && validNPMPart(packageName)
	}
	return validNPMPart(name)
}

func validNPMPart(part string) bool {
	return npmPart.MatchString(part) && part[0] != '.' && part[0] != '_'
}

func ValidNPMVersion(version string) bool {
	// npm uses node-semver, which caps version strings at 256 characters.
	if len(version) > 256 {
		return false
	}
	parts := semver.FindStringSubmatch(version)
	if parts == nil {
		return false
	}
	for _, identifier := range strings.Split(parts[5], ".") {
		if len(identifier) > 1 && identifier[0] == '0' &&
			strings.Trim(identifier, "0123456789") == "" {
			return false
		}
	}
	return true
}
