// Package listing reads direct dependencies from local project manifests.
package listing

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/flarebyte/gh-dependency-pulse/internal/check"
)

type Result struct {
	Ecosystem string   `json:"ecosystem"`
	Manifest  string   `json:"manifest"`
	Complete  bool     `json:"complete"`
	Warnings  []string `json:"warnings"`
	Packages  []Row    `json:"packages"`
	Checked   bool     `json:"-"`
}

// RowCheck is present only when enrichment was requested.
type RowCheck struct {
	Status        string           `json:"status"`
	Reasons       []string         `json:"reasons"`
	AgeDays       *int64           `json:"age_days"`
	LatestVersion *string          `json:"latest_version"`
	Advisories    []check.Advisory `json:"advisories"`
}

type Row struct {
	*RowCheck
	Package       string  `json:"package"`
	Requirement   *string `json:"requirement"`
	Version       *string `json:"version"`
	VersionSource string  `json:"version_source"`
	Scope         string  `json:"scope"`
	NativeScope   *string `json:"native_scope"`

	UnsupportedSource bool   `json:"-"`
	Eligible          bool   `json:"-"`
	ReplacementSource string `json:"-"`
}

var readers = map[string]func(string) (Result, error){
	"npm":    listNPM,
	"go":     listGo,
	"pypi":   listPython,
	"cargo":  listCargo,
	"pub":    listPub,
	"maven":  listMaven,
	"gradle": listGradle,
	"swift":  listSwift,
}

// Supports reports whether the adapter can list a local manifest.
func Supports(adapter string) bool {
	return readers[adapter] != nil
}

// Read inspects the conventional inputs for one manifest adapter.
func Read(dir, adapter string) (Result, error) {
	read := readers[adapter]
	if read == nil {
		return Result{}, fmt.Errorf("list is not supported for this selector")
	}
	result, err := read(dir)
	if err != nil {
		return Result{}, err
	}
	if result.Packages == nil {
		result.Packages = []Row{}
	}
	if result.Warnings == nil {
		result.Warnings = []string{}
	}
	slices.SortStableFunc(result.Packages, func(a, b Row) int {
		return cmp.Or(cmp.Compare(a.Package, b.Package), cmp.Compare(a.Scope, b.Scope),
			cmp.Compare(value(a.NativeScope), value(b.NativeScope)),
			cmp.Compare(value(a.Requirement), value(b.Requirement)), cmp.Compare(value(a.Version), value(b.Version)))
	})
	return result, nil
}

func text(s string) *string {
	return &s
}

func value(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func displayRequirement(raw string) *string {
	if raw == "" {
		return nil
	}
	// Registry pins, ranges and tags can be printed. Locators and credentials
	// may contain arbitrary source details.
	if len(raw) > 256 || strings.ContainsFunc(raw, func(r rune) bool {
		return !asciiLetterOrDigit(r) && !strings.ContainsRune(" .,-+_*~=^<>|[]()", r)
	}) {
		return text("[unsupported source]")
	}
	return text(raw)
}

func displayPackage(raw string) string {
	if raw == "" || len(raw) > 256 || strings.ContainsFunc(raw, func(r rune) bool {
		return !asciiLetterOrDigit(r) && !strings.ContainsRune("@/._~-", r)
	}) {
		return "[invalid package name]"
	}
	// An npm scope may begin with @. Userinfo embedded after the first
	// character or a path without a scope is not a package label.
	name := strings.TrimPrefix(raw, "@")
	if strings.Contains(name, "@") || (!strings.HasPrefix(raw, "@") && strings.Contains(name, "/")) {
		return "[invalid package name]"
	}
	return raw
}

func asciiLetterOrDigit(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
}
