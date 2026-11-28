package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/flarebyte/gh-dependency-pulse/internal/evidence"
)

const depsDevURL = "https://api.deps.dev/v3/systems/"

// DepsDev provides registry release metadata for one deps.dev system.
type DepsDev struct {
	client *Client
	system string
}

func NewDepsDev(client *Client, system string) *DepsDev {
	return &DepsDev{client: client, system: system}
}

type packageKey struct {
	System string `json:"system"`
	Name   string `json:"name"`
}

type versionKey struct {
	packageKey
	Version string `json:"version"`
}

func (d *DepsDev) matches(key packageKey, identity evidence.Identity) bool {
	return key.System == d.system && key.Name == identity.Name
}

func (d *DepsDev) packageURL(identity evidence.Identity) string {
	return depsDevURL + url.PathEscape(d.system) + "/packages/" + url.PathEscape(identity.Name)
}

// DefaultVersion returns an empty version if the response identifies no unique default.
func (d *DepsDev) DefaultVersion(ctx context.Context, identity evidence.Identity) (string, error) {
	var result struct {
		Key      packageKey `json:"packageKey"`
		Versions []struct {
			Key       versionKey `json:"versionKey"`
			IsDefault bool       `json:"isDefault"`
		} `json:"versions"`
	}
	if err := d.client.read(ctx, http.MethodGet, d.packageURL(identity), nil, &result); err != nil {
		return "", err
	}
	if !d.matches(result.Key, identity) {
		return "", evidence.ErrInvalid
	}

	var version string
	defaults := 0
	for _, candidate := range result.Versions {
		if !candidate.IsDefault {
			continue
		}
		if !d.matches(candidate.Key.packageKey, identity) || candidate.Key.Version == "" {
			return "", evidence.ErrInvalid
		}
		defaults++
		version = candidate.Key.Version
	}
	if defaults != 1 {
		return "", nil
	}
	return version, nil
}

func (d *DepsDev) ExactRelease(ctx context.Context, identity evidence.Identity, version string) (evidence.Release, error) {
	var result struct {
		Key         versionKey      `json:"versionKey"`
		PublishedAt json.RawMessage `json:"publishedAt"`
		Deprecated  bool            `json:"isDeprecated"`
	}
	endpoint := d.packageURL(identity) + "/versions/" + url.PathEscape(version)
	if err := d.client.read(ctx, http.MethodGet, endpoint, nil, &result); err != nil {
		return evidence.Release{}, err
	}
	if !d.matches(result.Key.packageKey, identity) || result.Key.Version != version {
		return evidence.Release{}, evidence.ErrIdentityMismatch
	}
	release := evidence.Release{Deprecated: result.Deprecated, VerifiedIdentity: true}
	if len(result.PublishedAt) != 0 && json.Unmarshal(result.PublishedAt, &release.PublishedAt) != nil {
		release.PublishedAt = nil
		return release, evidence.ErrInvalid
	}
	return release, nil
}
