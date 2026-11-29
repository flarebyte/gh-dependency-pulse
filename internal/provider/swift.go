package provider

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/flarebyte/gh-dependency-pulse/internal/evidence"
	"golang.org/x/mod/semver"
)

const (
	swiftGitHubURL = "https://github.com/"
	githubRepoURL  = "https://api.github.com/repos/"
	githubAccept   = "application/vnd.github+json"
)

var swiftRepoPath = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,38}/[a-z0-9_.-]{1,100}$`)

// Swift verifies one public GitHub repository per check. A verified default
// release can be reused for a versionless check.
type Swift struct {
	client    *Client
	repo      string
	repoErr   error
	version   string
	selection string
	selected  *swiftRelease
}

func NewSwift(client *Client) *Swift {
	return &Swift{client: client}
}

type swiftRelease struct {
	ID          int64           `json:"id"`
	APIURL      string          `json:"url"`
	Tag         string          `json:"tag_name"`
	Draft       *bool           `json:"draft"`
	Prerelease  *bool           `json:"prerelease"`
	PublishedAt json.RawMessage `json:"published_at"`
}

func (s *Swift) verifyRepo(ctx context.Context, identity evidence.Identity) (string, error) {
	repo, ok := strings.CutPrefix(identity.Name, swiftGitHubURL)
	owner, name, _ := strings.Cut(repo, "/")
	if !ok || !swiftRepoPath.MatchString(repo) || name == "." || name == ".." {
		return "", evidence.ErrInvalid
	}
	endpoint := githubRepoURL + url.PathEscape(owner) + "/" + url.PathEscape(name)
	if s.repo == repo {
		return endpoint, s.repoErr
	}
	var result struct {
		FullName   string `json:"full_name"`
		Private    *bool  `json:"private"`
		Visibility string `json:"visibility"`
	}
	err := s.read(ctx, endpoint, &result)
	if err == nil {
		switch {
		case !swiftEqualASCII(result.FullName, repo):
			err = evidence.ErrIdentityMismatch
		case result.Private == nil || *result.Private || (result.Visibility != "" && result.Visibility != "public"):
			err = evidence.ErrInvalid
		}
	}
	s.repo, s.repoErr = repo, err
	s.version, s.selection, s.selected = "", "", nil
	return endpoint, err
}

func (s *Swift) read(ctx context.Context, endpoint string, output any) error {
	return s.client.readAccept(ctx, http.MethodGet, endpoint, nil, githubAccept, output)
}

// selectTag returns an empty tag with no error when both forms exist.
func (s *Swift) selectTag(ctx context.Context, endpoint, version string) (string, error) {
	if s.version == version && s.selection != "" {
		return s.selection, nil
	}
	selected := ""
	for _, tag := range []string{version, "v" + version} {
		var ref struct {
			Name   string `json:"ref"`
			URL    string `json:"url"`
			Object struct {
				Type string `json:"type"`
				SHA  string `json:"sha"`
			} `json:"object"`
		}
		err := s.read(ctx, endpoint+"/git/ref/tags/"+url.PathEscape(tag), &ref)
		if errors.Is(err, evidence.ErrNotFound) {
			continue
		}
		if err != nil {
			return "", err
		}
		if ref.Name != "refs/tags/"+tag || (ref.URL != "" && !swiftRefURLMatches(ref.URL, endpoint, tag)) {
			return "", evidence.ErrIdentityMismatch
		}
		if _, err := hex.DecodeString(ref.Object.SHA); err != nil || len(ref.Object.SHA) != 40 ||
			(ref.Object.Type != "commit" && ref.Object.Type != "tag") {
			return "", evidence.ErrInvalid
		}
		if selected != "" {
			return "", nil
		}
		selected = tag
	}
	if selected == "" {
		return "", evidence.ErrNotFound
	}
	s.version, s.selection, s.selected = version, selected, nil
	return selected, nil
}

func validSwiftReleaseVersion(version string) bool {
	core, _, _ := strings.Cut(version, "+")
	core, _, _ = strings.Cut(core, "-")
	return len(version) <= 256 && strings.Count(core, ".") == 2 && semver.IsValid("v"+version)
}

func swiftRefURLMatches(raw, endpoint, tag string) bool {
	refURL, err := url.Parse(raw)
	if err != nil || refURL.Scheme != "https" || !swiftEqualASCII(refURL.Host, "api.github.com") ||
		refURL.User != nil || refURL.ForceQuery || refURL.RawQuery != "" || refURL.Fragment != "" ||
		strings.Contains(raw, "#") {
		return false
	}
	repository, ok := strings.CutSuffix(refURL.Path, "/git/refs/tags/"+tag)
	return ok && swiftEqualASCII(repository, strings.TrimPrefix(endpoint, "https://api.github.com"))
}

func swiftEqualASCII(value, expected string) bool {
	return !strings.ContainsFunc(value, func(r rune) bool { return r > 127 }) && strings.EqualFold(value, expected)
}

func (r swiftRelease) verify(endpoint, tag string) error {
	if r.Tag != tag || r.ID <= 0 || !swiftEqualASCII(r.APIURL, endpoint+"/releases/"+strconv.FormatInt(r.ID, 10)) {
		return evidence.ErrIdentityMismatch
	}
	if r.Draft == nil || *r.Draft || r.Prerelease == nil {
		return evidence.ErrInvalid
	}
	return nil
}

func (s *Swift) DefaultVersion(ctx context.Context, identity evidence.Identity) (string, error) {
	endpoint, err := s.verifyRepo(ctx, identity)
	if err != nil {
		return "", err
	}
	var release swiftRelease
	if err := s.read(ctx, endpoint+"/releases/latest", &release); err != nil {
		return "", err
	}
	version := strings.TrimPrefix(release.Tag, "v")
	if !validSwiftReleaseVersion(version) {
		return "", nil
	}
	if err := release.verify(endpoint, release.Tag); err != nil {
		return "", err
	}
	if *release.Prerelease || semver.Prerelease("v"+version) != "" {
		return "", evidence.ErrInvalid
	}
	tag, err := s.selectTag(ctx, endpoint, version)
	if err != nil || tag == "" {
		return "", err
	}
	if tag != release.Tag {
		return "", evidence.ErrIdentityMismatch
	}
	s.selected = &release
	return version, nil
}

func (s *Swift) ExactRelease(ctx context.Context, identity evidence.Identity, version string) (evidence.Release, error) {
	if !validSwiftReleaseVersion(version) {
		return evidence.Release{}, evidence.ErrInvalid
	}
	endpoint, err := s.verifyRepo(ctx, identity)
	if err != nil {
		return evidence.Release{}, err
	}
	tag, err := s.selectTag(ctx, endpoint, version)
	if err != nil {
		return evidence.Release{}, err
	}
	if tag == "" {
		return evidence.Release{}, evidence.ErrInvalid
	}
	release := s.selected
	if release == nil {
		release = &swiftRelease{}
		if err := s.read(ctx, endpoint+"/releases/tags/"+url.PathEscape(tag), release); err != nil {
			return evidence.Release{}, err
		}
	}
	if err := release.verify(endpoint, tag); err != nil {
		return evidence.Release{}, err
	}
	result := evidence.Release{VerifiedIdentity: true}
	if len(release.PublishedAt) != 0 && json.Unmarshal(release.PublishedAt, &result.PublishedAt) != nil {
		result.PublishedAt = nil
		return result, evidence.ErrInvalid
	}
	return result, nil
}
