package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/flarebyte/gh-dependency-pulse/internal/check"
)

func TestInstallUsesCheckedRelease(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("CLI integration fixture uses /bin/sh")
	}
	t.Chdir(t.TempDir())
	writeInstallConfig(t, "minAgeDays: 30\nformat: \"json\"")
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	t.Setenv("PULSE_INSTALL_TEST", "inherited")
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	const script = `#!/bin/sh
IFS= read -r input
printf '%s\n' "$PWD" "$PULSE_INSTALL_TEST" "$input" "$@"
printf 'native stderr\n' >&2
exit 7
`
	for _, tc := range []struct {
		selector, binary, system, name, input, version, flag string
		wantArgv                                             []string
	}{
		{"typescript", "npm", "NPM", "@scope/-example", "@scope/-example", "1.2.3", "1.2.3", []string{"install", "--save-exact", "@scope/-example@1.2.3"}},
		{"rust", "cargo", "CARGO", "serde_json", "serde_json", "1.2.3", "1.2.3", []string{"add", "serde_json@=1.2.3"}},
		{"python", "uv", "PYPI", "typing-extensions", "Typing_Extensions", "4.12.2", "4.12.02", []string{"add", "typing-extensions==4.12.2"}},
		{"golang", "go", "GO", "github.com/Owner/Module/v2", "github.com/Owner/Module/v2", "v2.0.0-20240101120000-abcdef012345", "", []string{"get", "github.com/Owner/Module/v2@v2.0.0-20240101120000-abcdef012345"}},
	} {
		t.Run(tc.selector, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(bin, tc.binary), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			var paths []string
			basePath := "/v3/systems/" + tc.system + "/packages/" + url.PathEscape(tc.name)
			releasePath := basePath + "/versions/" + tc.version
			key := map[string]string{"system": tc.system, "name": tc.name, "version": tc.version}
			transport := fixtureTransport(func(req *http.Request) (*http.Response, error) {
				path := req.URL.EscapedPath()
				paths = append(paths, path)
				switch path {
				case basePath:
					return installResponse(t, map[string]any{
						"packageKey": map[string]string{"system": tc.system, "name": tc.name},
						"versions":   []any{map[string]any{"versionKey": key, "isDefault": true}},
					}), nil
				case releasePath:
					return installResponse(t, map[string]any{"versionKey": key, "publishedAt": "2025-01-01T00:00:00Z"}), nil
				case "/v1/query":
					return installResponse(t, map[string]any{}), nil
				default:
					t.Fatalf("unexpected provider path %s", path)
					return nil, nil
				}
			})
			var stdout, stderr bytes.Buffer
			args := []string{"install", tc.selector, tc.input, "--min-age-days", "0"}
			wantPaths := []string{releasePath, "/v1/query"}
			if tc.flag != "" {
				args = append(args, "--version", tc.flag)
			} else {
				wantPaths = append([]string{basePath}, wantPaths...)
			}
			now := func() time.Time { return time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC) }
			code := run(context.Background(), args, strings.NewReader("sample input\n"), &stdout, &stderr, transport, now)
			wantStdout := append([]string{cwd, "inherited", "sample input"}, tc.wantArgv...)
			if code != 7 || stdout.String() != strings.Join(wantStdout, "\n")+"\n" ||
				stderr.String() != "native stderr\n" || !reflect.DeepEqual(paths, wantPaths) {
				t.Fatalf("code=%d stdout=%q stderr=%q requests=%v", code, stdout.String(), stderr.String(), paths)
			}
		})
	}
}

func TestInstallNeverLaunchesOnBlockedCheck(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", "")
	writeInstallConfig(t, "minAgeDays: 30\nformat: \"json\"")
	for _, advisory := range []bool{false, true} {
		var calls int
		transport := fixtureTransport(func(req *http.Request) (*http.Response, error) {
			calls++
			switch req.URL.Path {
			case "/v3/systems/NPM/packages/example/versions/1.2.3":
				return installResponse(t, map[string]any{
					"versionKey":  map[string]string{"system": "NPM", "name": "example", "version": "1.2.3"},
					"publishedAt": "2025-01-01T00:00:00Z",
				}), nil
			case "/v1/query":
				if advisory {
					return installResponse(t, map[string]any{"vulns": []any{map[string]string{"id": "TEST-1"}}}), nil
				}
				return installResponse(t, map[string]any{}), nil
			default:
				t.Fatalf("unexpected provider request %s", req.URL.Path)
				return nil, nil
			}
		})
		var stdout, stderr bytes.Buffer
		now := func() time.Time { return time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC) }
		code := run(context.Background(), []string{"install", "npm", "example", "--version", "1.2.3"},
			nil, &stdout, &stderr, transport, now)
		wantStatus := "review"
		if advisory {
			wantStatus = "fail"
		}
		if code != 1 || calls != 2 || stdout.Len() != 0 || strings.Contains(stderr.String(), "PATH") ||
			!strings.Contains(stderr.String(), "Status: "+wantStatus) {
			t.Fatalf("code=%d calls=%d stdout=%q stderr=%q", code, calls, stdout.String(), stderr.String())
		}
	}
}

func TestInstallGateRequiresPassAndExactVersion(t *testing.T) {
	version := "1.2.3"
	for _, result := range []check.Result{
		{Status: "fail", Version: &version},
		{Status: "review", Version: &version},
		{Status: "pass"},
	} {
		code := finishInstall(result, io.Discard, func(string, string) int {
			t.Fatal("blocked result reached the native launch and lookup path")
			return 0
		})
		if code != 1 {
			t.Errorf("exit %d for result %+v", code, result)
		}
	}
}

func TestInstallInvalidUsageNeverCallsProviders(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, args := range [][]string{
		{"install", "npm", "example", "--format", "json"},
		{"install", "npm", "example", "--json"},
		{"install", "js", "--", "--example"},
		{"install", "js", "--", "-example"},
		{"check", "js", "--", "--example"},
		{"install", "npm", "example", "--version", "latest"},
	} {
		assertInstallUsageFailure(t, args)
	}
	writeInstallConfig(t, "format: \"table\"")
	assertInstallUsageFailure(t, []string{"install", "npm", "example", "--min-age-days", "0"})
}

func assertInstallUsageFailure(t *testing.T, args []string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	transport := fixtureTransport(func(*http.Request) (*http.Response, error) {
		t.Fatalf("provider called for %q", args)
		return nil, nil
	})
	if code := run(context.Background(), args, nil, &stdout, &stderr, transport, time.Now); code != 2 ||
		stdout.Len() != 0 || stderr.Len() == 0 {
		t.Fatalf("args=%q code=%d stdout=%q stderr=%q", args, code, stdout.String(), stderr.String())
	}
}

func writeInstallConfig(t *testing.T, contents string) {
	t.Helper()
	if err := os.WriteFile(".gh-dependency-pulse.cue", []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func installResponse(t *testing.T, payload any) *http.Response {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data))}
}
