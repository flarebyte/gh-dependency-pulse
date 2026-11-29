package listing

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGradleLockConfigurationMatching(t *testing.T) {
	lock, err := parseGradleLock([]byte(`
# generated
org.example:a:1.2.3=compileClasspath, runtimeClasspath
org.example:a:1.9.0=testCompileClasspath
org.example:a:1.9.1=testRuntimeClasspath
org.example:a:3.9.0=custom
org.example:b:1.0.0=runtimeClasspath
org.example:c:2.0.0=classpath
empty=annotationProcessor
`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		coordinate, config, requirement, want string
		conflict                              bool
	}{
		{"org.example:a", "implementation", "[1.0,2.0)", "1.2.3", false},
		{"org.example:a", "api", "1.+", "1.2.3", false},
		{"org.example:a", "implementation", "1.2.3", "1.2.3", false},
		{"org.example:a", "implementation", "1.2.0", "1.2.3", false},
		{"org.example:a", "implementation", "1.2.4", "", true},
		{"org.example:a", "testImplementation", "", "", true},
		{"org.example:a", "testCompileOnly", "[1.9,2.0]", "1.9.0", false},
		{"org.example:a", "testRuntimeOnly", "1.9.2", "", true},
		{"org.example:a", "custom", "", "3.9.0", false},
		{"org.example:b", "compileOnly", "", "", false},
		{"org.example:b", "runtimeOnly", "", "1.0.0", false},
		{"org.example:c", "implementation", "", "", false},
		{"org.example:b", "annotationProcessor", "1.0.0", "", true},
	} {
		got, conflict := lock.resolve(tc.coordinate, tc.config, tc.requirement)
		if got != tc.want || conflict != tc.conflict {
			t.Errorf("resolve(%q, %q, %q) = %q, %t, want %q, %t", tc.coordinate, tc.config, tc.requirement, got, conflict, tc.want, tc.conflict)
		}
	}
}

func TestGradleLockInvalidInput(t *testing.T) {
	for _, input := range []string{"org.example:a:1.0", "a:1.0=example", "org.example:a:=example", "org.example:a:1.0=,runtime", "empty=../x"} {
		if _, err := parseGradleLock([]byte(input)); err == nil {
			t.Errorf("accepted invalid lock %q", input)
		}
	}
	if _, err := parseGradleLock([]byte("empty=\r\n")); err != nil {
		t.Fatal(err)
	}
}

func TestGradleRangeEvidence(t *testing.T) {
	for _, tc := range []struct {
		requirement, version string
		match                bool
	}{
		{"1.2.+", "1.2.9", true},
		{"1.2", "1.2.0", true},
		{"1.2.0", "1.2", false},
		{"1.2.0-rc1", "1.2.0", false},
		{"1.2.+", "1.2.9-beta", false},
		{"(,1.2]", "1.2.0", false},
		{"[1.2.0,2.0.0)", "1.3.0", true},
		{"(1.2.0,2.0.0]", "1.2.0", false},
		{"(,)", "1.2.0", false},
		{"( ,  )", "1.2.0", false},
		{"[1.2]", "1.2.0", false},
		{"[1.alpha,2.0]", "1.2.0", false},
		{"latest.release", "1.9.0", false},
		{"", "1.9.0-SNAPSHOT", false},
	} {
		if got := gradleRequirementMatches(tc.requirement, tc.version); got != tc.match {
			t.Errorf("%q accepts %q = %t, want %t", tc.requirement, tc.version, got, tc.match)
		}
	}
}

func TestLoadGradleLock(t *testing.T) {
	dir := t.TempDir()
	lock, err := loadGradleLock(dir)
	if err != nil || len(lock.entries) != 0 {
		t.Fatalf("missing lock = %+v / %v", lock, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "gradle.lockfile"), []byte("org.example:core:1.2=implementation"), 0600); err != nil {
		t.Fatal(err)
	}
	lock, err = loadGradleLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if version, conflict := lock.resolve("org.example:core", "implementation", "1.2"); version != "1.2" || conflict {
		t.Fatalf("loaded pin = %q / %t", version, conflict)
	}
}
