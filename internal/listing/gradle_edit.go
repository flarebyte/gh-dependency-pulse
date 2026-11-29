package listing

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/flarebyte/gh-dependency-pulse/internal/ecosystem"
)

// GradleEdit describes a verified build file and the proposed replacement.
type GradleEdit struct {
	File          string
	Before, After []byte // After is nil when the strict pin is already present.
}

// PlanGradleEdit validates the supported root Kotlin/JVM project shape and
// prepares an implementation dependency edit without writing to the project.
func PlanGradleEdit(dir, name, version string) (GradleEdit, error) {
	descriptor, _ := ecosystem.Resolve("gradle")
	pkg, valid := descriptor.PackageName(name)
	exact, validVersion := descriptor.ExactVersion(version)
	if !valid || pkg != name || !validVersion || exact != version || !descriptor.ValidRelease(name, version) {
		return GradleEdit{}, errors.New("Gradle install requires a literal coordinate and exact release version")
	}
	if err := checkGradleSettings(dir); err != nil {
		return GradleEdit{}, err
	}
	file, err := gradleBuildFile(dir)
	if err != nil {
		return GradleEdit{}, err
	}
	src, err := readGradleEditFile(dir, file)
	if err != nil {
		return GradleEdit{}, err
	}
	tokens, err := lexGradle(src)
	if err != nil {
		return GradleEdit{}, err
	}
	open, err := gradleEditDependencies(tokens, file == "build.gradle")
	if err != nil {
		return GradleEdit{}, err
	}
	pin := version + "!!"
	pinned, err := gradleEditHasPin(tokens, open, name, pin)
	if err != nil {
		return GradleEdit{}, err
	}
	edit := GradleEdit{File: file, Before: src}
	if !pinned {
		edit.After = insertGradlePin(src, tokens, open, name+":"+pin)
	}
	return edit, nil
}

func readGradleEditFile(dir, file string) ([]byte, error) {
	info, err := os.Lstat(filepath.Join(dir, file))
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("Gradle project requires a regular local " + file)
	}
	return readInput(dir, file)
}

func checkGradleSettings(dir string) error {
	if _, err := os.Lstat(filepath.Join(dir, "buildSrc")); !errors.Is(err, fs.ErrNotExist) {
		return errors.New("Gradle install does not support buildSrc")
	}
	file := ""
	for _, candidate := range []string{"settings.gradle", "settings.gradle.kts"} {
		_, err := os.Lstat(filepath.Join(dir, candidate))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || file != "" {
			return errors.New("Gradle install requires one local settings file")
		}
		file = candidate
	}
	if file == "" {
		return errors.New("Gradle install requires one local settings file")
	}
	src, err := readGradleEditFile(dir, file)
	if err != nil {
		return err
	}
	tokens, err := lexGradle(src)
	if err != nil {
		return err
	}
	stmt := gradleTrim(tokens)
	if len(stmt) == 0 || len(stmt) == 5 && gradleIdentifier(stmt[0], "rootProject") &&
		stmt[1].kind == '.' && gradleIdentifier(stmt[2], "name") && stmt[3].kind == '=' && stmt[4].kind == 's' {
		return nil
	}
	return errors.New("Gradle install requires single-project settings with at most a literal rootProject.name")
}

func gradleEditDependencies(tokens []gradleToken, groovy bool) (int, error) {
	deps, repos, plugins := -1, -1, -1
	for i := 0; i < len(tokens); {
		start := i
		i = gradleStatementEnd(tokens, i)
		stmt := gradleTrim(tokens[start:i])
		if len(stmt) == 0 {
			continue
		}
		switch stmt[0].text {
		case "dependencies":
			if deps >= 0 || !gradleEditBlock(stmt, start) {
				return 0, errors.New("Gradle install requires one root dependencies block")
			}
			deps = start + 1
		case "repositories":
			if repos >= 0 || !gradleEditBlock(stmt, start) || !gradleCentralRepositories(tokens, start+1) ||
				len(gradleTrim(stmt[2:len(stmt)-1])) == 0 {
				return 0, errors.New("Gradle install requires a root Maven Central repositories block")
			}
			repos = start + 1
		case "plugins":
			if plugins >= 0 || !gradleEditBlock(stmt, start) || !gradleEditKotlinPlugin(gradleTrim(stmt[2:len(stmt)-1]), groovy) {
				return 0, errors.New("Gradle install requires a literal Kotlin/JVM plugin")
			}
			plugins = start + 1
		default:
			if !gradleUnrelatedStatement(stmt) {
				return 0, errors.New("unsupported top-level statement in Gradle build file")
			}
		}
	}
	if plugins < 0 || repos < 0 || deps < 0 {
		return 0, errors.New("Gradle install requires a Kotlin/JVM plugin and root repositories and dependencies blocks")
	}
	return deps, nil
}

func gradleIdentifier(token gradleToken, value string) bool {
	return token.kind == 'i' && token.text == value
}

func gradleEditBlock(stmt []gradleToken, start int) bool {
	return len(stmt) >= 3 && stmt[0].kind == 'i' && stmt[1].kind == '{' && stmt[1].end == start+len(stmt)-1
}

func gradleEditKotlinPlugin(stmt []gradleToken, groovy bool) bool {
	if len(stmt) < 4 || stmt[0].kind != 'i' {
		return false
	}
	method := stmt[0].text
	argument, end := gradlePluginArgument(stmt[1:], groovy)
	if (method != "id" || argument != "org.jetbrains.kotlin.jvm") && (method != "kotlin" || groovy || argument != "jvm") {
		return false
	}
	remaining := stmt[end+1:]
	if len(remaining) < 2 || !gradleIdentifier(remaining[0], "version") {
		return false
	}
	version, consumed := gradlePluginArgument(remaining[1:], true)
	if version == "" || consumed+1 != len(remaining) {
		return false
	}
	descriptor, _ := ecosystem.Resolve("gradle")
	_, valid := descriptor.ExactVersion(version)
	return valid
}

func gradlePluginArgument(tokens []gradleToken, bare bool) (string, int) {
	switch {
	case len(tokens) >= 3 && tokens[0].kind == '(' && tokens[1].kind == 's' && tokens[2].kind == ')':
		return tokens[1].text, 3
	case bare && len(tokens) >= 1 && tokens[0].kind == 's':
		return tokens[0].text, 1
	default:
		return "", 0
	}
}

func gradleUnrelatedStatement(stmt []gradleToken) bool {
	if stmt[0].kind != 'i' {
		return false
	}
	switch stmt[0].text {
	case "group", "version", "description":
		return len(stmt) == 3 && stmt[1].kind == '=' && stmt[2].kind == 's'
	case "kotlin", "java", "tasks", "dependencyLocking":
		for _, token := range stmt[1:] {
			if token.kind != 'i' {
				continue
			}
			switch token.text {
			case "dependencies", "repositories", "configurations", "resolutionStrategy", "dependencySubstitution",
				"buildscript", "apply", "includeBuild", "allprojects", "subprojects", "project":
				return false
			}
		}
		return true
	default:
		return false
	}
}

func gradleEditHasPin(tokens []gradleToken, open int, name, pin string) (bool, error) {
	descriptor, _ := ecosystem.Resolve("gradle")
	pinned := false
	end := tokens[open].end
	for i := open + 1; i < end; {
		start := i
		i = gradleStatementEnd(tokens[:end], i)
		if len(gradleTrim(tokens[start:i])) == 0 {
			continue
		}
		declarations, complete := gradleStatement(tokens, start, i)
		if !complete || len(declarations) == 0 {
			return false, errors.New("unsupported dependency declaration in Gradle build file")
		}
		for _, decl := range declarations {
			fields := strings.Split(decl.Literal, ":")
			if decl.Unsupported || decl.Computed || decl.Alias != "" || len(fields) != 3 || fields[2] == "" ||
				strings.ContainsAny(fields[2], "@/\\") {
				return false, errors.New("Gradle install requires literal external dependency coordinates")
			}
			coordinate, valid := descriptor.PackageName(fields[0] + ":" + fields[1])
			if !valid {
				return false, errors.New("invalid dependency coordinate in Gradle build file")
			}
			if coordinate == name {
				if pinned || decl.Configuration != "implementation" || fields[2] != pin {
					return false, errors.New("conflicting Gradle dependency declaration for " + name)
				}
				pinned = true
			}
		}
	}
	return pinned, nil
}

func insertGradlePin(src []byte, tokens []gradleToken, open int, pin string) []byte {
	closeToken := tokens[open].end
	closeOffset := tokens[closeToken].offset
	closeLine := bytes.LastIndexByte(src[:closeOffset], '\n') + 1
	newline := "\n"
	if firstNewline := bytes.IndexByte(src, '\n'); firstNewline > 0 && src[firstNewline-1] == '\r' {
		newline = "\r\n"
	}
	insertion := closeOffset
	indent, prefix := "    ", newline
	if offset := tokens[open].offset; closeLine > offset && len(bytes.Trim(src[closeLine:closeOffset], " \t")) == 0 {
		insertion, prefix = closeLine, ""
		indent = string(src[closeLine:closeOffset]) + indent
	}
	for i := open + 1; i < closeToken; i++ {
		if tokens[i].kind == '\n' {
			continue
		}
		offset := tokens[i].offset
		line := bytes.LastIndexByte(src[:offset], '\n') + 1
		if line > tokens[open].offset && line != offset && len(bytes.Trim(src[line:offset], " \t")) == 0 {
			indent = string(src[line:offset])
		}
		break
	}
	replacement := prefix + indent + "implementation(\"" + pin + "\")" + newline
	result := make([]byte, 0, len(src)+len(replacement))
	result = append(result, src[:insertion]...)
	result = append(result, replacement...)
	return append(result, src[insertion:]...)
}
