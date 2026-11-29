package listing

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
	"unicode/utf8"

	"github.com/flarebyte/gh-dependency-pulse/internal/ecosystem"
	"golang.org/x/mod/semver"
)

const swiftLockfile = "Package.resolved"

var errInvalidSwiftLock = errors.New("invalid Package.resolved")

type swiftLock struct {
	byURL      map[string][]swiftPin
	byIdentity map[string]swiftIdentityEvidence
}

type swiftIdentityEvidence struct {
	count       int
	unsupported bool
}

type swiftPin struct {
	version     string
	verified    bool
	unsupported bool
}

func loadSwiftLock(dir string) (swiftLock, error) {
	src, err := readInput(dir, swiftLockfile)
	if errors.Is(err, fs.ErrNotExist) {
		return swiftLock{}, nil
	}
	if err != nil {
		return swiftLock{}, err
	}
	return parseSwiftLock(src)
}

func parseSwiftLock(src []byte) (swiftLock, error) {
	if !utf8.Valid(src) {
		return swiftLock{}, errInvalidSwiftLock
	}
	// Decode object boundaries with duplicate-key detection. Last-value-wins
	// decoding could otherwise turn ambiguous source evidence into a pin.
	root, err := npmObject(src)
	if err != nil {
		return swiftLock{}, errInvalidSwiftLock
	}
	version := string(bytes.TrimSpace(root["version"]))
	switch version {
	case "1":
		root, err = npmObject(root["object"])
		if err != nil {
			return swiftLock{}, errInvalidSwiftLock
		}
	case "2", "3":
	default:
		return swiftLock{}, errInvalidSwiftLock
	}
	var pins []json.RawMessage
	if json.Unmarshal(root["pins"], &pins) != nil || pins == nil {
		return swiftLock{}, errInvalidSwiftLock
	}

	result := swiftLock{byURL: make(map[string][]swiftPin), byIdentity: make(map[string]swiftIdentityEvidence)}
	descriptor, _ := ecosystem.Resolve("swift")
	for _, raw := range pins {
		entry, err := npmObject(raw)
		if err != nil {
			return swiftLock{}, errInvalidSwiftLock
		}
		location := entry.string("location")
		if version == "1" {
			location = entry.string("repositoryURL")
		}
		canonical, public := descriptor.PackageName(location)
		identity := strings.ToLower(entry.string("identity"))
		if version == "1" {
			identity = swiftPackageIdentity(strings.TrimSuffix(strings.TrimSuffix(strings.ToLower(location), "/"), ".git"))
		}
		nonRepositorySource := version != "1" && entry.string("kind") != "remoteSourceControl"
		if identity != "" {
			evidence := result.byIdentity[identity]
			evidence.count++
			evidence.unsupported = evidence.unsupported || !public || nonRepositorySource
			result.byIdentity[identity] = evidence
		}
		if !public {
			continue
		}
		pin := swiftPin{unsupported: nonRepositorySource}
		if original, exists := entry["originalLocation"]; exists && string(original) != "null" {
			source, valid := descriptor.PackageName(entry.string("originalLocation"))
			pin.unsupported = pin.unsupported || !valid || source != canonical
		}
		state, err := npmObject(entry["state"])
		if err != nil {
			return swiftLock{}, errInvalidSwiftLock
		}
		if branch, exists := state["branch"]; exists && string(branch) != "null" {
			pin.unsupported = true
		}
		pin.version, _ = descriptor.ExactVersion(state.string("version"))
		revision := state.string("revision")
		if len(revision) == 40 && strings.Trim(revision, "0") != "" {
			_, invalidSHA := hex.DecodeString(revision)
			pin.verified = invalidSHA == nil && pin.version != "" && identity == swiftPackageIdentity(canonical)
		}
		result.byURL[canonical] = append(result.byURL[canonical], pin)
	}
	return result, nil
}

func swiftPackageIdentity(canonicalURL string) string {
	return canonicalURL[strings.LastIndexByte(canonicalURL, '/')+1:]
}

func (lock swiftLock) resolve(canonicalURL, kind, requirement string) (version string, conflict bool, unsupported bool) {
	pins := lock.byURL[canonicalURL]
	evidence := lock.byIdentity[swiftPackageIdentity(canonicalURL)]
	if len(pins) == 0 {
		return "", evidence.count > 0, evidence.unsupported
	}
	if len(pins) != 1 || evidence.count > 1 {
		return "", true, false
	}
	pin := pins[0]
	if pin.unsupported || !pin.verified || !swiftRequirementMatches(kind, requirement, pin.version) {
		return "", true, pin.unsupported
	}
	return pin.version, false, false
}

func swiftRequirementMatches(kind, requirement, version string) bool {
	if kind == "exact" {
		return requirement == version
	}
	// Leave prerelease precedence and build variants unresolved for ordering
	// operations. SwiftPM's simple stable bounds need only SemVer precedence.
	stable := func(raw string) bool {
		return semver.IsValid("v"+raw) && strings.Count(raw, ".") == 2 && !strings.ContainsAny(raw, "-+")
	}
	if !stable(version) {
		return false
	}
	switch kind {
	case "from", "upToNextMajor", "upToNextMinor":
		if !stable(requirement) || semver.Compare("v"+version, "v"+requirement) < 0 {
			return false
		}
		if kind == "upToNextMinor" {
			return semver.MajorMinor("v"+version) == semver.MajorMinor("v"+requirement)
		}
		return semver.Major("v"+version) == semver.Major("v"+requirement)
	case "range":
		lower, upper, open := strings.Cut(requirement, "..<")
		if !open {
			var found bool
			lower, upper, found = strings.Cut(requirement, "...")
			if !found {
				return false
			}
		}
		lower, upper = strings.TrimSpace(lower), strings.TrimSpace(upper)
		if !stable(lower) || !stable(upper) || semver.Compare("v"+version, "v"+lower) < 0 {
			return false
		}
		compare := semver.Compare("v"+version, "v"+upper)
		return compare < 0 || compare == 0 && !open
	default:
		return false
	}
}

// VerifySwiftPin checks that SwiftPM resolved a unique exact source-control pin.
func VerifySwiftPin(dir, canonicalURL, version string) bool {
	resolved, err := loadSwiftLock(dir)
	if err != nil {
		return false
	}
	pin, _, _ := resolved.resolve(canonicalURL, "exact", version)
	return pin != "" && pin == version
}
