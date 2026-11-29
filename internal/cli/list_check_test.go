package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flarebyte/gh-dependency-pulse/internal/listing"
)

func TestCheckedListDeduplicatesReleasesAndLatest(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeListFixture(t, dir, ".gh-dependency-pulse.cue", "minAgeDays: 30\nformat: \"json\"")
	writeListFixture(t, dir, "package.json", `{
		"dependencies":{"example":"1.2.3","unknown":"^1.0","local":"file:./x"},
		"devDependencies":{"example":"1.2.3"},
		"optionalDependencies":{"example":"2.0.0"}
	}`)
	transport, counts := listCheckFixture(t, nil)
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"list", "js", "--check", "--min-age-days", "0"}, nil, &stdout, &stderr, transport, listCheckClock)
	var result listing.Result
	err := json.Unmarshal(stdout.Bytes(), &result)
	wantCounts := map[string]int{"1.2.3": 1, "2.0.0": 1, "osv:1.2.3": 1, "osv:2.0.0": 1, "latest": 1}
	if code != 1 || err != nil || stderr.Len() != 0 || len(result.Packages) != 5 || !reflect.DeepEqual(counts, wantCounts) {
		t.Fatalf("code=%d stdout=%s stderr=%s counts=%v JSON error=%v", code, &stdout, &stderr, counts, err)
	}
	for _, row := range result.Packages {
		if row.RowCheck == nil || row.Reasons == nil || row.Advisories == nil {
			t.Fatalf("missing check fields: %+v", row)
		}
		switch row.Package {
		case "example":
			if row.Status != "pass" || row.AgeDays == nil || *row.AgeDays != 14 || row.LatestVersion == nil || *row.LatestVersion != "2.0.0" {
				t.Fatalf("bad exact result: %+v", row.RowCheck)
			}
		case "unknown", "local":
			reason := "EXACT_VERSION_UNKNOWN"
			if row.Package == "local" {
				reason = "UNSUPPORTED_SOURCE"
			}
			if row.Status != "review" || !reflect.DeepEqual(row.Reasons, []string{reason}) || row.AgeDays != nil || row.LatestVersion != nil {
				t.Fatalf("bad unresolved result: %+v", row.RowCheck)
			}
		default:
			t.Fatalf("unexpected package: %s", row.Package)
		}
	}
}

func TestCheckedListLimitCountsRowsAndFlushesPlainOutput(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	for _, size := range []int{50, 51} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			dependencies := map[string]string{"example": "1.2.3"}
			for i := range size - 2 {
				dependencies[fmt.Sprintf("local-%d", i)] = "file:./unavailable"
			}
			data, err := json.Marshal(map[string]any{
				"dependencies": dependencies, "devDependencies": map[string]string{"example": "1.2.3"},
			})
			if err != nil {
				t.Fatal(err)
			}
			writeListFixture(t, dir, "package.json", string(data))
			var output bytes.Buffer
			stdout := bufio.NewWriterSize(&output, 64<<10)
			var transport fixtureTransport
			if size == 51 {
				transport = offlineListTransport(t)
			} else {
				transport, _ = listCheckFixture(t, nil)
			}
			var stderr bytes.Buffer
			diagnostics := listDiagnosticWriter{write: func(p []byte) (int, error) {
				if size == 51 && (stdout.Buffered() != 0 || output.Len() == 0) {
					t.Fatal("plain listing was not flushed before diagnostics")
				}
				return stderr.Write(p)
			}}
			code := run(context.Background(), []string{"list", "npm", "--check", "--format", "json"}, nil, stdout, diagnostics, transport, listCheckClock)
			if err := stdout.Flush(); err != nil {
				t.Fatal(err)
			}
			var result listing.Result
			if err := json.Unmarshal(output.Bytes(), &result); err != nil || len(result.Packages) != size {
				t.Fatalf("rows=%d, JSON error=%v", len(result.Packages), err)
			}
			if size == 51 {
				if code != 2 || !strings.Contains(stderr.String(), "50 direct dependency rows") || strings.Contains(output.String(), "\"status\"") {
					t.Fatalf("overflow exit=%d, diagnostics=%q", code, stderr.String())
				}
			} else if code != 1 || stderr.Len() != 0 || result.Packages[0].RowCheck == nil {
				t.Fatalf("boundary exit=%d, diagnostics=%q", code, stderr.String())
			}
		})
	}
}

func TestCheckedListReportsProviderRateLimitsByStage(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeListFixture(t, dir, "package.json", `{"dependencies":{"example":"1.2.3"}}`)
	for _, tc := range []struct {
		name, provider, status string
		code                   int
		reasons                []string
	}{
		{"metadata", "deps.dev", "review", 1, []string{"METADATA_UNAVAILABLE"}},
		{"advisories", "OSV", "fail", 1, []string{"ADVISORIES_INCOMPLETE", "ADVISORY_FOUND"}},
		{"latest", "deps.dev", "pass", 0, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			transport, counts := listCheckFixture(t, func(key string, req *http.Request) (int, string) {
				switch {
				case tc.name == "metadata" && key == "1.2.3":
					return 429, "{}"
				case tc.name == "latest" && key == "latest":
					return 429, "{}"
				case tc.name == "advisories" && key == "osv:1.2.3":
					raw, _ := io.ReadAll(req.Body)
					if strings.Contains(string(raw), "\"page_token\"") {
						return 429, "{}"
					}
					return 200, `{"vulns":[{"id":"TEST-1","summary":"Example advisory"}],"next_page_token":"later"}`
				}
				return 0, ""
			})
			var stdout, stderr bytes.Buffer
			args := []string{"list", "npm", "--check", "--format", "json"}
			code := run(context.Background(), args, nil, &stdout, &stderr, transport, listCheckClock)
			var result listing.Result
			if err := json.Unmarshal(stdout.Bytes(), &result); err != nil || len(result.Packages) != 1 {
				t.Fatalf("stdout=%s JSON error=%v", &stdout, err)
			}
			row := result.Packages[0]
			if code != tc.code || row.Status != tc.status || !reflect.DeepEqual(row.Reasons, tc.reasons) ||
				len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], tc.provider+" rate limit") || stderr.Len() != 0 {
				t.Fatalf("exit=%d stdout=%s stderr=%s", code, &stdout, &stderr)
			}
			if tc.name == "metadata" && (counts["latest"] != 0 || counts["osv:1.2.3"] != 1) {
				t.Fatalf("metadata 429 must stop deps.dev only: %v", counts)
			}
			if tc.name == "advisories" && (len(row.Advisories) != 1 || row.Advisories[0].Title == nil || counts["latest"] != 1 || counts["osv:1.2.3"] != 2) {
				t.Fatalf("published finding or independent latest lost: %+v / %v", row, counts)
			}
			if tc.name == "latest" && row.LatestVersion != nil {
				t.Fatalf("latest should be unknown: %+v", row)
			}
		})
	}
}

func TestCheckedListCancellationPreservesStageResults(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeListFixture(t, dir, "package.json", `{"dependencies":{"example":"1.2.3"}}`)
	for _, tc := range []struct{ stage, reason, status string }{
		{"1.2.3", "METADATA_UNAVAILABLE", "review"},
		{"osv:1.2.3", "ADVISORIES_INCOMPLETE", "review"},
		{"latest", "", "pass"},
	} {
		t.Run(tc.stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			transport, _ := listCheckFixture(t, func(key string, req *http.Request) (int, string) {
				if key == tc.stage {
					cancel()
					<-req.Context().Done()
				}
				return 0, ""
			})
			var stdout, stderr bytes.Buffer
			code := run(ctx, []string{"list", "npm", "--check", "--format", "json"}, nil, &stdout, &stderr, transport, listCheckClock)
			var result listing.Result
			if err := json.Unmarshal(stdout.Bytes(), &result); err != nil || len(result.Packages) != 1 {
				t.Fatalf("stdout=%s JSON error=%v", &stdout, err)
			}
			row := result.Packages[0]
			want := []string{}
			if tc.reason != "" {
				want = append(want, tc.reason)
			}
			if row.Status != tc.status || !reflect.DeepEqual(row.Reasons, want) || row.LatestVersion != nil ||
				len(result.Warnings) != 0 || code != map[string]int{"pass": 0, "review": 1}[tc.status] || stderr.Len() != 0 {
				t.Fatalf("exit=%d stdout=%s stderr=%s", code, &stdout, &stderr)
			}
		})
	}
}

func TestCheckedListHumanFormats(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	writeListFixture(t, dir, "package.json", `{"dependencies":{"example":"1.2.3","unknown":"^2.0"}}`)
	for _, format := range []string{"markdown", "table"} {
		transport, _ := listCheckFixture(t, func(key string, _ *http.Request) (int, string) {
			if key == "osv:1.2.3" {
				return 200, `{"vulns":[{"id":"TEST-1","summary":"heading | text"}]}`
			}
			return 0, ""
		})
		var stdout, stderr bytes.Buffer
		code := run(context.Background(), []string{"list", "npm", "--check", "--format", format}, nil, &stdout, &stderr, transport, listCheckClock)
		for _, want := range []string{"Status", "Fail", "Review", "Advisories"} {
			if !strings.Contains(stdout.String(), want) {
				t.Errorf("%s missing %q: %s", format, want, &stdout)
			}
		}
		if code != 1 || stderr.Len() != 0 {
			t.Fatalf("%s exit=%d, diagnostic=%s", format, code, &stderr)
		}
	}
}

type listDiagnosticWriter struct {
	write func([]byte) (int, error)
}

func (w listDiagnosticWriter) Write(p []byte) (int, error) { return w.write(p) }

func listCheckClock() time.Time {
	return time.Date(2025, 1, 15, 0, 0, 0, 0, time.UTC)
}

func listCheckFixture(t *testing.T, override func(string, *http.Request) (int, string)) (fixtureTransport, map[string]int) {
	t.Helper()
	counts := make(map[string]int)
	var mu sync.Mutex
	return func(req *http.Request) (*http.Response, error) {
		var key, body string
		switch req.URL.Host {
		case "api.deps.dev":
			if version, ok := strings.CutPrefix(req.URL.Path, "/v3/systems/NPM/packages/example/versions/"); ok {
				key = version
				body = fmt.Sprintf(`{"versionKey":{"system":"NPM","name":"example","version":%q},"publishedAt":"2025-01-01T00:00:00Z"}`, version)
			} else if req.URL.Path == "/v3/systems/NPM/packages/example" {
				key = "latest"
				body = `{"packageKey":{"system":"NPM","name":"example"},"versions":[{"versionKey":{"system":"NPM","name":"example","version":"2.0.0"},"isDefault":true}]}`
			}
		case "api.osv.dev":
			raw, err := io.ReadAll(req.Body)
			if err != nil {
				t.Fatal(err)
			}
			req.Body = io.NopCloser(bytes.NewReader(raw))
			var query struct {
				Version string
				Package struct{ Name, Ecosystem string }
			}
			if err := json.Unmarshal(raw, &query); err != nil || query.Package.Name != "example" || query.Package.Ecosystem != "npm" {
				t.Fatalf("unexpected OSV query %s: %v", raw, err)
			}
			key, body = "osv:"+query.Version, "{}"
		}
		if key == "" {
			t.Fatalf("unexpected request %s", req.URL)
		}
		mu.Lock()
		counts[key]++
		mu.Unlock()
		status := 200
		if override != nil {
			if code, response := override(key, req); code != 0 {
				status, body = code, response
			}
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	}, counts
}

func TestCheckedListMapsOtherManifestAdapters(t *testing.T) {
	for _, tc := range []struct {
		selector, manifest, content, system, osv, name, version string
	}{
		{"golang", "go.mod", "module example.com/project\nrequire example.com/Module v1.2.3\n",
			"GO", "Go", "example.com/Module", "v1.2.3"},
		{"uv", "pyproject.toml", "[project]\nname = \"example\"\ndependencies = [\"Typing_Extensions==4.12.2\"]\n",
			"PYPI", "PyPI", "typing-extensions", "4.12.2"},
		{"rust", "Cargo.toml", "[package]\nname = \"example\"\nversion = \"0.1.0\"\n[dependencies]\nserde = \"=1.0.203\"\n",
			"CARGO", "crates.io", "serde", "1.0.203"},
		{"mvn", "pom.xml", `<project xmlns="http://maven.apache.org/POM/4.0.0">
			<properties><sample.version>3.17.0</sample.version></properties>
			<dependencies><dependency><groupId>org.example</groupId><artifactId>sample</artifactId>
			<version>${sample.version}</version><scope>runtime</scope></dependency></dependencies>
			</project>`, "MAVEN", "Maven", "org.example:sample", "3.17.0"},
		{"kotlin", "build.gradle.kts", `dependencies { implementation("org.example:sample:3.17.0") }`,
			"MAVEN", "Maven", "org.example:sample", "3.17.0"},
	} {
		t.Run(tc.selector, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			writeListFixture(t, dir, tc.manifest, tc.content)
			var paths []string
			base := "/v3/systems/" + tc.system + "/packages/" + tc.name
			transport := fixtureTransport(func(req *http.Request) (*http.Response, error) {
				var body string
				paths = append(paths, req.URL.Path)
				switch req.URL.Path {
				case base + "/versions/" + tc.version:
					body = fmt.Sprintf(`{"versionKey":{"system":%q,"name":%q,"version":%q},"publishedAt":"2025-01-01T00:00:00Z"}`, tc.system, tc.name, tc.version)
				case base:
					body = fmt.Sprintf(`{"packageKey":{"system":%q,"name":%q},"versions":[]}`, tc.system, tc.name)
				case "/v1/query":
					var query struct {
						Version string
						Package struct{ Ecosystem, Name string }
					}
					if err := json.NewDecoder(req.Body).Decode(&query); err != nil || query.Version != tc.version ||
						query.Package.Ecosystem != tc.osv || query.Package.Name != tc.name {
						t.Fatalf("unexpected OSV query %+v: %v", query, err)
					}
					body = "{}"
				default:
					t.Fatalf("unexpected request %s", req.URL)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			var stdout, stderr bytes.Buffer
			args := []string{"list", tc.selector, "--check", "--format", "json"}
			code := run(context.Background(), args, nil, &stdout, &stderr, transport, listCheckClock)
			var result listing.Result
			err := json.Unmarshal(stdout.Bytes(), &result)
			if code != 0 || err != nil || stderr.Len() != 0 || len(result.Packages) != 1 ||
				result.Packages[0].Status != "pass" || result.Packages[0].Package != tc.name ||
				!reflect.DeepEqual(paths, []string{base + "/versions/" + tc.version, "/v1/query", base}) {
				t.Fatalf("exit=%d stdout=%s stderr=%s paths=%v JSON error=%v", code, &stdout, &stderr, paths, err)
			}
		})
	}
}

func TestCheckedPubListUsesHostedProviderForEligibleRows(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("PATH", "")
	writeListFixture(t, dir, "pubspec.yaml", `name: test_project
dependencies:
  example: 1.2.3
  local:
    path: ../not-read
dev_dependencies:
  flutter_test:
    sdk: flutter
`)
	for _, selector := range []string{"dart", "pub"} {
		var stdout, stderr bytes.Buffer
		var calls []string
		transport := pubTransport(t, pubDated, pubDated, "{}", &calls)
		code := run(context.Background(), []string{"list", selector, "--check", "--format", "json"}, nil,
			&stdout, &stderr, transport, pubTestClock)
		var result listing.Result
		err := json.Unmarshal(stdout.Bytes(), &result)
		if code != 1 || err != nil || stderr.Len() != 0 || result.Ecosystem != "pub" || !result.Complete ||
			!reflect.DeepEqual(listPackages(result), []string{"example", "flutter_test", "local"}) ||
			!reflect.DeepEqual(calls, []string{"pub", "osv"}) {
			t.Fatalf("selector=%s exit=%d out=%s err=%s calls=%v JSON error=%v", selector, code, &stdout, &stderr, calls, err)
		}
		if row := result.Packages[0]; row.Status != "pass" || row.Version == nil || *row.Version != "1.2.3" {
			t.Fatalf("hosted check failed: %+v", row)
		}
		for _, row := range result.Packages[1:] {
			if row.Status != "review" || !reflect.DeepEqual(row.Reasons, []string{"UNSUPPORTED_SOURCE"}) ||
				row.Version != nil || row.NativeScope == nil {
				t.Fatalf("unsupported source row was not retained: %+v", row)
			}
		}
		if strings.Contains(stdout.String(), "../not-read") {
			t.Fatal("output disclosed private source details")
		}
	}
}
