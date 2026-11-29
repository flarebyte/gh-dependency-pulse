package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/flarebyte/gh-dependency-pulse/internal/evidence"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

var scopedNPM = evidence.Identity{Ecosystem: "npm", OSVEcosystem: "npm", Name: "@scope/example"}

func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestDefaultVersion(t *testing.T) {
	const key = `"packageKey":{"name":"@scope/example","system":"NPM"}`
	const defaultVersion = `{"versionKey":{"name":"@scope/example","system":"NPM","version":"1.2.3"},"isDefault":true}`
	tests := []struct {
		name string
		body string
		want string
		err  error
	}{
		{"single", "{" + key + `,"versions":[{},` + defaultVersion + "]}", "1.2.3", nil},
		{"none", "{" + key + `,"versions":[]}`, "", nil},
		{"ambiguous", "{" + key + `,"versions":[` + defaultVersion + "," + defaultVersion + "]}", "", nil},
		{"missing package key", "{}", "", evidence.ErrInvalid},
		{"conflicting default key", "{" + key + `,"versions":[` + strings.Replace(defaultVersion, "@scope/example", "other", 1) + "]}", "", evidence.ErrInvalid},
		{"missing default version", "{" + key + `,"versions":[{"isDefault":true}]}`, "", evidence.ErrInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := NewClient(transportFunc(func(req *http.Request) (*http.Response, error) {
				if req.Method != "GET" || req.URL.Scheme != "https" || req.URL.Host != "api.deps.dev" ||
					req.URL.Path != "/v3/systems/NPM/packages/@scope/example" || !strings.HasSuffix(req.URL.EscapedPath(), "scope%2Fexample") {
					t.Fatalf("request = %v", req)
				}
				return response(200, tt.body), nil
			}))
			got, err := NewDepsDev(client, "NPM").DefaultVersion(t.Context(), scopedNPM)
			if got != tt.want || !errors.Is(err, tt.err) {
				t.Fatalf("default = %q, %v; want %q, %v", got, err, tt.want, tt.err)
			}
		})
	}
}

func TestExactRelease(t *testing.T) {
	const key = `"versionKey":{"name":"@scope/example","system":"NPM","version":"1.2.3+tag"}`
	tests := []struct {
		name       string
		body       string
		status     int
		deprecated bool
		published  bool
		err        error
	}{
		{"dated", "{" + key + `,"publishedAt":"2025-11-01T08:00:00Z","isDeprecated":true}`, 200, true, true, nil},
		{"undated", "{" + key + "}", 200, false, false, nil},
		{"wrong name", "{" + strings.Replace(key, "@scope/example", "other", 1) + "}", 200, false, false, evidence.ErrInvalid},
		{"wrong version", "{" + strings.Replace(key, "1.2.3+tag", "2.0.0", 1) + "}", 200, false, false, evidence.ErrInvalid},
		{"wrong date", "{" + key + `,"publishedAt":"yesterday","isDeprecated":true}`, 200, true, false, evidence.ErrInvalid},
		{"not found", "secret payload", 404, false, false, evidence.ErrNotFound},
		{"rate limited", "secret payload", 429, false, false, evidence.ErrRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := NewClient(transportFunc(func(req *http.Request) (*http.Response, error) {
				if !strings.HasSuffix(req.URL.EscapedPath(), "scope%2Fexample/versions/1.2.3+tag") {
					t.Fatalf("path = %s", req.URL.EscapedPath())
				}
				return response(tt.status, tt.body), nil
			}))
			got, err := NewDepsDev(client, "NPM").ExactRelease(t.Context(), scopedNPM, "1.2.3+tag")
			if got.Deprecated != tt.deprecated || (got.PublishedAt != nil) != tt.published || got.Retracted || !errors.Is(err, tt.err) {
				t.Fatalf("release = %+v, %v", got, err)
			}
		})
	}
}

func TestResponseBoundaries(t *testing.T) {
	for _, body := range []string{"", "[{}]", "{}{}", "{", "{}" + strings.Repeat(" ", maxBodyBytes)} {
		client := NewClient(transportFunc(func(*http.Request) (*http.Response, error) {
			return response(200, body), nil
		}))
		var out map[string]any
		if err := client.read(t.Context(), "GET", depsDevURL, nil, &out); !errors.Is(err, evidence.ErrInvalid) {
			t.Errorf("body of length %d yielded %v", len(body), err)
		}
	}
}

type canceledBody struct {
	ctx    context.Context
	closed bool
}

func (b *canceledBody) Read([]byte) (int, error) {
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}

func (b *canceledBody) Close() error {
	b.closed = true
	return nil
}

func TestDeadlineAndRedirect(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var body canceledBody
	client := NewClient(transportFunc(func(req *http.Request) (*http.Response, error) {
		deadline, ok := req.Context().Deadline()
		if !ok || time.Until(deadline) > requestTimeout {
			t.Fatal("missing request deadline")
		}
		body.ctx = req.Context()
		cancel()
		return &http.Response{StatusCode: 200, Body: &body}, nil
	}))
	var out map[string]any
	if err := client.read(ctx, "GET", depsDevURL, nil, &out); !errors.Is(err, evidence.ErrRequest) || !body.closed {
		t.Fatalf("canceled body: closed=%v error=%v", body.closed, err)
	}

	calls := 0
	client = NewClient(transportFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		resp := response(302, "")
		resp.Header.Set("Location", "https://other.invalid/sensitive")
		return resp, nil
	}))
	if err := client.read(t.Context(), "GET", depsDevURL, nil, &out); !errors.Is(err, evidence.ErrRequest) || calls != 1 {
		t.Fatalf("redirect: calls=%d error=%v", calls, err)
	}
}

func TestAdvisoryPage(t *testing.T) {
	client := NewClient(transportFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != osvQueryURL || req.Method != "POST" || req.Header.Get("Content-Type") != "application/json" {
			t.Fatalf("request = %v", req)
		}
		var query struct {
			Package map[string]string
			Version string
			Token   string `json:"page_token"`
		}
		if err := json.NewDecoder(req.Body).Decode(&query); err != nil {
			t.Fatal(err)
		}
		if query.Package["ecosystem"] != "npm" || query.Package["name"] != scopedNPM.Name || query.Version != "1.2.3" || query.Token != "cursor" {
			t.Fatalf("query = %+v", query)
		}
		return response(200, `{"next_page_token":"another","vulns":[{"id":"A-1","summary":"Title"},{"id":"A-2","withdrawn":"2025-01-01T00:00:00Z"},{"id":"A-3","summary":42},{"summary":"missing identifier"}]}`), nil
	}))
	page, err := client.AdvisoryPage(t.Context(), scopedNPM, "1.2.3", "cursor")
	if !errors.Is(err, evidence.ErrInvalid) || page.Next != "another" || len(page.Records) != 3 ||
		page.Records[0].Title != "Title" || !page.Records[1].Withdrawn || page.Records[2].Title != "" {
		t.Fatalf("page = %+v, %v", page, err)
	}
}

func TestNullAdvisoryFieldsAreIncomplete(t *testing.T) {
	bodies := []string{
		`{"next_page_token":null,"vulns":[{"id":"A-1"}]}`,
		`{"next_page_token":42,"vulns":[{"id":"A-1"}]}`,
		`{"next_page_token":"cursor","vulns":null}`,
	}
	for _, body := range bodies {
		client := NewClient(transportFunc(func(*http.Request) (*http.Response, error) {
			return response(200, body), nil
		}))
		page, err := client.AdvisoryPage(t.Context(), scopedNPM, "1.2.3", "")
		if !errors.Is(err, evidence.ErrInvalid) || (len(page.Records) == 0 && page.Next == "") {
			t.Errorf("body %q yielded %+v, %v", body, page, err)
		}
	}
}

func TestTransportFailureUsesLocalError(t *testing.T) {
	calls := 0
	client := NewClient(transportFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("failed to read https://user:password@host.invalid")
	}))
	_, err := NewDepsDev(client, "NPM").DefaultVersion(t.Context(), scopedNPM)
	if err != evidence.ErrRequest || calls != 1 {
		t.Fatalf("provider result: %v (%d requests)", err, calls)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = NewDepsDev(client, "NPM").DefaultVersion(ctx, scopedNPM)
	if err != evidence.ErrRequest || calls != 1 {
		t.Fatalf("canceled provider result: %v (%d requests)", err, calls)
	}
}
