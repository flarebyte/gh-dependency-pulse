package ecosystem

import "testing"

func TestResolveMappedSelectors(t *testing.T) {
	for _, group := range []struct {
		selectors                                 []string
		ecosystem, system, osv, manager, manifest string
	}{
		{[]string{"go", "golang"}, "go", "GO", "Go", "go", "go"},
		{[]string{"pypi", "python", "py", "uv"}, "pypi", "PYPI", "PyPI", "uv", "pypi"},
		{[]string{"cargo", "rust"}, "cargo", "CARGO", "crates.io", "cargo", "cargo"},
		{[]string{"maven", "java", "mvn"}, "maven", "MAVEN", "Maven", "mvn", "maven"},
		{[]string{"gradle", "kotlin", "kt"}, "maven", "MAVEN", "Maven", "gradle", "gradle"},
	} {
		for _, selector := range group.selectors {
			got, ok := Resolve(selector)
			if !ok || !got.RequireVerifiedRelease || got.Ecosystem != group.ecosystem || got.DepsSystem != group.system ||
				got.OSVEcosystem != group.osv || got.Manager != group.manager || got.Manifest != group.manifest {
				t.Errorf("unexpected mapping for %q: %+v", selector, got)
			}
		}
	}
}

func TestMappedPackageNames(t *testing.T) {
	for _, tc := range []struct {
		selector, raw, want string
	}{
		{"go", "github.com/Example/Lib/v2", "github.com/Example/Lib/v2"},
		{"go", "gopkg.in/yaml.v3", "gopkg.in/yaml.v3"},
		{"go", "net/http", ""},
		{"go", "github.com/Example/Lib/v1", ""},
		{"go", "github.com/Example/Lib/v2@latest", ""},
		{"go", "https://github.com/Example/Lib", ""},
		{"go", "example.com/path/../name", ""},
		{"pypi", "Typing_.--Extensions", "typing-extensions"},
		{"pypi", "A", "a"},
		{"pypi", "requests[socks]", ""},
		{"pypi", "name @ https://example.com/distribution", ""},
		{"pypi", "../local", ""},
		{"cargo", "My_Crate", "My_Crate"},
		{"cargo", "-options", ""},
		{"cargo", "1crate", ""},
		{"cargo", "some.crate", ""},
		{"cargo", "a/b", ""},
		{"maven", "org.example:artifact", "org.example:artifact"},
		{"maven", "org.example:some-artifact.jar", "org.example:some-artifact.jar"},
		{"maven", "org.example:artifact:version", ""},
		{"gradle", "org.example:artifact@jar", ""},
		{"gradle", "--option:artifact", ""},
		{"maven", "org.example:", ""},
		{"maven", ":artifact", ""},
	} {
		d, _ := Resolve(tc.selector)
		got, ok := d.PackageName(tc.raw)
		if got != tc.want || ok != (tc.want != "") {
			t.Errorf("%s name %q: got (%q,%v), want %q", tc.selector, tc.raw, got, ok, tc.want)
		}
	}
}

func TestMappedExactVersions(t *testing.T) {
	for _, tc := range []struct {
		selector, raw, want string
	}{
		{"go", "v0.0.0-20250102030405-abcdef123456", "v0.0.0-20250102030405-abcdef123456"},
		{"go", "v2.1.1-0.20250102030405-abcdef123456", "v2.1.1-0.20250102030405-abcdef123456"},
		{"go", "v2.1.1+incompatible", "v2.1.1+incompatible"},
		{"go", "v0.0.0-20250231030405-abcdef123456", ""},
		{"go", "v1.2.3+build", ""},
		{"go", "v1.2", ""},
		{"go", "latest", ""},
		{"pypi", "V02.03.0-preview_01-02_dev+LINUX-001", "2.3.0rc1.post2.dev0+linux.1"},
		{"pypi", "01!02.003-BETA-4.rev_5", "1!2.3b4.post5"},
		{"pypi", "0!1.0-ALPHA", "1.0a0"},
		{"pypi", "1.2", "1.2"},
		{"pypi", "1.2.0", "1.2.0"},
		{"pypi", "2.32.04", "2.32.4"},
		{"pypi", "2.32.*", ""},
		{"pypi", "1.2+K", ""},
		{"pypi", "==2.32.4", ""},
		{"pypi", "~=2.32", ""},
		{"cargo", "1.2.3-rc.1+Build.001", "1.2.3-rc.1+Build.001"},
		{"cargo", "^1.2.3", ""},
		{"cargo", "1.2.3-rc.01", ""},
		{"cargo", "1.2", ""},
		{"cargo", "v1.2.3", ""},
		{"maven", "32.1.0-jre", "32.1.0-jre"},
		{"gradle", "1.2.3.Final", "1.2.3.Final"},
		{"gradle", "1.2.3+build", "1.2.3+build"},
		{"maven", "1.2.3-SNAPSHOT", ""},
		{"maven", "LATEST", ""},
		{"gradle", "latest.release", ""},
		{"gradle", "1.2.+", ""},
		{"maven", "[1.0,2.0)", ""},
		{"maven", "${version}", ""},
	} {
		d, _ := Resolve(tc.selector)
		got, ok := d.ExactVersion(tc.raw)
		if got != tc.want || ok != (tc.want != "") {
			t.Errorf("%s version %q: got (%q,%v), want %q", tc.selector, tc.raw, got, ok, tc.want)
		}
	}
}

func TestGoModuleReleaseMajorVersion(t *testing.T) {
	d, _ := Resolve("go")
	for _, tc := range []struct {
		name, version string
		valid         bool
	}{
		{"github.com/Example/Lib/v2", "v2.1.3", true},
		{"github.com/Example/Lib/v2", "v1.1.3", false},
		{"github.com/Example/Lib", "v2.1.3", false},
		{"github.com/Example/Lib", "v2.1.3+incompatible", true},
		{"gopkg.in/yaml.v3", "v3.1.3", true},
		{"net/http", "v1.1.3", false},
	} {
		if got := d.ValidRelease(tc.name, tc.version); got != tc.valid {
			t.Errorf("ValidRelease(%q, %q) = %v, want %v", tc.name, tc.version, got, tc.valid)
		}
	}
}
