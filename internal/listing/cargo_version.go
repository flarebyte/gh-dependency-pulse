package listing

import (
	"strings"

	"github.com/flarebyte/gh-dependency-pulse/internal/ecosystem"
	"golang.org/x/mod/semver"
)

// Cargo's bare version syntax is a caret requirement. Only an explicit
// equality operator and a full version can establish a declaration pin.
func cargoExact(requirement string) string {
	version, ok := strings.CutPrefix(strings.TrimSpace(requirement), "=")
	if !ok {
		return ""
	}
	descriptor, _ := ecosystem.Resolve("cargo")
	version, _ = descriptor.ExactVersion(strings.TrimSpace(version))
	// Build metadata does not constrain a Cargo version requirement.
	if strings.Contains(version, "+") {
		return ""
	}
	return version
}

func cargoMatches(requirement, version string) bool {
	descriptor, _ := ecosystem.Resolve("cargo")
	if _, ok := descriptor.ExactVersion(version); !ok || len(requirement) > 4096 {
		return false
	}
	candidate := cargoVersionParts(version)
	pre := semver.Prerelease("v"+version) != ""
	preAllowed := !pre
	for _, term := range strings.Split(requirement, ",") {
		op, bound, prefix := cargoComparator(term)
		if prefix < 0 || !cargoCompare(version, candidate, op, bound, prefix) {
			return false
		}
		if pre && semver.Prerelease("v"+bound) != "" {
			expected := cargoVersionParts(bound)
			preAllowed = preAllowed || cargoPrefix(candidate, expected, 3)
		}
	}
	return preAllowed
}

func cargoComparator(raw string) (op, bound string, prefix int) {
	bound = strings.TrimSpace(raw)
	op = "^"
	explicit := false
	for _, candidate := range []string{">=", "<=", "=", ">", "<", "~", "^"} {
		if strings.HasPrefix(bound, candidate) {
			op = candidate
			explicit = true
			bound = strings.TrimSpace(bound[len(candidate):])
			break
		}
	}
	descriptor, _ := ecosystem.Resolve("cargo")
	if _, ok := descriptor.ExactVersion(bound); ok {
		return op, bound, 3
	}
	parts := strings.Split(bound, ".")
	if len(parts) > 3 {
		return op, "", -1
	}
	for i, part := range parts {
		if part == "*" || strings.EqualFold(part, "x") {
			if explicit || i != len(parts)-1 {
				return op, "", -1
			}
			parts = parts[:i]
			op = "="
			break
		}
		if part == "" || strings.Trim(part, "0123456789") != "" || len(part) > 1 && part[0] == '0' {
			return op, "", -1
		}
	}
	prefix = len(parts)
	for len(parts) < 3 {
		parts = append(parts, "0")
	}
	bound = strings.Join(parts, ".")
	if _, ok := descriptor.ExactVersion(bound); !ok {
		return op, "", -1
	}
	return op, bound, prefix
}

func cargoVersionParts(version string) []string {
	base, _, _ := strings.Cut(version, "+")
	base, _, _ = strings.Cut(base, "-")
	return strings.Split(base, ".")
}

func cargoPrefix(candidate, bound []string, n int) bool {
	for i := 0; i < n; i++ {
		if candidate[i] != bound[i] {
			return false
		}
	}
	return true
}

func cargoCompare(version string, candidate []string, op, bound string, prefix int) bool {
	expected := cargoVersionParts(bound)
	cmp := semver.Compare("v"+version, "v"+bound)
	same := cargoPrefix(candidate, expected, prefix)
	// Incomplete inequality bounds compare only their declared components.
	if same && prefix < 3 {
		cmp = 0
	}
	switch op {
	case "=":
		return cmp == 0
	case ">":
		return cmp > 0
	case ">=":
		return cmp >= 0
	case "<":
		return cmp < 0
	case "<=":
		return cmp <= 0
	case "~":
		return cmp >= 0 && cargoPrefix(candidate, expected, min(prefix, 2))
	case "^":
		width := 1
		for width < prefix && expected[width-1] == "0" {
			width++
		}
		return cmp >= 0 && cargoPrefix(candidate, expected, width)
	default:
		return false
	}
}
