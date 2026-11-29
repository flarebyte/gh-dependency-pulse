package listing

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGradleCatalogResolve(t *testing.T) {
	catalog, err := parseGradleCatalog([]byte(`
[versions]
kotlin = "2.1.0"
rich = { strictly = "[1, 2)", prefer = "1.1" }
[libraries]
"kotlin-core" = { group = "org.jetbrains.kotlin", name = "kotlin-stdlib", version.ref = "kotlin" }
"logging_api" = "org.slf4j:slf4j-api:2.0.17"
"empty-version" = "org.example:empty:"
"versionless" = { module = "org.example:versionless" }
"rich-pref" = { module = "org.example:rich", version.ref = "rich" }
"unbound" = { module = "org.example:unbound", version.ref = "missing" }
"other-rich" = { module = "org.example:other", version = { strictly = "1.0.0" } }
"conflict-row" = "org.example:a:1.0"
"conflict_row" = "org.example:b:1.0"
"credential" = "https://secret@example.test:invalid:1.0"
[bundles]
test = ["logging_api"]
`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		alias, coordinate, version string
		ok, unsupportedVersion     bool
	}{
		{"libs.kotlin.core", "org.jetbrains.kotlin:kotlin-stdlib", "2.1.0", true, false},
		{"logging.api", "org.slf4j:slf4j-api", "2.0.17", true, false},
		{"empty.version", "org.example:empty", "", true, true},
		{"versionless", "org.example:versionless", "", true, false},
		{"rich.pref", "org.example:rich", "", true, true},
		{"unbound", "org.example:unbound", "", true, true},
		{"other.rich", "org.example:other", "", true, true},
		{"conflict.row", "", "", false, false},
		{"bundles.test", "", "", false, false},
		{"credential", "", "", false, false},
		{"missing", "", "", false, false},
	} {
		t.Run(tc.alias, func(t *testing.T) {
			coordinate, version, ok, unsupportedVersion := catalog.resolve(tc.alias)
			if coordinate != tc.coordinate || version != tc.version || ok != tc.ok || unsupportedVersion != tc.unsupportedVersion {
				t.Fatalf("resolve(%q) = %q, %q, %t, %t", tc.alias, coordinate, version, ok, unsupportedVersion)
			}
		})
	}
}

func TestInvalidGradleCatalog(t *testing.T) {
	for _, source := range []string{"[libraries", "[libraries]\ntest = 'a:b:c'\ntest = 'a:b:d'"} {
		if _, err := parseGradleCatalog([]byte(source)); err == nil {
			t.Errorf("accepted invalid TOML %q", source)
		}
	}
}

func TestLoadGradleCatalog(t *testing.T) {
	dir := t.TempDir()
	catalog, err := loadGradleCatalog(dir)
	if err != nil || len(catalog.libraries) != 0 {
		t.Fatalf("missing catalog = %+v / %v", catalog, err)
	}
	path := filepath.Join(dir, gradleCatalogPath)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[libraries]\ncore = 'org.example:core:1.2'"), 0600); err != nil {
		t.Fatal(err)
	}
	catalog, err = loadGradleCatalog(dir)
	if err != nil {
		t.Fatal(err)
	}
	name, version, ok, unsupported := catalog.resolve("core")
	if !ok || unsupported || name != "org.example:core" || version != "1.2" {
		t.Fatalf("loaded alias = %q, %q, %t, %t", name, version, ok, unsupported)
	}
}
