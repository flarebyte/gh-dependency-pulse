package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestMappedReleaseChecks(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, target := range []struct {
		aliases                                                       []string
		ecosystem, system, osv, name, input, path, version, requested string
	}{
		{[]string{"go", "golang"}, "go", "GO", "Go", "github.com/Owner/Module/v2",
			"github.com/Owner/Module/v2", "github.com%2FOwner%2FModule%2Fv2",
			"v2.0.0-20240101120000-abcdef012345", "v2.0.0-20240101120000-abcdef012345"},
		{[]string{"pypi", "python", "py", "uv"}, "pypi", "PYPI", "PyPI", "typing-extensions",
			"Typing_.Extensions", "typing-extensions", "4.12.2", "4.12.02"},
		{[]string{"cargo", "rust"}, "cargo", "CARGO", "crates.io", "serde_json",
			"serde_json", "serde_json", "1.0.140", "1.0.140"},
		{[]string{"maven", "java", "mvn", "gradle", "kotlin", "kt"}, "maven", "MAVEN", "Maven", "org.example:sample",
			"org.example:sample", "org.example:sample", "3.17.0", "3.17.0"},
	} {
		for _, selector := range target.aliases {
			t.Run(selector, func(t *testing.T) {
				var paths []string
				key := map[string]string{"system": target.system, "name": target.name, "version": target.version}
				packagePath := "/v3/systems/" + target.system + "/packages/" + target.path
				versionPath := packagePath + "/versions/" + target.version
				transport := fixtureTransport(func(req *http.Request) (*http.Response, error) {
					path := req.URL.EscapedPath()
					paths = append(paths, path)
					var body any
					switch path {
					case versionPath:
						body = map[string]any{"versionKey": key, "publishedAt": "2025-01-01T00:00:00Z"}
					case packagePath:
						body = map[string]any{
							"packageKey": map[string]string{"system": target.system, "name": target.name},
							"versions":   []any{map[string]any{"versionKey": key, "isDefault": true}},
						}
					case "/v1/query":
						var query struct {
							Version string
							Package struct{ Ecosystem, Name string }
						}
						if err := json.NewDecoder(req.Body).Decode(&query); err != nil ||
							query.Version != target.version || query.Package.Ecosystem != target.osv || query.Package.Name != target.name {
							t.Fatalf("OSV query = %+v, error = %v", query, err)
						}
						body = map[string]any{}
					default:
						t.Fatalf("unexpected provider path %q", path)
					}
					data, err := json.Marshal(body)
					if err != nil {
						t.Fatal(err)
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}, nil
				})
				for _, explicit := range []bool{true, false} {
					paths = nil
					args := []string{"check", selector, target.input, "--json"}
					wantPaths := []string{packagePath, versionPath, "/v1/query"}
					if explicit {
						args = append(args, "--version", target.requested)
						wantPaths = []string{versionPath, "/v1/query", packagePath}
					}
					now := func() time.Time { return time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC) }
					var stdout, stderr bytes.Buffer
					var result struct {
						Ecosystem, Package, Version, Status string
						LatestVersion                       string `json:"latest_version"`
					}
					code := run(context.Background(), args, nil, &stdout, &stderr, transport, now)
					if err := json.Unmarshal(stdout.Bytes(), &result); err != nil || code != 0 || stderr.Len() != 0 ||
						result.Ecosystem != target.ecosystem || result.Package != target.name || result.Version != target.version ||
						result.LatestVersion != target.version || result.Status != "pass" || !reflect.DeepEqual(paths, wantPaths) {
						t.Fatalf("code=%d stdout=%s stderr=%s paths=%v JSON error=%v", code, &stdout, &stderr, paths, err)
					}
				}
			})
		}
	}
}

func TestMappedCheckRequiresMatchingReleaseEvidence(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, tc := range []struct {
		name, body, reason string
		status             int
		queryOSV           bool
	}{
		{"missing release", "{}", "VERSION_UNAVAILABLE", 404, false},
		{"conflicting name", `{"versionKey":{"system":"CARGO","name":"other","version":"1.0.0"}}`, "METADATA_UNAVAILABLE", 200, false},
		{"conflicting version", `{"versionKey":{"system":"CARGO","name":"example","version":"2.0.0"}}`, "METADATA_UNAVAILABLE", 200, false},
		{"malformed date on matching release", `{"versionKey":{"system":"CARGO","name":"example","version":"1.0.0"},"publishedAt":"invalid"}`, "METADATA_UNAVAILABLE", 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calledOSV := false
			transport := fixtureTransport(func(req *http.Request) (*http.Response, error) {
				status, body := http.StatusNotFound, "{}"
				switch req.URL.Path {
				case "/v3/systems/CARGO/packages/example/versions/1.0.0":
					status, body = tc.status, tc.body
				case "/v1/query":
					calledOSV = true
					status = http.StatusOK
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), []string{"check", "cargo", "example", "--version", "1.0.0", "--json"},
				nil, &stdout, &stderr, transport, time.Now)
			if code != 1 || calledOSV != tc.queryOSV || !strings.Contains(stdout.String(), tc.reason) || stderr.Len() != 0 {
				t.Fatalf("code=%d OSV called=%t stdout=%s stderr=%s", code, calledOSV, &stdout, &stderr)
			}
		})
	}
}

func TestUnsupportedInstallGuidance(t *testing.T) {
	transport := fixtureTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("unsupported install called a provider")
		return nil, nil
	})
	for _, selector := range []string{"maven", "gradle", "swift", "unknown"} {
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"install", selector, "org.example:sample"}, nil, &stdout, &stderr, transport, time.Now)
		if code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "gh dependency-pulse check") ||
			!strings.Contains(stderr.String(), "To install manually") {
			t.Fatalf("selector=%s code=%d stdout=%s stderr=%s", selector, code, &stdout, &stderr)
		}
	}
}
