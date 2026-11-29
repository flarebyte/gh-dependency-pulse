// Package check evaluates the evidence for a single exact package release.
package check

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/flarebyte/gh-dependency-pulse/internal/evidence"
)

type MetadataReader interface {
	DefaultVersion(context.Context, evidence.Identity) (string, error)
	ExactRelease(context.Context, evidence.Identity, string) (evidence.Release, error)
}

type AdvisoryReader interface {
	AdvisoryPage(context.Context, evidence.Identity, string, string) (evidence.AdvisoryPage, error)
}

type Service struct {
	Metadata   MetadataReader
	Advisories AdvisoryReader
	Now        func() time.Time
}

// Request uses a validated identity and, if supplied, a validated exact version.
// ValidVersion checks the adapter's default before using it as an exact version.
type Request struct {
	Identity               evidence.Identity
	Version                string
	MinimumAgeDays         int
	IncludeLatest          bool
	RequireVerifiedRelease bool
	ValidVersion           func(string) bool
}

type Result struct {
	Ecosystem     string     `json:"ecosystem"`
	Package       string     `json:"package"`
	Version       *string    `json:"version"`
	Status        string     `json:"status"`
	Reasons       []string   `json:"reasons"`
	AdvisoryIDs   []string   `json:"advisory_ids"`
	AgeDays       *int64     `json:"age_days"`
	LatestVersion *string    `json:"latest_version"`
	Advisories    []Advisory `json:"advisories"`
	Coverage      string     `json:"coverage"`
}

func (s Service) Run(ctx context.Context, req Request) Result {
	now := s.Now
	if now == nil {
		now = time.Now
	}
	checkedAt := now()
	result := Result{
		Ecosystem: req.Identity.Ecosystem, Package: req.Identity.Name, Status: "pass",
		Reasons: []string{}, AdvisoryIDs: []string{}, Advisories: []Advisory{},
		Coverage: "direct-package-only",
	}
	version := req.Version
	if version == "" {
		var err error
		version, err = s.defaultVersion(ctx, req)
		switch {
		case errors.Is(err, evidence.ErrNotFound), err == nil && version == "":
			result.review("DEFAULT_UNAVAILABLE")
			return result
		case err != nil:
			result.review("METADATA_UNAVAILABLE")
			return result
		}
		if req.IncludeLatest {
			result.LatestVersion = &version
		}
	}
	result.Version = &version
	release, err := s.Metadata.ExactRelease(ctx, req.Identity, version)
	result.applyReleaseStatus(release)
	switch {
	case errors.Is(err, evidence.ErrNotFound):
		result.review("VERSION_UNAVAILABLE")
	case err != nil:
		result.review("METADATA_UNAVAILABLE")
	default:
		result.applyAge(release.PublishedAt, checkedAt, req.MinimumAgeDays)
	}

	if ctx.Err() != nil && err != nil && !release.VerifiedIdentity &&
		!errors.Is(err, evidence.ErrNotFound) && !errors.Is(err, evidence.ErrIdentityMismatch) {
		// Cancellation interrupted required metadata before advisory work began.
		sort.Strings(result.Reasons)
		return result
	}
	canQueryAdvisories := !errors.Is(err, evidence.ErrIdentityMismatch) &&
		(release.VerifiedIdentity || !req.RequireVerifiedRelease)
	complete := canQueryAdvisories && s.collectAdvisories(ctx, req.Identity, version, &result)
	if !complete {
		result.review("ADVISORIES_INCOMPLETE")
	}
	if len(result.Advisories) != 0 {
		result.fail("ADVISORY_FOUND")
	}
	if req.IncludeLatest && req.Version != "" {
		if latest, err := s.defaultVersion(ctx, req); err == nil && latest != "" {
			result.LatestVersion = &latest
		}
	}
	sort.Strings(result.Reasons)
	return result
}

func (s Service) defaultVersion(ctx context.Context, req Request) (string, error) {
	version, err := s.Metadata.DefaultVersion(ctx, req.Identity)
	if err == nil && version != "" && (req.ValidVersion == nil || !req.ValidVersion(version)) {
		return "", evidence.ErrInvalid
	}
	return version, err
}
