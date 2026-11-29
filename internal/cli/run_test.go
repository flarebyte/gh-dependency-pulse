package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestRun(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		code int
		out  string
		err  string
	}{
		{"no arguments", nil, 0, "Usage:", ""},
		{"help", []string{"--help"}, 0, "Usage:", ""},
		{"short help", []string{"-h"}, 0, "Usage:", ""},
		{"version", []string{"--version"}, 0, "development build", ""},
		{"check requires coordinates", []string{"check", "--json"}, 2, "", "check requires"},
		{"check help", []string{"check", "--help"}, 0, "Usage:", ""},
		{"unsupported install", []string{"install", "maven", "org.example:sample"}, 2, "", "native install is not supported"},
		{"unknown command", []string{"unknown"}, 2, "", "unsupported command"},
		{"unexpected help argument", []string{"--help", "extra"}, 2, "", "unsupported command"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := Run(tc.args, &stdout, &stderr); code != tc.code {
				t.Fatalf("exit code = %d, want %d", code, tc.code)
			}
			for _, stream := range []struct{ got, want string }{{stdout.String(), tc.out}, {stderr.String(), tc.err}} {
				if (stream.want == "" && stream.got != "") || !strings.Contains(stream.got, stream.want) {
					t.Errorf("stream = %q, want %q", stream.got, stream.want)
				}
			}
		})
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("closed output") }

func TestOutputFailure(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"--version"}} {
		var stderr bytes.Buffer
		if code := Run(args, failingWriter{}, &stderr); code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
	}
}

type fixtureTransport func(*http.Request) (*http.Response, error)

func (f fixtureTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestCheckCLI(t *testing.T) {
	for _, alias := range []string{"npm", "javascript", "js", "typescript", "ts"} {
		t.Run(alias, func(t *testing.T) {
			t.Chdir(t.TempDir())
			t.Setenv("PATH", "")
			var calls int
			transport := fixtureTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				status, body := 200, "{}"
				switch req.URL.Host {
				case "api.deps.dev":
					if req.URL.EscapedPath() == "/v3/systems/NPM/packages/@scope%2Fexample/versions/1.2.3" {
						body = `{"versionKey":{"system":"NPM","name":"@scope/example","version":"1.2.3"},"publishedAt":"2025-01-01T00:00:00Z"}`
					} else {
						// Failure of the informational latest lookup cannot change the verdict.
						status = 503
					}
				case "api.osv.dev":
					if req.Method != "POST" || req.URL.Path != "/v1/query" {
						t.Fatalf("unexpected OSV request: %s %s", req.Method, req.URL)
					}
					var query struct {
						Version string
						Package struct{ Ecosystem, Name string }
					}
					if err := json.NewDecoder(req.Body).Decode(&query); err != nil ||
						query.Version != "1.2.3" || query.Package.Ecosystem != "npm" || query.Package.Name != "@scope/example" {
						t.Fatalf("OSV query = %+v, error = %v", query, err)
					}
				default:
					t.Fatalf("unexpected provider: %s", req.URL.Host)
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			now := func() time.Time { return time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC) }
			var stdout, stderr bytes.Buffer
			args := []string{"check", alias, "@scope/example", "--version", "1.2.3"}
			code := run(context.Background(), append(args, "--json"), nil, &stdout, &stderr, transport, now)
			const expected = `{"ecosystem":"npm","package":"@scope/example","version":"1.2.3","status":"pass","reasons":[],"advisory_ids":[],"age_days":14,"latest_version":null,"advisories":[],"coverage":"direct-package-only"}`
			var got, want map[string]json.RawMessage
			if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(expected), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) || code != 0 || calls != 3 || stderr.Len() != 0 {
				t.Fatalf("code=%d calls=%d stdout=%s stderr=%s", code, calls, &stdout, &stderr)
			}
			stdout.Reset()
			code = run(context.Background(), args, nil, &stdout, &stderr, transport, now)
			if code != 0 || !strings.Contains(stdout.String(), "Status: pass") || !strings.Contains(stdout.String(), "Age (days): 14") {
				t.Fatalf("Markdown exit=%d, stdout=%s, stderr=%s", code, &stdout, &stderr)
			}
			if code := run(context.Background(), args, nil, failingWriter{}, &stderr, transport, now); code != 1 {
				t.Fatalf("writer failure exit=%d", code)
			}
		})
	}
}

func TestCheckInvalidUsageNeverCallsProviders(t *testing.T) {
	tests := [][]string{
		{"check"},
		{"check", "go", "example"},
		{"check", "golang", "github.com/Owner/Module/v2", "--version", "v1.2.3"},
		{"check", "golang", "github.com/Owner/Module", "--version", "main"},
		{"check", "python", "requests[security]"},
		{"check", "uv", "requests", "--version", ">=2"},
		{"check", "cargo", "serde", "--version", "^1.2.3"},
		{"check", "mvn", "org.example:sample:classifier"},
		{"check", "gradle", "org.example:sample", "--version", "1.+"},
		{"check", "maven", "org.example:sample", "--version", "1.0-SNAPSHOT"},
		{"check", "swift", "example"},
		{"check", "swift", "https://user:secret@github.com/apple/test"},
		{"check", "swiftpm", "https://github.com/apple/test", "--version", "main"},
		{"check", "spm", "https://github.com/apple/test", "--version", "v1.2.3"},
		{"check", "npm", "https://user:secret@example.com/pkg"},
		{"check", "npm", "@scope/../example"},
		{"check", "npm", "example", "--version", "latest"},
		{"check", "npm", "example", "--version", ""},
		{"check", "npm", "example", "--version", "1.2.3-00"},
		{"check", "npm", "example", "--min-age-days", "-1"},
		{"check", "npm", "example", "--format", "table"},
		{"check", "npm", "example", "--format", "markdown", "--json"},
		{"check", "npm", "example", "--bad-flag=secret"},
	}
	for _, args := range tests {
		var stdout, stderr bytes.Buffer
		transport := fixtureTransport(func(*http.Request) (*http.Response, error) {
			t.Fatalf("provider called for %q", args)
			return nil, nil
		})
		if code := run(context.Background(), args, nil, &stdout, &stderr, transport, time.Now); code != 2 ||
			stdout.Len() != 0 || stderr.Len() == 0 || strings.Contains(stderr.String(), "secret") {
			t.Errorf("args=%q code=%d stdout=%q stderr=%q", args, code, stdout.String(), stderr.String())
		}
	}
}

func TestCheckDefaultVersionAndAdvisoryOutput(t *testing.T) {
	var requests []string
	transport := fixtureTransport(func(req *http.Request) (*http.Response, error) {
		requests = append(requests, req.URL.Path)
		var body string
		switch req.URL.Path {
		case "/v3/systems/NPM/packages/example":
			body = `{"packageKey":{"system":"NPM","name":"example"},"versions":[{"versionKey":{"system":"NPM","name":"example","version":"1.2.3"},"isDefault":true}]}`
		case "/v3/systems/NPM/packages/example/versions/1.2.3":
			body = `{"versionKey":{"system":"NPM","name":"example","version":"1.2.3"}}`
		case "/v1/query":
			body = `{"vulns":[{"id":"GHSA-example-a","summary":"[title](https://example.com)"},{"id":"GHSA-example-b","summary":"unsafe\u001btext"}]}`
		default:
			t.Fatalf("unexpected request: %s", req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})

	var stdout, stderr bytes.Buffer
	args := []string{"check", "npm", "example", "--min-age-days", "0"}
	code := run(context.Background(), args, nil, &stdout, &stderr, transport, time.Now)
	out := stdout.String()
	if code != 1 || len(requests) != 3 || stderr.Len() != 0 {
		t.Fatalf("exit=%d requests=%v stdout=%s stderr=%s", code, requests, out, &stderr)
	}
	for _, expected := range []string{"Status: fail", "Version: 1\\.2\\.3", "Latest version: 1\\.2\\.3", "ADVISORY\\_FOUND", "GHSA\\-example\\-b", "\\[title\\]\\("} {
		if !strings.Contains(out, expected) {
			t.Errorf("Markdown missing %q: %s", expected, out)
		}
	}
	if strings.Contains(out, "AGE") || strings.Contains(out, "unsafe") || strings.ContainsRune(out, '\x1b') {
		t.Errorf("unexpected age reason or unsafe title in %q", out)
	}
}

func TestCheckProjectDefaults(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile(".gh-dependency-pulse.cue", []byte("minAgeDays: 30\nformat: \"json\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	transport := fixtureTransport(func(req *http.Request) (*http.Response, error) {
		body := `{}`
		status := http.StatusOK
		switch req.URL.Path {
		case "/v3/systems/NPM/packages/example/versions/1.2.3":
			body = `{"versionKey":{"system":"NPM","name":"example","version":"1.2.3"},"publishedAt":"2025-01-01T00:00:00Z"}`
		case "/v3/systems/NPM/packages/example":
			status = http.StatusNotFound
		case "/v1/query":
		default:
			t.Fatalf("unexpected provider path: %s", req.URL.Path)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	now := func() time.Time { return time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC) }
	for _, tc := range []struct {
		name     string
		flags    []string
		code     int
		fragment string
	}{
		{"file defaults", nil, 1, `"status":"review"`},
		{"zero overrides file", []string{"--min-age-days", "0"}, 0, `"status":"pass"`},
		{"markdown overrides file", []string{"--format", "markdown"}, 1, "Status: review"},
		{"both explicit values", []string{"--min-age-days", "0", "--format", "markdown"}, 0, "Status: pass"},
		{"equivalent JSON switches", []string{"--format", "json", "--json"}, 1, `"status":"review"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			args := append([]string{"check", "npm", "example", "--version", "1.2.3"}, tc.flags...)
			code := run(context.Background(), args, nil, &stdout, &stderr, transport, now)
			if code != tc.code || !strings.Contains(stdout.String(), tc.fragment) || stderr.Len() != 0 {
				t.Fatalf("exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
			}
		})
	}

	if err := os.WriteFile(".gh-dependency-pulse.cue", []byte(`format: "markdown"`), 0600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"check", "npm", "example", "--version", "1.2.3", "--json"}, nil, &stdout, &stderr, transport, now)
	if code != 0 || !strings.Contains(stdout.String(), `"status":"pass"`) || stderr.Len() != 0 {
		t.Fatalf("JSON alias did not override the file format: exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func TestInvalidProjectDefaultsBlockCheckAndKeepHelpAvailable(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile(".gh-dependency-pulse.cue", []byte(`format: "table"`), 0600); err != nil {
		t.Fatal(err)
	}
	transport := fixtureTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("provider called with invalid configuration")
		return nil, nil
	})
	var stdout, stderr bytes.Buffer
	args := []string{"check", "npm", "example", "--min-age-days", "0", "--format", "json"}
	if code := run(context.Background(), args, nil, &stdout, &stderr, transport, time.Now); code != 2 ||
		stdout.Len() != 0 || !strings.Contains(stderr.String(), ".gh-dependency-pulse.cue") {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	for _, args := range [][]string{{"--help"}, {"--version"}, {"check", "--help"}} {
		stdout.Reset()
		stderr.Reset()
		if code := run(context.Background(), args, nil, &stdout, &stderr, transport, time.Now); code != 0 ||
			stdout.Len() == 0 || stderr.Len() != 0 {
			t.Fatalf("args=%v exit=%d stdout=%q stderr=%q", args, code, stdout.String(), stderr.String())
		}
	}
}
