package ecosystem

import (
	"strings"
	"testing"
)

func TestValidNPMName(t *testing.T) {
	for _, name := range []string{"example", "@scope/Example-package", "@scope/-example", "legacy_Name", strings.Repeat("x", 214)} {
		if !ValidNPMName(name) {
			t.Errorf("valid npm name rejected: %q", name)
		}
	}
	for _, name := range []string{"", "@scope", "@scope/", "@/example", "@scope/%2F", "a/b", "node:fs", ".hidden", "_hidden", "-example", "--example", strings.Repeat("x", 215)} {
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

func TestResolve(t *testing.T) {
	for _, selector := range []string{"npm", "javascript", "js", "typescript", "ts"} {
		descriptor, ok := Resolve(selector)
		if !ok || descriptor.RequireVerifiedRelease || descriptor.Ecosystem != "npm" || descriptor.DepsSystem != "NPM" || descriptor.OSVEcosystem != "npm" {
			t.Fatalf("unexpected descriptor for %q: %+v", selector, descriptor)
		}
		if !descriptor.ValidName("@scope/example") || !descriptor.ValidVersion("1.2.3") {
			t.Errorf("unexpected validators for %q", selector)
		}
	}
	for _, selector := range []string{"NPM", "node", "swift", ""} {
		if _, ok := Resolve(selector); ok {
			t.Errorf("unsupported selector accepted: %q", selector)
		}
	}
}
