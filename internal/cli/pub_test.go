package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

const pubDated = `{"version":"1.2.3","pubspec":{"name":"example","version":"1.2.3"},"published":"2025-01-01T00:00:00Z"}`
const pubUndated = `{"version":"1.2.3","pubspec":{"name":"example","version":"1.2.3"}}`
const pubRetracted = `{"version":"1.2.3","pubspec":{"name":"example","version":"1.2.3"},"retracted":true}`

func TestPubChecks(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, tc := range []struct {
		name, selector, requested, record, latest, status string
		wantCode                                          int
		reasons                                           []string
		osv                                               bool
	}{
		{"default", "dart", "", pubDated, pubDated, "pass", 0, []string{}, true},
		{"exact", "pub", "1.2.3", pubDated, pubDated, "pass", 0, []string{}, true},
		{"no date", "pub", "1.2.3", pubUndated, pubUndated, "review", 1, []string{"AGE_UNKNOWN"}, true},
		{"missing default", "dart", "", pubDated, "null", "review", 1, []string{"DEFAULT_UNAVAILABLE"}, false},
		{"ambiguous default", "pub", "", pubDated + "," + pubDated, pubDated, "review", 1, []string{"METADATA_UNAVAILABLE"}, false},
		{"conflicting name", "pub", "1.2.3", strings.ReplaceAll(pubDated, "example", "other"), "null", "review", 1, []string{"ADVISORIES_INCOMPLETE", "METADATA_UNAVAILABLE"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			transport := pubTransport(t, tc.record, tc.latest, "{}", &calls)
			args := []string{"check", tc.selector, "example", "--json"}
			if tc.requested != "" {
				args = append(args, "--version", tc.requested)
			}
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), args, nil, &stdout, &stderr, transport, pubTestClock)
			var result struct {
				Status, Ecosystem, Package string
				Version                    *string
				Reasons                    []string
			}
			wantCalls := []string{"pub"}
			if tc.osv {
				wantCalls = append(wantCalls, "osv")
			}
			err := json.Unmarshal(stdout.Bytes(), &result)
			if err != nil || code != tc.wantCode || stderr.Len() != 0 || result.Ecosystem != "pub" ||
				result.Package != "example" || result.Status != tc.status || !reflect.DeepEqual(result.Reasons, tc.reasons) ||
				!reflect.DeepEqual(calls, wantCalls) {
				t.Fatalf("code=%d stdout=%s stderr=%s calls=%v JSON error=%v", code, &stdout, &stderr, calls, err)
			}
		})
	}
}

func TestPubRetractedReleaseBlocksInstallWithIncompleteOSV(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	t.Setenv("PUB_HOSTED_URL", "")
	var calls []string
	transport := pubTransport(t, pubRetracted, pubRetracted, `{"next_page_token":"again"}`, &calls)
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"install", "dart", "example"}, nil, &stdout, &stderr, transport, pubTestClock)
	out := stderr.String()
	if code != 1 || stdout.Len() != 0 || strings.Contains(out, "PATH") ||
		!strings.Contains(out, "Status: fail") || !strings.Contains(out, `RELEASE\_RETRACTED`) ||
		!strings.Contains(out, `ADVISORIES\_INCOMPLETE`) || !reflect.DeepEqual(calls, []string{"pub", "osv", "osv"}) {
		t.Fatalf("code=%d stdout=%s stderr=%s calls=%v", code, &stdout, &stderr, calls)
	}
}

func TestPubInstallGuidanceAndExactArgs(t *testing.T) {
	t.Chdir(t.TempDir())
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	t.Setenv("PUB_HOSTED_URL", "https://pub.dev/")
	args := []string{"install", "pub", "example", "--version", "1.2.3"}
	var calls []string
	transport := pubTransport(t, pubDated, pubDated, "{}", &calls)
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), args, nil, &stdout, &stderr, transport, pubTestClock); code != 1 ||
		stdout.Len() != 0 || !strings.Contains(stderr.String(), "dart was not found on PATH") ||
		!strings.Contains(stderr.String(), "macOS:") || !strings.Contains(stderr.String(), "https://dart.dev/get-dart") {
		t.Fatalf("missing Dart stdout=%s stderr=%s", &stdout, &stderr)
	}
	if runtime.GOOS == "windows" {
		return
	}
	const stub = `#!/bin/sh
IFS= read -r input
printf '%s\n' "$@" "$input"
printf 'native Dart stderr\n' >&2
exit 7
`
	if err := os.WriteFile(filepath.Join(bin, "dart"), []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	calls = nil
	code := run(context.Background(), args, strings.NewReader("input\n"), &stdout, &stderr, transport, pubTestClock)
	if code != 7 || stdout.String() != "pub\nadd\nexample:1.2.3\ninput\n" ||
		stderr.String() != "native Dart stderr\n" || !reflect.DeepEqual(calls, []string{"pub", "osv"}) {
		t.Fatalf("code=%d stdout=%s stderr=%s calls=%v", code, &stdout, &stderr, calls)
	}
}

func TestPubRejectsUnsupportedInstallInputs(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PUB_HOSTED_URL", "")
	for _, args := range [][]string{
		{"install", "dart", "dev"},
		{"install", "pub", "override"},
		{"check", "pub", "Example"},
		{"check", "pub", "example", "--version", "^1.2.3"},
		{"check", "dart", "https://pub.dev/packages/example"},
	} {
		assertInstallUsageFailure(t, args)
	}
	t.Setenv("PUB_HOSTED_URL", "https://user:secret@example.test")
	assertInstallUsageFailure(t, []string{"install", "dart", "example"})
	var calls []string
	var stdout, stderr bytes.Buffer
	transport := pubTransport(t, pubDated, pubDated, "{}", &calls)
	if code := run(context.Background(), []string{"check", "pub", "example"}, nil, &stdout, &stderr, transport, pubTestClock); code != 0 {
		t.Fatalf("check depends on native host environment: %d %s", code, &stderr)
	}
}

func pubTestClock() time.Time {
	return time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)
}

func pubTransport(t *testing.T, records, latest, osv string, calls *[]string) fixtureTransport {
	t.Helper()
	return func(req *http.Request) (*http.Response, error) {
		var body string
		switch {
		case req.URL.Host == "pub.dev" && req.URL.Path == "/api/packages/example":
			if req.Method != http.MethodGet || req.Header.Get("Accept") != "application/vnd.pub.v2+json" {
				t.Fatalf("unexpected Pub request %s %s", req.Method, req.URL)
			}
			*calls = append(*calls, "pub")
			body = `{"name":"example","versions":[` + records + `],"latest":` + latest + `}`
		case req.URL.Host == "api.osv.dev" && req.URL.Path == "/v1/query":
			var query struct {
				Version string
				Package struct{ Ecosystem, Name string }
			}
			if err := json.NewDecoder(req.Body).Decode(&query); err != nil || query.Version != "1.2.3" ||
				query.Package.Ecosystem != "Pub" || query.Package.Name != "example" {
				t.Fatalf("OSV query=%+v error=%v", query, err)
			}
			*calls = append(*calls, "osv")
			body = osv
		default:
			t.Fatalf("unexpected provider %s %s", req.Method, req.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
}
