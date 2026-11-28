package ecosystem

import (
	"strings"
	"testing"
)

func TestValidNPMName(t *testing.T) {
	for _, name := range []string{"example", "@scope/Example-package", "legacy_Name", strings.Repeat("x", 214)} {
		if !ValidNPMName(name) {
			t.Errorf("valid npm name rejected: %q", name)
		}
	}
	for _, name := range []string{"", "@scope", "@scope/", "@/example", "@scope/%2F", "a/b", "node:fs", ".hidden", "_hidden", strings.Repeat("x", 215)} {
		if ValidNPMName(name) {
			t.Errorf("invalid npm name accepted: %q", name)
		}
	}
}

func TestValidNPMVersion(t *testing.T) {
	for _, version := range []string{"0.0.0", "1.2.3-rc.0+build.01", "1.2.3-01alpha"} {
		if !ValidNPMVersion(version) {
			t.Errorf("valid version rejected: %q", version)
		}
	}
	for _, version := range []string{"1.2", "v1.2.3", "1.02.3", "1.2.3-01", "1.2.3+", "^1.2.3", "1.2.3+" + strings.Repeat("x", 251)} {
		if ValidNPMVersion(version) {
			t.Errorf("invalid version accepted: %q", version)
		}
	}
}

func TestIsNPM(t *testing.T) {
	for _, selector := range []string{"npm", "javascript", "js", "typescript", "ts"} {
		if !IsNPM(selector) {
			t.Errorf("npm selector rejected: %q", selector)
		}
	}
	for _, selector := range []string{"NPM", "node", "go", ""} {
		if IsNPM(selector) {
			t.Errorf("unsupported selector accepted: %q", selector)
		}
	}
}
