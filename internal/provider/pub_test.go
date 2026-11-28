package provider

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/flarebyte/gh-dependency-pulse/internal/evidence"
)

const pubExampleRecord = `{
	"version":"1.2.3",
	"pubspec":{"name":"example","version":"1.2.3"},
	"published":"2024-02-03T04:05:06.123456Z",
	"archive_url":"https://example.com/unrequested.tar.gz"
}`

var pubExample = evidence.Identity{Ecosystem: "pub", OSVEcosystem: "Pub", Name: "example"}

func TestPubDefaultAndExactShareHostedListing(t *testing.T) {
	catalog := `{"name":"example","latest":` + pubExampleRecord + `,"versions":[` + pubExampleRecord + `], "isDiscontinued":true}`
	adapter, calls := pubFixture(t, 200, catalog)
	version, err := adapter.DefaultVersion(t.Context(), pubExample)
	if err != nil || version != "1.2.3" {
		t.Fatalf("default = %q, %v", version, err)
	}
	release, err := adapter.ExactRelease(t.Context(), pubExample, version)
	date := time.Date(2024, 2, 3, 4, 5, 6, 123456000, time.UTC)
	if err != nil || !release.VerifiedIdentity || release.Retracted || release.Deprecated ||
		release.PublishedAt == nil || !release.PublishedAt.Equal(date) {
		t.Fatalf("release = %+v, %v", release, err)
	}
	if *calls != 1 {
		t.Fatalf("expected one hosted request, got %d", *calls)
	}
}

func TestPubDefaultMissingOrConflicting(t *testing.T) {
	for _, tc := range []struct {
		name, latest, versions string
		err                    error
	}{
		{"omitted", "", pubExampleRecord, nil},
		{"null", `,"latest":null`, pubExampleRecord, nil},
		{"empty", `,"latest":{}`, pubExampleRecord, nil},
		{"wrong type", `,"latest":true`, pubExampleRecord, evidence.ErrInvalid},
		{"not in catalog", `,"latest":` + pubExampleRecord, "", evidence.ErrNotFound},
		{"conflicting key", `,"latest":` + strings.Replace(pubExampleRecord, `"name":"example"`, `"name":"other"`, 1), pubExampleRecord, evidence.ErrIdentityMismatch},
		{"duplicate catalog entries", `,"latest":` + pubExampleRecord, pubExampleRecord + "," + pubExampleRecord, evidence.ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			catalog := `{"name":"example","versions":[` + tc.versions + `]` + tc.latest + `}`
			adapter, _ := pubFixture(t, 200, catalog)
			if version, err := adapter.DefaultVersion(t.Context(), pubExample); version != "" || !errors.Is(err, tc.err) {
				t.Fatalf("default = %q, %v, want no version and %v", version, err, tc.err)
			}
		})
	}
}

func TestPubExactRetractionAndInvalidDate(t *testing.T) {
	const base = `"version":"1.2.3","pubspec":{"name":"example","version":"1.2.3"}`
	for _, tc := range []struct {
		name, fields string
		retracted    bool
		err          error
	}{
		{"missing date", "", false, nil},
		{"null date", `,"published":null`, false, nil},
		{"false retraction", `,"retracted":false`, false, nil},
		{"confirmed retraction", `,"retracted":true`, true, nil},
		{"confirmed retraction with malformed date", `,"retracted":true,"published":"yesterday"`, true, evidence.ErrInvalid},
		{"invalid retraction", `,"retracted":"true"`, false, evidence.ErrInvalid},
		{"null retraction", `,"retracted":null`, false, evidence.ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Broken latest and package-wide flags must not poison a verified exact release.
			catalog := `{"name":"example","isDiscontinued":true,"latest":false,"versions":[{` + base + tc.fields + `}]}`
			adapter, _ := pubFixture(t, 200, catalog)
			release, err := adapter.ExactRelease(t.Context(), pubExample, "1.2.3")
			if !release.VerifiedIdentity || release.Retracted != tc.retracted || release.Deprecated ||
				release.PublishedAt != nil || !errors.Is(err, tc.err) {
				t.Fatalf("release = %+v, %v, want verified identity, retracted=%v and %v", release, err, tc.retracted, tc.err)
			}
		})
	}
}

func TestPubExactRejectsUnverifiedRelease(t *testing.T) {
	for _, tc := range []struct {
		name, catalog string
		status        int
		err           error
	}{
		{"package not found", "{}", 404, evidence.ErrNotFound},
		{"provider outage", "{}", 500, evidence.ErrRequest},
		{"missing version", `{"name":"example","versions":[]}`, 200, evidence.ErrNotFound},
		{"missing catalog", `{"name":"example"}`, 200, evidence.ErrInvalid},
		{"invalid record", `{"name":"example","versions":[{}]}`, 200, evidence.ErrInvalid},
		{"top-level name", `{"name":"different","versions":[]}`, 200, evidence.ErrIdentityMismatch},
		{"record name", `{"name":"example","versions":[{"version":"1.2.3","pubspec":{"name":"wrong","version":"1.2.3"},"retracted":true}]}`, 200, evidence.ErrIdentityMismatch},
		{"record version", `{"name":"example","versions":[{"version":"1.2.3","pubspec":{"name":"example","version":"9.9.9"}}]}`, 200, evidence.ErrIdentityMismatch},
		{"malformed pubspec", `{"name":"example","versions":[{"version":"1.2.3","pubspec":true}]}`, 200, evidence.ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			adapter, calls := pubFixture(t, tc.status, tc.catalog)
			release, err := adapter.ExactRelease(t.Context(), pubExample, "1.2.3")
			if release != (evidence.Release{}) || !errors.Is(err, tc.err) {
				t.Fatalf("release = %+v, %v, want no release and %v", release, err, tc.err)
			}
			// Even when the request fails, an informational lookup does not retry it.
			_, _ = adapter.DefaultVersion(t.Context(), pubExample)
			if *calls != 1 {
				t.Fatalf("expected one hosted request, got %d", *calls)
			}
		})
	}
}

type pubRoundTripper func(*http.Request) (*http.Response, error)

func (fn pubRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func pubFixture(t *testing.T, status int, catalog string) (*Pub, *int) {
	t.Helper()
	calls := 0
	client := NewClient(pubRoundTripper(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != http.MethodGet || req.URL.String() != "https://pub.dev/api/packages/example" ||
			req.Header.Get("Accept") != "application/vnd.pub.v2+json" {
			t.Fatalf("unexpected hosted Pub request: %s %s with Accept %q", req.Method, req.URL, req.Header.Get("Accept"))
		}
		return &http.Response{
			StatusCode: status, Body: io.NopCloser(strings.NewReader(catalog)),
		}, nil
	}))
	return NewPub(client), &calls
}

func TestPubCancelledBeforeRequest(t *testing.T) {
	adapter, calls := pubFixture(t, 200, "{}")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := adapter.DefaultVersion(ctx, pubExample); !errors.Is(err, evidence.ErrRequest) || *calls != 0 {
		t.Fatalf("cancelled default: calls=%d, err=%v", *calls, err)
	}
}
