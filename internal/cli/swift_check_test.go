package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const swiftTestRepo = "/repos/apple/swift-sample"

func TestCheckSwiftPublishedReleaseAndDefault(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", "")
	for _, tc := range []struct {
		selector, explicit, tag string
	}{
		{"swift", "1.2.3", "1.2.3"},
		{"swiftpm", "1.2.3", "v1.2.3"},
		{"spm", "", "v1.2.3"},
	} {
		t.Run(tc.selector, func(t *testing.T) {
			reqs := []string{}
			transport := swiftCheckTransport(t, tc.tag, "2025-01-01T00:00:00Z", &reqs, nil)
			args := []string{"check", tc.selector, "https://GitHub.com/Apple/Swift-Sample.git/", "--json"}
			if tc.explicit != "" {
				args = append(args, "--version", tc.explicit)
			}
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), args, nil, &stdout, &stderr, transport, listCheckClock)
			var result struct {
				Ecosystem, Package, Version, Status string
				AgeDays                             int    `json:"age_days"`
				Latest                              string `json:"latest_version"`
			}
			err := json.Unmarshal(stdout.Bytes(), &result)
			if code != 0 || err != nil || stderr.Len() != 0 || result.Ecosystem != "swift" ||
				result.Package != "https://github.com/apple/swift-sample" || result.Version != "1.2.3" ||
				result.Status != "pass" || result.AgeDays != 14 || result.Latest != "1.2.3" {
				t.Fatalf("exit=%d stdout=%s stderr=%s requests=%v JSON error=%v", code, &stdout, &stderr, reqs, err)
			}
			refPaths := []string{swiftTestRepo + "/git/ref/tags/1.2.3", swiftTestRepo + "/git/ref/tags/v1.2.3"}
			want := []string{swiftTestRepo}
			if tc.explicit == "" {
				want = append(want, swiftTestRepo+"/releases/latest")
				want = append(want, refPaths...)
				want = append(want, "/v1/query")
			} else {
				want = append(want, refPaths...)
				want = append(want, swiftTestRepo+"/releases/tags/"+tc.tag, "/v1/query", swiftTestRepo+"/releases/latest")
			}
			if !reflect.DeepEqual(reqs, want) {
				t.Errorf("requests = %v, want %v", reqs, want)
			}
		})
	}
}

func TestCheckSwiftEvidenceUnavailable(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, tc := range []struct {
		name, endpoint, body, reason string
		status                       int
		explicit                     bool
	}{
		{"default missing", "/releases/latest", "{}", "DEFAULT_UNAVAILABLE", 404, false},
		{"ref response mismatch", "/git/ref/tags/1.2.3", swiftFixtureRef("renamed"), "METADATA_UNAVAILABLE", 200, true},
		{"both tags found", "/git/ref/tags/v1.2.3", swiftFixtureRef("v1.2.3"), "METADATA_UNAVAILABLE", 200, true},
		{"conflicting release URL", "/releases/tags/1.2.3", `{"id":5,"url":"https://api.github.com/repos/other/project/releases/5","tag_name":"1.2.3","draft":false,"prerelease":false}`, "METADATA_UNAVAILABLE", 200, true},
		{"release missing", "/releases/tags/1.2.3", "{}", "VERSION_UNAVAILABLE", 404, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			transport := swiftCheckTransport(t, "1.2.3", "", &calls, func(path string) (int, string) {
				if path == swiftTestRepo+tc.endpoint {
					return tc.status, tc.body
				}
				return 0, ""
			})
			args := []string{"check", "swift", "https://github.com/apple/swift-sample", "--json"}
			if tc.explicit {
				args = append(args, "--version", "1.2.3")
			}
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), args, nil, &stdout, &stderr, transport, listCheckClock)
			if code != 1 || !strings.Contains(stdout.String(), tc.reason) || stderr.Len() != 0 {
				t.Fatalf("exit=%d stdout=%s stderr=%s requests=%v", code, &stdout, &stderr, calls)
			}
			for _, path := range calls {
				if path == "/v1/query" {
					t.Fatalf("OSV queried without verified release: %v", calls)
				}
			}
		})
	}
}

func TestCheckSwiftMissingPublicationDate(t *testing.T) {
	t.Chdir(t.TempDir())
	var calls []string
	transport := swiftCheckTransport(t, "1.2.3", "", &calls, nil)
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"check", "swift", "https://github.com/apple/swift-sample", "--json"},
		nil, &stdout, &stderr, transport, listCheckClock)
	if code != 1 || !strings.Contains(stdout.String(), "AGE_UNKNOWN") || stderr.Len() != 0 ||
		!strings.Contains(strings.Join(calls, " "), "/v1/query") {
		t.Fatalf("exit=%d stdout=%s stderr=%s requests=%v", code, &stdout, &stderr, calls)
	}
}

func swiftCheckTransport(t *testing.T, tag, publication string, calls *[]string, override func(string) (int, string)) fixtureTransport {
	t.Helper()
	return func(req *http.Request) (*http.Response, error) {
		path := req.URL.Path
		*calls = append(*calls, path)
		status, body := 200, "{}"
		switch req.URL.Host {
		case "api.github.com":
			if req.Method != http.MethodGet || req.URL.Scheme != "https" ||
				req.Header.Get("Accept") != "application/vnd.github+json" || req.Header.Get("Authorization") != "" {
				t.Fatalf("unexpected GitHub request %s %s %v", req.Method, req.URL, req.Header)
			}
			switch path {
			case swiftTestRepo:
				body = `{"full_name":"Apple/Swift-Sample","private":false,"visibility":"public"}`
			case swiftTestRepo + "/releases/latest", swiftTestRepo + "/releases/tags/" + tag:
				date := "null"
				if publication != "" {
					date = fmt.Sprintf("%q", publication)
				}
				body = fmt.Sprintf(`{"id":5,"url":"https://api.github.com/repos/Apple/Swift-Sample/releases/5","tag_name":%q,"draft":false,"prerelease":false,"published_at":%s}`, tag, date)
			case swiftTestRepo + "/git/ref/tags/" + tag:
				body = swiftFixtureRef(tag)
			case swiftTestRepo + "/git/ref/tags/1.2.3", swiftTestRepo + "/git/ref/tags/v1.2.3":
				status = 404
			default:
				t.Fatalf("unexpected GitHub path %q", path)
			}
		case "api.osv.dev":
			var actual struct {
				Package struct{ Name, Ecosystem string }
				Version string
			}
			if err := json.NewDecoder(req.Body).Decode(&actual); err != nil || req.Method != http.MethodPost || path != "/v1/query" ||
				actual.Version != "1.2.3" || actual.Package.Ecosystem != "SwiftURL" || actual.Package.Name != "github.com/apple/swift-sample" {
				t.Fatalf("unexpected OSV request %+v: %v", actual, err)
			}
		default:
			t.Fatalf("unexpected provider %s", req.URL)
		}
		if override != nil {
			if code, value := override(path); code != 0 {
				status, body = code, value
			}
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
}

func swiftFixtureRef(tag string) string {
	return fmt.Sprintf(`{"ref":"refs/tags/%s","url":"https://api.github.com/repos/Apple/Swift-Sample/git/refs/tags/%s","object":{"type":"tag","sha":"aa218f56b14c9653891f9e74264a383fa43fefbd"}}`, tag, tag)
}
