package ecosystem

import (
	"regexp"
	"strings"

	"golang.org/x/mod/module"
)

var (
	pubName      = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)
	cargoName    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}$`)
	mavenName    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]*(\.[A-Za-z0-9_-]+)*:[A-Za-z0-9_][A-Za-z0-9_-]*(\.[A-Za-z0-9_-]+)*$`)
	mavenVersion = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*(\+[A-Za-z0-9][A-Za-z0-9._-]*)?$`)
)

func validGoName(name string) bool {
	return module.CheckPath(name) == nil
}

func validGoVersion(version string) bool {
	if version == "" || module.CanonicalVersion(version) != version {
		return false
	}
	if module.IsPseudoVersion(version) {
		_, err := module.PseudoVersionTime(version)
		return err == nil
	}
	return true
}

func validGoRelease(name, version string) bool {
	return module.Check(name, version) == nil
}

func validMavenVersion(version string) bool {
	lower := strings.ToLower(version)
	switch lower {
	case "latest", "release", "snapshot":
		return false
	}
	return len(version) <= 256 && !strings.HasPrefix(lower, "latest.") &&
		!strings.HasSuffix(lower, "-snapshot") && mavenVersion.MatchString(version)
}
