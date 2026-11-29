package ecosystem

import (
	"regexp"
	"strings"
)

var swiftRepository = regexp.MustCompile(`^https://github\.com/[a-z0-9]([a-z0-9-]{0,37}[a-z0-9])?/[a-z0-9_.-]{1,100}$`)

func validSwiftName(raw string) bool {
	if strings.ContainsFunc(raw, func(r rune) bool { return r > 127 }) {
		return false
	}
	name := canonicalSwiftName(raw)
	if !swiftRepository.MatchString(name) {
		return false
	}
	repository := name[strings.LastIndexByte(name, '/')+1:]
	return repository != "." && repository != ".."
}

func canonicalSwiftName(raw string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSuffix(raw, "/")), ".git")
}

func swiftAdvisoryName(name string) string {
	return strings.TrimPrefix(name, "https://")
}
