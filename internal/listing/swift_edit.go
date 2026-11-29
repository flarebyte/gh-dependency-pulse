package listing

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/flarebyte/gh-dependency-pulse/internal/ecosystem"
)

var (
	swiftToolsDeclaration = regexp.MustCompile(`^//[ \t]*swift-tools-version:[ \t]*([0-9]+)\.([0-9]+)(\.[0-9]+)?[ \t\r]*(//.*)?$`)
	errSwiftEditShape     = errors.New("Package.swift requires a direct Package initializer and literal public source-control dependencies for Swift install")
	errSwiftEditConflict  = errors.New("Package.swift already declares a conflicting SwiftPM dependency identity")
)

// SwiftEdit describes a verified local manifest and its prospective contents.
type SwiftEdit struct {
	File          string
	Before, After []byte // After is nil if the exact declaration already exists.
}

// PlanSwiftEdit validates the supported manifest and prepares a byte-preserving
// insertion. It does not evaluate Swift code or write to the project.
func PlanSwiftEdit(dir, repository, version string) (SwiftEdit, error) {
	descriptor, _ := ecosystem.Resolve("swift")
	name, validName := descriptor.PackageName(repository)
	exact, validVersion := descriptor.ExactVersion(version)
	if !validName || name != repository || !validVersion || exact != version || !descriptor.ValidRelease(name, version) {
		return SwiftEdit{}, errors.New("Swift install requires a canonical public repository and an exact release version")
	}
	src, err := readSwiftEditManifest(dir)
	if err != nil {
		return SwiftEdit{}, err
	}
	if !swiftEditToolsSupported(src) {
		return SwiftEdit{}, errors.New("Swift install requires a swift-tools-version declaration of 5.6 or later")
	}
	tokens, err := lexSwiftManifest(string(src))
	if err != nil {
		return SwiftEdit{}, err
	}
	array, insertBefore, lastArgument, err := swiftEditSite(tokens)
	if err != nil {
		return SwiftEdit{}, err
	}
	edit := SwiftEdit{File: swiftManifest, Before: src}
	pin := `.package(url: "` + name + `", exact: "` + exact + `")`
	if array >= 0 {
		present, err := swiftEditHasPin(tokens, array, descriptor, name, exact)
		if err != nil {
			return SwiftEdit{}, err
		}
		if !present {
			edit.After = insertSwiftArrayPin(src, tokens, array, pin)
		}
		return edit, nil
	}
	argument := "dependencies: [" + pin + "]"
	if insertBefore >= 0 {
		at := tokens[insertBefore].start
		edit.After = swiftEditInsert(src, at, argument+","+swiftEditSpacing(src, at))
	} else {
		token := tokens[lastArgument.end-1]
		edit.After = swiftEditInsert(src, token.stop, ","+swiftEditSpacing(src, tokens[lastArgument.start].start)+argument)
	}
	return edit, nil
}

func readSwiftEditManifest(dir string) ([]byte, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, errors.New("cannot inspect the Swift project directory")
	}
	for _, entry := range entries {
		name := strings.ToLower(entry.Name())
		if strings.HasPrefix(name, "package@swift-") && strings.HasSuffix(name, ".swift") {
			return nil, errors.New("Swift install does not support alternate version-specific manifests")
		}
	}
	info, err := os.Lstat(filepath.Join(dir, swiftManifest))
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("Swift install requires a regular local Package.swift")
	}
	return readInput(dir, swiftManifest)
}

func swiftEditToolsSupported(src []byte) bool {
	line, _, _ := bytes.Cut(bytes.TrimPrefix(src, []byte("\uFEFF")), []byte("\n"))
	match := swiftToolsDeclaration.FindSubmatch(line)
	if match == nil {
		return false
	}
	major, majorErr := strconv.Atoi(string(match[1]))
	minor, minorErr := strconv.Atoi(string(match[2]))
	return majorErr == nil && minorErr == nil && (major > 5 || major == 5 && minor >= 6)
}

// swiftEditSite returns either an existing dependency array or a safe
// argument insertion point. Positions describe tokens, not byte offsets.
func swiftEditSite(tokens []swiftToken) (array, before int, last swiftSpan, err error) {
	array, before = -1, -1
	if !swiftIdent(tokens, 0, "import") || !swiftIdent(tokens, 1, "PackageDescription") {
		return array, before, last, errSwiftEditShape
	}
	start := 2
	if swiftPunctuation(tokens, start, ';') {
		start++
	}
	root := swiftPackageInitializer(tokens, start)
	end := len(tokens)
	if end > 0 && swiftPunctuation(tokens, end-1, ';') {
		end--
	}
	if root < 0 || tokens[root].end != end-1 {
		return array, before, last, errSwiftEditShape
	}
	for _, token := range tokens {
		if token.kind == 'i' && strings.HasPrefix(token.text, "#") {
			return array, before, last, errSwiftEditShape
		}
	}

	args := swiftArguments(tokens, root)
	seen := map[string]bool{}
	var seenLater bool
	for _, span := range args {
		label, at, ok := swiftLabel(tokens, span)
		if !ok || at >= span.end || seen[label] {
			return array, before, last, errSwiftEditShape
		}
		seen[label] = true
		switch label {
		case "name", "defaultLocalization", "platforms", "pkgConfig", "providers",
			"defaultSwiftSettings", "defaultCSettings", "defaultCXXSettings", "defaultLinkerSettings", "products", "traits":
			if seenLater || array >= 0 {
				return array, before, last, errSwiftEditShape
			}
		case "dependencies":
			if seenLater || tokens[at].kind != '[' || tokens[at].end+1 != span.end {
				return array, before, last, errSwiftEditShape
			}
			array = at
		case "targets", "swiftLanguageVersions", "swiftLanguageModes", "cLanguageStandard", "cxxLanguageStandard":
			if before < 0 {
				before = span.start
			}
			seenLater = true
		default:
			return array, before, last, errSwiftEditShape
		}
		last = span
	}
	if len(args) == 0 || !swiftIdent(tokens, args[0].start, "name") {
		return array, before, last, errSwiftEditShape
	}
	return array, before, last, nil
}

func swiftEditHasPin(tokens []swiftToken, array int, descriptor ecosystem.Descriptor, repository, version string) (bool, error) {
	present := false
	identity := repository[strings.LastIndexByte(repository, '/')+1:]
	for _, span := range swiftArguments(tokens, array) {
		dep := swiftDependency(tokens, span)
		name, valid := descriptor.PackageName(dep.URL)
		if dep.Computed || dep.Unsupported || !valid {
			return false, errSwiftEditShape
		}
		if name[strings.LastIndexByte(name, '/')+1:] != identity {
			continue
		}
		if present || name != repository || dep.Kind != "exact" || dep.Requirement != version {
			return false, errSwiftEditConflict
		}
		present = true
	}
	return present, nil
}

func insertSwiftArrayPin(src []byte, tokens []swiftToken, opening int, pin string) []byte {
	open, close := tokens[opening], tokens[tokens[opening].end]
	first := tokens[opening+1].start
	if close.start == first {
		if indent, multiline := swiftEditIndent(src, close.start); multiline {
			pin = swiftEditNewline(src) + indent + "    " + pin
		}
	} else if indent, multiline := swiftEditIndent(src, first); multiline {
		pin = swiftEditNewline(src) + indent + pin + ","
	} else {
		pin += ", "
	}
	return swiftEditInsert(src, open.stop, pin)
}

func swiftEditInsert(src []byte, at int, value string) []byte {
	out := make([]byte, 0, len(src)+len(value))
	out = append(out, src[:at]...)
	out = append(out, value...)
	return append(out, src[at:]...)
}

func swiftEditSpacing(src []byte, at int) string {
	if indent, multiline := swiftEditIndent(src, at); multiline {
		return swiftEditNewline(src) + indent
	}
	return " "
}

func swiftEditIndent(src []byte, at int) (string, bool) {
	line := bytes.LastIndexByte(src[:at], '\n')
	indent := src[line+1 : at]
	return string(indent), line >= 0 && len(bytes.Trim(indent, " \t")) == 0
}

func swiftEditNewline(src []byte) string {
	if bytes.Contains(src, []byte("\r\n")) {
		return "\r\n"
	}
	return "\n"
}
