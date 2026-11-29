package ecosystem

import "testing"

func TestResolveSwiftPackages(t *testing.T) {
	for _, selector := range []string{"swift", "swiftpm", "spm"} {
		desc, ok := Resolve(selector)
		if !ok || desc.Ecosystem != "swift" || desc.OSVEcosystem != "SwiftURL" || desc.Manager != "swift" ||
			desc.Manifest != "swift" || !desc.RequireVerifiedRelease {
			t.Fatalf("%s descriptor = %+v", selector, desc)
		}
		name, valid := desc.PackageName("HTTPS://GitHub.COM/Apple/Swift-NIO.GIT/")
		if !valid || name != "https://github.com/apple/swift-nio" || desc.AdvisoryName(name) != "github.com/apple/swift-nio" {
			t.Fatalf("%s canonical name = %q valid=%t", selector, name, valid)
		}
	}
}

func TestSwiftRejectsNoncanonicalInputs(t *testing.T) {
	desc, _ := Resolve("swift")
	for _, name := range []string{
		"github.com/owner/repo", "http://github.com/owner/repo", "https://example.com/owner/repo",
		"https://github.com.evil.test/owner/repo", "https://github.com:443/owner/repo",
		"https://owner:secret@github.com/owner/repo", "https://github.com/owner/repo?",
		"https://github.com/owner/repo#", "https://github.com/owner/repo/path", "https://github.com/owner/%72epo",
		"https://github.com/owner/..", "https://github.com/owner/repo//", "https://github.com/owner/.git",
		"https://github.com/owner-/repo", "https://github.com/oK/repo",
	} {
		if _, ok := desc.PackageName(name); ok {
			t.Errorf("accepted invalid repository input %q", name)
		}
	}
	for _, version := range []string{"v1.2.3", "^1.2.3", "1.2", "main", "abc123"} {
		if _, ok := desc.ExactVersion(version); ok {
			t.Errorf("accepted non-exact release %q", version)
		}
	}
	if version, ok := desc.ExactVersion("1.2.3-rc.1+build"); !ok || version != "1.2.3-rc.1+build" {
		t.Fatalf("exact prerelease = %q, %t", version, ok)
	}
}
