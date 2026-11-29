package listing

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMavenListsDirectDependenciesAndScope(t *testing.T) {
	dir := t.TempDir()
	writeMavenFixture(t, dir, `<?xml version="1.0"?>
<project xmlns="http://maven.apache.org/POM/4.0.0" xmlns:foreign="https://invalid.example">
  <modelVersion>4.0.0</modelVersion>
  <parent><groupId>org.parent</groupId><artifactId>parent</artifactId><version>2.0.0</version></parent>
  <groupId>org.example</groupId><artifactId>application</artifactId><version>3.2.1</version>
  <properties>
    <group.name>org.library</group.name><minor>9</minor><core.version>1.${minor}.0</core.version>
  </properties>
  <dependencyManagement><dependencies>
    <dependency><groupId>org.bom</groupId><artifactId>excluded</artifactId><version>2.0.0</version><scope>import</scope></dependency>
  </dependencies></dependencyManagement>
  <profiles><profile><dependencies>
    <dependency><groupId>org.profiles</groupId><artifactId>excluded</artifactId><version>1.2.3</version></dependency>
  </dependencies></profile></profiles>
  <dependencies>
    <dependency><groupId>${group.name}</groupId><artifactId>core</artifactId><version>${core.version}</version></dependency>
    <dependency><groupId>org.library</groupId><artifactId>runtime</artifactId><version>${project.version}</version><scope>runtime</scope></dependency>
    <dependency><groupId>org.library</groupId><artifactId>test</artifactId><version>1.0.0</version><scope>test</scope></dependency>
    <dependency><groupId>org.library</groupId><artifactId>optional</artifactId><version>1.0.0</version><scope>test</scope><optional>true</optional></dependency>
    <dependency><groupId>org.library</groupId><artifactId>provided</artifactId><version>1.0.0</version><scope>provided</scope></dependency>
    <foreign:dependency><groupId>org.foreign</groupId><artifactId>excluded</artifactId><version>1.0.0</version></foreign:dependency>
  </dependencies>
</project><!-- end -->`)
	result, err := listMaven(dir)
	if err != nil || !result.Complete || result.Ecosystem != "maven" || result.Manifest != mavenManifest || len(result.Packages) != 5 {
		t.Fatalf("listing = %+v, error = %v", result, err)
	}
	for i, want := range []struct{ name, scope, native, raw, version string }{
		{"core", "prod", "", "${core.version}", "1.9.0"},
		{"runtime", "prod", "runtime", "${project.version}", "3.2.1"},
		{"test", "dev", "test", "1.0.0", "1.0.0"},
		{"optional", "optional", "test", "1.0.0", "1.0.0"},
		{"provided", "unknown", "provided", "1.0.0", "1.0.0"},
	} {
		row := result.Packages[i]
		if row.Package != "org.library:"+want.name || row.Scope != want.scope || value(row.NativeScope) != want.native ||
			value(row.Requirement) != want.raw || value(row.Version) != want.version || row.VersionSource != "declared" || !row.Eligible {
			t.Errorf("row %d = %+v", i, row)
		}
	}
}

func TestMavenPreservesRowsWithUnknownVersionOrSource(t *testing.T) {
	dir := t.TempDir()
	writeMavenFixture(t, dir, `<project>
  <parent><groupId>org.parent</groupId><artifactId>parent</artifactId><version>1.0.0</version></parent>
  <properties>
    <loop>${loop}</loop><dup>1.0.0</dup><dup>2.0.0</dup><env.LOCAL_TEST>1.0.0</env.LOCAL_TEST>
  </properties>
  <dependencies>
    <dependency><groupId>org.library</groupId><artifactId>bom-managed</artifactId></dependency>
    <dependency><groupId>org.library</groupId><artifactId>parent</artifactId><version>${project.parent.version}</version></dependency>
    <dependency><groupId>org.library</groupId><artifactId>loop</artifactId><version>${loop}</version></dependency>
    <dependency><groupId>org.library</groupId><artifactId>duplicate</artifactId><version>${dup}</version></dependency>
    <dependency><groupId>org.library</groupId><artifactId>environment</artifactId><version>${env.LOCAL_TEST}</version></dependency>
    <dependency><groupId>org.library</groupId><artifactId>range</artifactId><version>[1.0,2.0)</version></dependency>
    <dependency><groupId>org.library</groupId><artifactId>snapshot</artifactId><version>1.0-SNAPSHOT</version></dependency>
    <dependency><groupId>org.library</groupId><artifactId>system</artifactId><version>1.0</version><scope>system</scope><systemPath>/secrets/hidden.jar</systemPath></dependency>
    <dependency><groupId>https://user:password@repo.example</groupId><artifactId>foreign</artifactId><version>https://user:password@repo.example</version></dependency>
  </dependencies>
</project>`)
	result, err := listMaven(dir)
	if err != nil || !result.Complete || len(result.Packages) != 9 {
		t.Fatalf("listing = %+v, error = %v", result, err)
	}
	for i, row := range result.Packages {
		if row.Eligible || row.Version != nil || row.VersionSource != "unknown" || row.UnsupportedSource != (i >= 7) {
			t.Errorf("row %d = %+v", i, row)
		}
	}
	if encoded, err := json.Marshal(result); err != nil || strings.Contains(string(encoded), "password") || strings.Contains(string(encoded), "hidden.jar") {
		t.Fatalf("unsafe display %s, error = %v", encoded, err)
	}
}

func TestMavenDetectsPrivateRepositoriesAndMalformedField(t *testing.T) {
	dir := t.TempDir()
	const dep = `<dependencies><dependency><groupId>org.library</groupId><artifactId>example</artifactId><version>1.2.3</version></dependency></dependencies>`
	for _, tc := range []struct {
		repositories string
		public       bool
	}{
		{`<repositories><repository><url>https://repo.maven.apache.org/maven2/</url></repository></repositories>`, true},
		{`<repositories><repository><url>https://user:password@repo.example</url></repository></repositories>`, false},
		{`<repositories><repository><url>${inherited-url}</url></repository></repositories>`, false},
	} {
		writeMavenFixture(t, dir, "<project>"+tc.repositories+dep+"</project>")
		result, err := listMaven(dir)
		if err != nil || !result.Complete || len(result.Packages) != 1 ||
			result.Packages[0].Eligible != tc.public || result.Packages[0].UnsupportedSource == tc.public {
			t.Errorf("listing = %+v, error = %v", result, err)
		}
	}
	writeMavenFixture(t, dir, "<project>"+strings.Replace(dep, "<version>1.2.3</version>", "<version>1.2.3</version><version>2.0.0</version>", 1)+"</project>")
	result, err := listMaven(dir)
	if err != nil || result.Complete || len(result.Warnings) != 1 || len(result.Packages) != 1 || result.Packages[0].Eligible {
		t.Fatalf("duplicate field listing = %+v, error = %v", result, err)
	}
}

func TestMavenRejectsMissingOrMalformedXML(t *testing.T) {
	dir := t.TempDir()
	if _, err := listMaven(dir); err == nil || !strings.Contains(err.Error(), mavenManifest) {
		t.Fatalf("missing input error = %v", err)
	}
	for _, doc := range []string{
		"", "text<project/>", "<project", "<project>truncated", "<project/>text", "<project/><project/>",
		"<other/>", "<project xmlns=\"invalid\"/>", "<!DOCTYPE project SYSTEM \"file:///secret\"><project/>",
		"<project><dependencies/><dependencies/></project>",
	} {
		writeMavenFixture(t, dir, doc)
		if _, err := listMaven(dir); err != errInvalidMavenPOM {
			t.Errorf("malformed document error = %v", err)
		}
	}
}

func TestMavenAcceptsUTF8BOM(t *testing.T) {
	dir := t.TempDir()
	writeMavenFixture(t, dir, "\ufeff<?xml version=\"1.0\" encoding=\"UTF-8\"?><project/>")
	if result, err := listMaven(dir); err != nil || !result.Complete || len(result.Packages) != 0 {
		t.Fatalf("listing = %+v, error = %v", result, err)
	}
}

func writeMavenFixture(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, mavenManifest), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}
