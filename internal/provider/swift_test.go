package provider

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/flarebyte/gh-dependency-pulse/internal/evidence"
)

const swiftFixtureRepo = `{"full_name":"Apple/Swift-Log","private":false,"visibility":"public"}`

var swiftFixtureIdentity = evidence.Identity{Name: "https://github.com/apple/swift-log", Ecosystem: "swift"}

func swiftFixtureRef(tag string) string {
	return fmt.Sprintf(`{"ref":"refs/tags/%s","url":"https://api.github.com/repos/Apple/Swift-Log/git/refs/tags/%s","object":{"type":"tag","sha":"0123456789abcdef0123456789abcdef01234567"}}`, tag, tag)
}

func swiftFixtureRelease(tag, publication string) string {
	return fmt.Sprintf(`{"url":"https://api.github.com/repos/Apple/Swift-Log/releases/42","id":42,"tag_name":"%s","draft":false,"prerelease":false,"published_at":%s}`, tag, publication)
}

type swiftFixture struct {
	path, body string
	status     int
}

func swiftClient(t *testing.T, fixtures ...swiftFixture) (*Swift, *[]string) {
	t.Helper()
	paths := []string{}
	client := NewClient(transportFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Scheme != "https" || req.URL.Host != "api.github.com" ||
			req.Method != http.MethodGet || req.Header.Get("Accept") != githubAccept ||
			req.Header.Get("Authorization") != "" {
			t.Fatalf("unexpected request %v", req)
		}
		path, ok := strings.CutPrefix(req.URL.EscapedPath(), "/repos/apple/swift-log")
		if !ok {
			t.Fatalf("unexpected path %s", req.URL)
		}
		paths = append(paths, path)
		if path == "" {
			return response(200, swiftFixtureRepo), nil
		}
		for _, fixture := range fixtures {
			if fixture.path == path {
				status := fixture.status
				if status == 0 {
					status = http.StatusOK
				}
				return response(status, fixture.body), nil
			}
		}
		return response(http.StatusNotFound, "{}"), nil
	}))
	return NewSwift(client), &paths
}

func TestSwiftExactRelease(t *testing.T) {
	for _, tc := range []struct {
		version, tag, published string
		verified                bool
		err                     error
	}{
		{"1.2.3", "1.2.3", `"2024-01-01T00:00:00Z"`, true, nil},
		{"1.2.3-rc.1", "v1.2.3-rc.1", `"2024-01-01T00:00:00Z"`, true, nil},
		{"1.2.3+build", "v1.2.3+build", "null", true, nil},
		{"1.2.3", "1.2.3", `"bad date"`, true, evidence.ErrInvalid},
	} {
		t.Run(tc.version+"/"+tc.published, func(t *testing.T) {
			client, paths := swiftClient(t,
				swiftFixture{path: "/git/ref/tags/" + tc.tag, body: swiftFixtureRef(tc.tag)},
				swiftFixture{path: "/releases/tags/" + tc.tag, body: swiftFixtureRelease(tc.tag, tc.published)},
			)
			got, err := client.ExactRelease(t.Context(), swiftFixtureIdentity, tc.version)
			if got.VerifiedIdentity != tc.verified || !errors.Is(err, tc.err) ||
				(got.PublishedAt != nil) != strings.HasPrefix(tc.published, `"2024-`) {
				t.Fatalf("release=%+v error=%v", got, err)
			}
			want := []string{"", "/git/ref/tags/" + tc.version, "/git/ref/tags/v" + tc.version, "/releases/tags/" + tc.tag}
			if !reflect.DeepEqual(*paths, want) {
				t.Fatalf("requests=%v", *paths)
			}
		})
	}
}

func TestSwiftDefaultSharesVerifiedSnapshot(t *testing.T) {
	client, paths := swiftClient(t,
		swiftFixture{path: "/releases/latest", body: swiftFixtureRelease("v1.2.3", `"2024-01-01T00:00:00Z"`)},
		swiftFixture{path: "/git/ref/tags/v1.2.3", body: swiftFixtureRef("v1.2.3")},
	)
	version, err := client.DefaultVersion(t.Context(), swiftFixtureIdentity)
	if err != nil || version != "1.2.3" {
		t.Fatalf("default=%q error=%v", version, err)
	}
	release, err := client.ExactRelease(t.Context(), swiftFixtureIdentity, version)
	if err != nil || !release.VerifiedIdentity || release.PublishedAt == nil {
		t.Fatalf("release=%+v error=%v", release, err)
	}
	if want := []string{"", "/releases/latest", "/git/ref/tags/1.2.3", "/git/ref/tags/v1.2.3"}; !reflect.DeepEqual(*paths, want) {
		t.Fatalf("requests=%v", *paths)
	}
}

func TestSwiftRejectsUnverifiedRelease(t *testing.T) {
	exact := swiftFixture{path: "/git/ref/tags/1.2.3", body: swiftFixtureRef("1.2.3")}
	for _, tc := range []struct {
		name     string
		fixtures []swiftFixture
		err      error
	}{
		{"no tag", nil, evidence.ErrNotFound},
		{"both tags", []swiftFixture{exact, {path: "/git/ref/tags/v1.2.3", body: swiftFixtureRef("v1.2.3")}}, evidence.ErrInvalid},
		{"wrong ref", []swiftFixture{{path: exact.path, body: swiftFixtureRef("v1.2.3")}}, evidence.ErrIdentityMismatch},
		{"wrong ref repo", []swiftFixture{{path: exact.path, body: strings.ReplaceAll(exact.body, "Apple/Swift-Log", "other/project")}}, evidence.ErrIdentityMismatch},
		{"bad object", []swiftFixture{{path: exact.path, body: `{"ref":"refs/tags/1.2.3"}`}}, evidence.ErrInvalid},
		{"lookup error", []swiftFixture{exact, {path: "/git/ref/tags/v1.2.3", status: 503}}, evidence.ErrRequest},
		{"tags only", []swiftFixture{exact}, evidence.ErrNotFound},
		{"wrong repo release", []swiftFixture{exact, {path: "/releases/tags/1.2.3", body: strings.ReplaceAll(swiftFixtureRelease("1.2.3", "null"), "Apple/Swift-Log", "other/project")}}, evidence.ErrIdentityMismatch},
		{"draft", []swiftFixture{exact, {path: "/releases/tags/1.2.3", body: strings.Replace(swiftFixtureRelease("1.2.3", "null"), `"draft":false`, `"draft":true`, 1)}}, evidence.ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := swiftClient(t, tc.fixtures...)
			got, err := client.ExactRelease(t.Context(), swiftFixtureIdentity, "1.2.3")
			if got.VerifiedIdentity || !errors.Is(err, tc.err) {
				t.Fatalf("release=%+v error=%v", got, err)
			}
		})
	}
}

func TestSwiftRejectsWrongRepositoryAndRedirects(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		err    error
	}{
		{200, `{"full_name":"other/Swift-Log","private":false}`, evidence.ErrIdentityMismatch},
		{200, `{"full_name":"Apple/Swift-Log","private":true}`, evidence.ErrInvalid},
		{302, "", evidence.ErrRequest},
	} {
		var calls int
		client := NewSwift(NewClient(transportFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: tc.status,
				Header: http.Header{"Location": {"https://other.example/sensitive"}},
				Body:   io.NopCloser(strings.NewReader(tc.body))}, nil
		})))
		got, err := client.ExactRelease(t.Context(), swiftFixtureIdentity, "1.2.3")
		if calls != 1 || got.VerifiedIdentity || !errors.Is(err, tc.err) {
			t.Fatalf("calls=%d release=%+v error=%v", calls, got, err)
		}
	}
}

func TestSwiftDefaultUnavailableAndConflictingEvidence(t *testing.T) {
	for _, tc := range []struct {
		name     string
		fixtures []swiftFixture
		err      error
	}{
		{"missing default", nil, evidence.ErrNotFound},
		{"non-semver default", []swiftFixture{{path: "/releases/latest", body: swiftFixtureRelease("preview", "null")}}, nil},
		{"ambiguous default", []swiftFixture{
			{path: "/releases/latest", body: swiftFixtureRelease("1.2.3", "null")},
			{path: "/git/ref/tags/1.2.3", body: swiftFixtureRef("1.2.3")},
			{path: "/git/ref/tags/v1.2.3", body: swiftFixtureRef("v1.2.3")},
		}, nil},
		{"prerelease default", []swiftFixture{{path: "/releases/latest", body: swiftFixtureRelease("1.2.3-rc.1", "null")}}, evidence.ErrInvalid},
		{"default disagrees with tag", []swiftFixture{
			{path: "/releases/latest", body: swiftFixtureRelease("1.2.3", "null")},
			{path: "/git/ref/tags/v1.2.3", body: swiftFixtureRef("v1.2.3")},
		}, evidence.ErrIdentityMismatch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := swiftClient(t, tc.fixtures...)
			version, err := client.DefaultVersion(t.Context(), swiftFixtureIdentity)
			if version != "" || !errors.Is(err, tc.err) {
				t.Fatalf("version=%q, error=%v", version, err)
			}
		})
	}
}

func TestSwiftRejectsInvalidCoordinatesBeforeHTTP(t *testing.T) {
	client, paths := swiftClient(t)
	for _, name := range []string{"https://other.example/owner/repo", "https://github.com/owner/..", "https://github.com/%2e/repo", "https://github.com/owner/repo/drift"} {
		if _, err := client.ExactRelease(t.Context(), evidence.Identity{Name: name}, "1.2.3"); !errors.Is(err, evidence.ErrInvalid) {
			t.Errorf("name=%q, err=%v", name, err)
		}
	}
	for _, version := range []string{"main", "v1.2.3", "1.2", "^1.2.3"} {
		if _, err := client.ExactRelease(t.Context(), swiftFixtureIdentity, version); !errors.Is(err, evidence.ErrInvalid) {
			t.Errorf("version=%q, err=%v", version, err)
		}
	}
	if len(*paths) != 0 {
		t.Fatalf("sent requests for invalid inputs: %v", *paths)
	}
}
