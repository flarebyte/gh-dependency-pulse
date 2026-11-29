package listing

import (
	"reflect"
	"testing"
)

func TestGradleSyntaxRootDeclarations(t *testing.T) {
	input := `
		buildscript { dependencies { classpath("build:plugin:1.0") } }
		subprojects { dependencies { implementation("child:unused:1.0") } }
		project(":leaf") { dependencies { implementation("child:leaf:1.0") } }
		val fake = /fake
			dependencies { implementation("fake:unused:1.0") }
		/
		val fakeDollar = $/fake
			dependencies { implementation("fake:unused:1.0") }
		/$
		val ignored = "dependencies { implementation('fake:unused:1.0') }"
		repositories { mavenCentral() }
		dependencies {
			// api("comment:ignored:1")
			/* block /* nested braces { */ commented } */
			api("sample:one:1.0", "sample:two:2.0")
			runtimeOnly 'sample:runtime:3.0'
			testImplementation(libs.sample.test)
			implementation(group = "sample", name = "named", version = "4.0")
			implementation group: 'sample', name: 'groovy', version: '5.0'
			"custom"("sample:custom:6.0")
			add("others", "sample:others:7.0")
			constraints { implementation("constraint:ignored:8.0") }
		}
		dependencies.add("custom2", "sample:custom2:8.0")
	`
	want := []gradleDeclaration{
		{Configuration: "api", Literal: "sample:one:1.0"},
		{Configuration: "api", Literal: "sample:two:2.0"},
		{Configuration: "runtimeOnly", Literal: "sample:runtime:3.0"},
		{Configuration: "testImplementation", Alias: "sample.test"},
		{Configuration: "implementation", Literal: "sample:named:4.0"},
		{Configuration: "implementation", Literal: "sample:groovy:5.0"},
		{Configuration: "custom", Literal: "sample:custom:6.0"},
		{Configuration: "others", Literal: "sample:others:7.0"},
		{Configuration: "custom2", Literal: "sample:custom2:8.0"},
	}
	got, complete, err := parseGradleDeclarations([]byte(input))
	if err != nil || !complete || !reflect.DeepEqual(got, want) {
		t.Fatalf("declarations = %#v, complete = %t, error = %v", got, complete, err)
	}
}

func TestGradleSyntaxComputationsAndSources(t *testing.T) {
	input := `
		apply(from = "script-that-stays-unread.gradle")
		allprojects { dependencies { api("indirect:ignored:1") } }
		dependencies {
			implementation("example:interpolated:${if (true) "1" else "2"}")
			runtimeOnly("example:concatenated:" + artifactVersion)
			implementation("example:configured:1") { version { strictly(versionVar) } }
			implementation(group = "example", name = "mapped", version = artifactVersion)
			testImplementation(project(":example"))
			testImplementation(files("private/local.jar"))
			implementation(platform("example:platform:1"))
			implementation(libs.sample.get())
		}
	`
	want := []gradleDeclaration{
		{Configuration: "implementation", Literal: "example:interpolated", Computed: true},
		{Configuration: "runtimeOnly", Literal: "example:concatenated", Computed: true},
		{Configuration: "implementation", Literal: "example:configured:1", Computed: true},
		{Configuration: "implementation", Literal: "example:mapped", Computed: true},
		{Configuration: "testImplementation", Unsupported: true},
		{Configuration: "testImplementation", Unsupported: true},
		{Configuration: "implementation", Literal: "example:platform:1", Unsupported: true},
		{Configuration: "implementation", Alias: "sample.get", Computed: true},
	}
	got, complete, err := parseGradleDeclarations([]byte(input))
	if err != nil || complete || !reflect.DeepEqual(got, want) {
		t.Fatalf("declarations = %#v, complete = %t, error = %v", got, complete, err)
	}
}

func TestGradleSyntaxAlternateRootRepositories(t *testing.T) {
	input := `
		dependencies { implementation('example:dependency:1') }
		repositories { mavenCentral(); mavenLocal() }
	`
	got, complete, err := parseGradleDeclarations([]byte(input))
	if err != nil || !complete || len(got) != 1 || !got[0].Unsupported {
		t.Fatalf("declarations = %#v, complete = %t, error = %v", got, complete, err)
	}
}

func TestGradleSyntaxRejectsMalformedInput(t *testing.T) {
	for _, input := range []string{
		"\xff", "dependencies { implementation(",
		"dependencies { implementation]", "/* unterminated",
		"dependencies { implementation(\"unterminated) }",
		"val unknown = /unterminated",
	} {
		if _, _, err := parseGradleDeclarations([]byte(input)); err == nil {
			t.Errorf("accepted malformed script %q", input)
		}
	}
}
