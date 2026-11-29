package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/flarebyte/gh-dependency-pulse/internal/evidence"
)

const (
	pubPackagesURL = "https://pub.dev/api/packages/"
	pubAccept      = "application/vnd.pub.v2+json"
)

// Pub reads one hosted package listing per check. The listing supplies both the
// registry default and exact-release evidence, so those reads share a snapshot.
// Construct a separate adapter for each check.
type Pub struct {
	client  *Client
	name    string
	listing pubListing
	err     error
}

func NewPub(client *Client) *Pub {
	return &Pub{client: client}
}

type pubListing struct {
	Name     string            `json:"name"`
	Latest   json.RawMessage   `json:"latest"`
	Versions []json.RawMessage `json:"versions"`
}

type pubRecord struct {
	Version string `json:"version"`
	Pubspec struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"pubspec"`
	Published json.RawMessage `json:"published"`
	Retracted json.RawMessage `json:"retracted"`
}

func (p *Pub) packageListing(ctx context.Context, name string) (pubListing, error) {
	if p.name == name && name != "" {
		return p.listing, p.err
	}
	var listing pubListing
	err := p.client.readAccept(ctx, http.MethodGet, pubPackagesURL+url.PathEscape(name), nil, pubAccept, &listing)
	if err == nil {
		switch {
		case listing.Name != name:
			err = evidence.ErrIdentityMismatch
		case listing.Versions == nil:
			err = evidence.ErrInvalid
		}
	}
	p.name, p.listing, p.err = name, listing, err
	return listing, err
}

func (record pubRecord) matches(name, version string) bool {
	return record.Version == version && record.Pubspec.Name == name && record.Pubspec.Version == version
}

// exactRecord verifies that the requested version maps to one catalog entry.
func (listing pubListing) exactRecord(name, version string) (pubRecord, error) {
	var match pubRecord
	for _, item := range listing.Versions {
		var key struct {
			Version string `json:"version"`
		}
		if err := json.Unmarshal(item, &key); err != nil || key.Version == "" {
			return pubRecord{}, evidence.ErrInvalid
		}
		if key.Version != version {
			continue
		}
		if match.Version != "" {
			return pubRecord{}, evidence.ErrInvalid
		}
		if err := json.Unmarshal(item, &match); err != nil {
			return pubRecord{}, evidence.ErrInvalid
		}
		if !match.matches(name, version) {
			return pubRecord{}, evidence.ErrIdentityMismatch
		}
	}
	if match.Version == "" {
		return pubRecord{}, evidence.ErrNotFound
	}
	return match, nil
}

// DefaultVersion uses the registry's latest marker and verifies its catalog key.
func (p *Pub) DefaultVersion(ctx context.Context, identity evidence.Identity) (string, error) {
	listing, err := p.packageListing(ctx, identity.Name)
	if err != nil {
		return "", err
	}
	if len(listing.Latest) == 0 || string(listing.Latest) == "null" {
		return "", nil
	}
	var latest pubRecord
	if err := json.Unmarshal(listing.Latest, &latest); err != nil {
		return "", evidence.ErrInvalid
	}
	if latest.Version == "" {
		return "", nil
	}
	if !latest.matches(identity.Name, latest.Version) {
		return "", evidence.ErrIdentityMismatch
	}
	_, err = listing.exactRecord(identity.Name, latest.Version)
	if err != nil {
		return "", err
	}
	return latest.Version, nil
}

func (p *Pub) ExactRelease(ctx context.Context, identity evidence.Identity, version string) (evidence.Release, error) {
	listing, err := p.packageListing(ctx, identity.Name)
	if err != nil {
		return evidence.Release{}, err
	}
	record, err := listing.exactRecord(identity.Name, version)
	if err != nil {
		return evidence.Release{}, err
	}
	release := evidence.Release{VerifiedIdentity: true}
	switch string(record.Retracted) {
	case "true":
		release.Retracted = true
	case "", "false":
	default:
		return release, evidence.ErrInvalid
	}
	if len(record.Published) != 0 && json.Unmarshal(record.Published, &release.PublishedAt) != nil {
		release.PublishedAt = nil
		return release, evidence.ErrInvalid
	}
	return release, nil
}
