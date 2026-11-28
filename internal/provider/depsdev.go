package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

const depsDevURL = "https://api.deps.dev/v3/systems/"

// ErrIdentityMismatch reports an exact response for different coordinates.
var ErrIdentityMismatch = fmt.Errorf("%w: release identity mismatch", ErrInvalid)

// Identity holds the validated public coordinates used by both providers.
type Identity struct {
	Ecosystem    string
	DepsSystem   string
	OSVEcosystem string
	Name         string
}

type Release struct {
	PublishedAt      *time.Time
	Deprecated       bool
	Retracted        bool
	VerifiedIdentity bool
}

type packageKey struct {
	System string `json:"system"`
	Name   string `json:"name"`
}

type versionKey struct {
	packageKey
	Version string `json:"version"`
}

func (key packageKey) matches(identity Identity) bool {
	return key.System == identity.DepsSystem && key.Name == identity.Name
}

func packageURL(identity Identity) string {
	return depsDevURL + url.PathEscape(identity.DepsSystem) + "/packages/" + url.PathEscape(identity.Name)
}

// DefaultVersion returns an empty version if the response identifies no unique default.
func (c *Client) DefaultVersion(ctx context.Context, identity Identity) (string, error) {
	var result struct {
		Key      packageKey `json:"packageKey"`
		Versions []struct {
			Key       versionKey `json:"versionKey"`
			IsDefault bool       `json:"isDefault"`
		} `json:"versions"`
	}
	if err := c.read(ctx, http.MethodGet, packageURL(identity), nil, &result); err != nil {
		return "", err
	}
	if !result.Key.matches(identity) {
		return "", ErrInvalid
	}

	var version string
	defaults := 0
	for _, candidate := range result.Versions {
		if !candidate.IsDefault {
			continue
		}
		if !candidate.Key.matches(identity) || candidate.Key.Version == "" {
			return "", ErrInvalid
		}
		defaults++
		version = candidate.Key.Version
	}
	if defaults != 1 {
		return "", nil
	}
	return version, nil
}

func (c *Client) ExactRelease(ctx context.Context, identity Identity, version string) (Release, error) {
	var result struct {
		Key         versionKey      `json:"versionKey"`
		PublishedAt json.RawMessage `json:"publishedAt"`
		Deprecated  bool            `json:"isDeprecated"`
	}
	endpoint := packageURL(identity) + "/versions/" + url.PathEscape(version)
	if err := c.read(ctx, http.MethodGet, endpoint, nil, &result); err != nil {
		return Release{}, err
	}
	if !result.Key.matches(identity) || result.Key.Version != version {
		return Release{}, ErrIdentityMismatch
	}
	release := Release{Deprecated: result.Deprecated, VerifiedIdentity: true}
	if len(result.PublishedAt) != 0 && json.Unmarshal(result.PublishedAt, &release.PublishedAt) != nil {
		release.PublishedAt = nil
		return release, ErrInvalid
	}
	return release, nil
}
