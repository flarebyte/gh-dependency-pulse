package listing

import (
	"bytes"
	"strings"
	"testing"
)

func TestPlanGradleEdit(t *testing.T) {
	for _, tc := range []struct {
		name, build, settings, before, after string
	}{
		{
			name: "Kotlin CRLF and BOM", build: "build.gradle.kts", settings: "settings.gradle.kts",
			before: "\ufeffplugins { kotlin(\"jvm\") version \"2.1.20\" }\r\nrepositories { mavenCentral() }\r\ndependencies {\r\n\timplementation(\"org.example:present:2.0\") // keep\r\n}\r\n",
			after:  "\ufeffplugins { kotlin(\"jvm\") version \"2.1.20\" }\r\nrepositories { mavenCentral() }\r\ndependencies {\r\n\timplementation(\"org.example:present:2.0\") // keep\r\n\timplementation(\"org.example:target:1.0!!\")\r\n}\r\n",
		},
		{
			name: "Groovy inline", build: "build.gradle", settings: "settings.gradle",
			before: "plugins { id 'org.jetbrains.kotlin.jvm' version '2.1.20' }\nrepositories { mavenCentral() }\ndependencies {}",
			after:  "plugins { id 'org.jetbrains.kotlin.jvm' version '2.1.20' }\nrepositories { mavenCentral() }\ndependencies {\n    implementation(\"org.example:target:1.0!!\")\n}",
		},
		{
			name: "Kotlin canonical plugin and existing pin", build: "build.gradle.kts", settings: "settings.gradle.kts",
			before: "plugins { id(\"org.jetbrains.kotlin.jvm\") version(\"2.1.20\") }\nrepositories { mavenCentral() }\ndependencies { implementation(\"org.example:target:1.0!!\") }\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeGradleInputs(t, dir, map[string]string{tc.build: tc.before, tc.settings: "// comment\n\nrootProject.name = \"sample\"\n"})
			edit, err := PlanGradleEdit(dir, "org.example:target", "1.0")
			if err != nil {
				t.Fatal(err)
			}
			if edit.File != tc.build || string(edit.Before) != tc.before || string(edit.After) != tc.after {
				t.Fatalf("unexpected edit: file=%q before=%q after=%q", edit.File, edit.Before, edit.After)
			}
			src, err := readInput(dir, tc.build)
			if err != nil || !bytes.Equal(src, edit.Before) {
				t.Fatalf("original changed: %q, %v", src, err)
			}
			if edit.After != nil {
				writeGradleInputs(t, dir, map[string]string{tc.build: tc.after})
			}
			again, err := PlanGradleEdit(dir, "org.example:target", "1.0")
			if err != nil || again.After != nil {
				t.Fatalf("strict pin must be idempotent: after=%q err=%v", again.After, err)
			}
		})
	}
}

func TestPlanGradleEditRejectsUnsupportedDeclarations(t *testing.T) {
	const prefix = "plugins { kotlin(\"jvm\") version \"2.1.20\" }\nrepositories { mavenCentral() }\n"
	for name, source := range map[string]string{
		"missing dependencies":        prefix,
		"duplicate dependencies":      prefix + "dependencies {}\ndependencies {}",
		"computed dependency":         prefix + "dependencies { implementation(coords) }",
		"catalog alias":               prefix + "dependencies { implementation(libs.core) }",
		"dependency constraints":      prefix + "dependencies { constraints { implementation(\"org.example:target:1.0\") } }",
		"dependency on project":       prefix + "dependencies { implementation(project(\":other\")) }",
		"named strict modifier":       prefix + "dependencies { implementation(group = \"org.example\", name = \"target\", version = \"1.0!!\") }",
		"plain version":               prefix + "dependencies { implementation(\"org.example:target:1.0\") }",
		"other configuration":         prefix + "dependencies { testImplementation(\"org.example:target:1.0!!\") }",
		"duplicate target":            prefix + "dependencies { implementation(\"org.example:target:1.0!!\"); implementation(\"org.example:target:1.0!!\") }",
		"dynamic target version":      prefix + "dependencies { implementation(\"org.example:target:1.+\") }",
		"unsupported repository":      strings.Replace(prefix, "mavenCentral()", "mavenLocal()", 1) + "dependencies {}",
		"missing repository":          strings.Replace(prefix, "repositories { mavenCentral() }\n", "", 1) + "dependencies {}",
		"empty repository":            strings.Replace(prefix, "mavenCentral()", "", 1) + "dependencies {}",
		"plugin application disabled": strings.Replace(prefix, "version \"2.1.20\"", "version \"2.1.20\" apply false", 1) + "dependencies {}",
		"configuration override":      prefix + "dependencies {}\nconfigurations.all { resolutionStrategy.force(\"org.example:target:2.0\") }",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeGradleInputs(t, dir, map[string]string{"build.gradle.kts": source, "settings.gradle.kts": ""})
			if _, err := PlanGradleEdit(dir, "org.example:target", "1.0"); err == nil {
				t.Fatal("accepted unsupported build file")
			}
		})
	}
}

func TestPlanGradleEditRejectsUnsupportedSettings(t *testing.T) {
	const source = "plugins { kotlin(\"jvm\") version \"2.1.20\" }\nrepositories { mavenCentral() }\ndependencies {}\n"
	for name, extra := range map[string]map[string]string{
		"missing settings":   {},
		"ambiguous settings": {"settings.gradle": "", "settings.gradle.kts": ""},
		"composite":          {"settings.gradle.kts": "includeBuild(\"../other\")"},
		"subproject":         {"settings.gradle.kts": "include(\":sub\")"},
		"buildSrc":           {"settings.gradle.kts": "", "buildSrc/build.gradle.kts": ""},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			extra["build.gradle.kts"] = source
			writeGradleInputs(t, dir, extra)
			if _, err := PlanGradleEdit(dir, "org.example:target", "1.0"); err == nil {
				t.Fatal("accepted unsupported project settings")
			}
		})
	}
}

func TestGradleListingStrictPin(t *testing.T) {
	dir := t.TempDir()
	writeGradleInputs(t, dir, map[string]string{"build.gradle.kts": "dependencies { implementation(\"org.example:target:1.0!!\") }"})
	result, err := listGradle(dir)
	if err != nil {
		t.Fatal(err)
	}
	row := result.Packages[0]
	if value(row.Requirement) != "1.0!!" || value(row.Version) != "1.0" || row.VersionSource != "declared" || !row.Eligible {
		t.Fatalf("unexpected strict declaration: %+v", row)
	}
	writeGradleInputs(t, dir, map[string]string{"gradle.lockfile": "org.example:target:2.0=compileClasspath\nempty=\n"})
	result, err = listGradle(dir)
	if err != nil {
		t.Fatal(err)
	}
	if row := result.Packages[0]; row.Eligible || row.Version != nil {
		t.Fatalf("strict declaration conflicts with higher resolution: %+v", row)
	}
}
