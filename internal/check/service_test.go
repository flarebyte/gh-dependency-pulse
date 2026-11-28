package check

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flarebyte/gh-dependency-pulse/internal/provider"
)

type fixture struct {
	defaultRelease string
	defaultErr     error
	release        provider.Release
	releaseErr     error
	page           func(int, string) (provider.AdvisoryPage, error)
	calls          []string
}

func (f *fixture) DefaultVersion(context.Context, provider.Identity) (string, error) {
	f.calls = append(f.calls, "default")
	return f.defaultRelease, f.defaultErr
}

func (f *fixture) ExactRelease(_ context.Context, _ provider.Identity, version string) (provider.Release, error) {
	f.calls = append(f.calls, "release "+version)
	return f.release, f.releaseErr
}

func (f *fixture) AdvisoryPage(_ context.Context, _ provider.Identity, version, token string) (provider.AdvisoryPage, error) {
	f.calls = append(f.calls, "osv "+version+" "+token)
	if f.page != nil {
		return f.page(len(f.calls)-2, token)
	}
	return provider.AdvisoryPage{}, nil
}

func runFixture(t *testing.T, f *fixture, version string, age int, latest bool) Result {
	t.Helper()
	service := Service{
		Metadata: f, Advisories: f,
		Now: func() time.Time { return time.Date(2025, 11, 15, 12, 0, 0, 0, time.UTC) },
	}
	return service.Run(t.Context(), Request{
		Identity: provider.Identity{Ecosystem: "npm", Name: "sample"},
		Version:  version, MinimumAgeDays: age, IncludeLatest: latest,
		ValidVersion: func(version string) bool { return version == "1.2.3" },
	})
}

func TestVersionResolution(t *testing.T) {
	tests := []struct {
		name           string
		explicit       string
		defaultRelease string
		defaultErr     error
		releaseErr     error
		version        string
		latest         string
		reason         string
		calls          []string
	}{
		{"default", "", "1.2.3", nil, nil, "1.2.3", "1.2.3", "", []string{"default", "release 1.2.3", "osv 1.2.3 "}},
		{"no default", "", "", nil, nil, "", "", "DEFAULT_UNAVAILABLE", []string{"default"}},
		{"unknown package", "", "", provider.ErrNotFound, nil, "", "", "DEFAULT_UNAVAILABLE", []string{"default"}},
		{"metadata unavailable", "", "", provider.ErrRequest, nil, "", "", "METADATA_UNAVAILABLE", []string{"default"}},
		{"unsafe default", "", "latest", nil, nil, "", "", "METADATA_UNAVAILABLE", []string{"default"}},
		{"optional latest fails", "1.2.3", "", provider.ErrRequest, nil, "1.2.3", "", "", []string{"release 1.2.3", "osv 1.2.3 ", "default"}},
		{"exact absent", "1.2.3", "1.2.3", nil, provider.ErrNotFound, "1.2.3", "1.2.3", "VERSION_UNAVAILABLE", []string{"release 1.2.3", "osv 1.2.3 ", "default"}},
		{"exact invalid", "1.2.3", "1.2.3", nil, provider.ErrInvalid, "1.2.3", "1.2.3", "METADATA_UNAVAILABLE", []string{"release 1.2.3", "osv 1.2.3 ", "default"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fixture{defaultRelease: tt.defaultRelease, defaultErr: tt.defaultErr, releaseErr: tt.releaseErr}
			got := runFixture(t, f, tt.explicit, 0, true)
			equal := func(p *string, want string) bool {
				if want == "" {
					return p == nil
				}
				return p != nil && *p == want
			}
			status, reasons := "pass", []string{}
			if tt.reason != "" {
				status, reasons = "review", []string{tt.reason}
			}
			if !equal(got.Version, tt.version) || !equal(got.LatestVersion, tt.latest) ||
				got.Status != status || !slices.Equal(got.Reasons, reasons) || !slices.Equal(f.calls, tt.calls) {
				t.Fatalf("result=%+v calls=%q", got, f.calls)
			}
		})
	}
}

func TestAgePolicy(t *testing.T) {
	exact := time.Date(2025, 11, 1, 12, 0, 0, 0, time.UTC)
	young := exact.Add(time.Nanosecond)
	future := exact.AddDate(0, 1, 0)
	ancient := exact.AddDate(-500, 0, 0)
	tests := []struct {
		name      string
		published *time.Time
		minAge    int
		wantAge   int64 // -1 denotes missing age.
		reason    string
	}{
		{"boundary", &exact, 14, 14, ""},
		{"a nanosecond shy", &young, 14, 13, "RELEASE_TOO_YOUNG"},
		{"absent", nil, 14, -1, "AGE_UNKNOWN"},
		{"future", &future, 14, -1, "PUBLICATION_IN_FUTURE"},
		{"age off with missing date", nil, 0, -1, ""},
		{"age off with future date", &future, 0, -1, ""},
		{"age off with known date", &young, 0, 13, ""},
		{"age beyond time.Duration", &ancient, 14, (exact.Unix()-ancient.Unix())/86400 + 14, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fixture{release: provider.Release{PublishedAt: tt.published}}
			got := runFixture(t, f, "1.2.3", tt.minAge, false)
			status, reasons := "pass", []string{}
			if tt.reason != "" {
				status, reasons = "review", []string{tt.reason}
			}
			age := int64(-1)
			if got.AgeDays != nil {
				age = *got.AgeDays
			}
			if got.Status != status || !slices.Equal(got.Reasons, reasons) || age != tt.wantAge {
				t.Fatalf("result=%+v age=%d", got, age)
			}
		})
	}
}

func TestPartialAdvisoriesPreserveFindings(t *testing.T) {
	f := &fixture{release: provider.Release{Deprecated: true, Retracted: true}, releaseErr: provider.ErrInvalid}
	f.page = func(page int, token string) (provider.AdvisoryPage, error) {
		switch page {
		case 0:
			if token != "" {
				t.Fatalf("first token=%q", token)
			}
			return provider.AdvisoryPage{Next: "cursor"}, nil
		case 1:
			if token != "cursor" {
				t.Fatalf("second token=%q", token)
			}
			return provider.AdvisoryPage{
				Records: []provider.AdvisoryRecord{
					{ID: "ADVISORY-Z", Title: "Unsafe\x1b[1m"},
					{ID: "ADVISORY-Z", Title: "Safe summary"},
					{ID: "ADVISORY-Z", Title: "Another summary"},
					{ID: "ADVISORY-A\n", Title: strings.Repeat("x", maxTitleRunes+1)},
					{ID: "ADVISORY-W", Withdrawn: true},
				},
				Next: "last",
			}, provider.ErrInvalid
		case 2:
			return provider.AdvisoryPage{}, provider.ErrRequest
		default:
			t.Fatalf("unexpected page %d", page)
			return provider.AdvisoryPage{}, nil
		}
	}
	got := runFixture(t, f, "1.2.3", 14, false)
	wantReasons := []string{"ADVISORIES_INCOMPLETE", "ADVISORY_FOUND", "METADATA_UNAVAILABLE", "RELEASE_DEPRECATED", "RELEASE_RETRACTED"}
	if got.Status != "fail" || !slices.Equal(got.Reasons, wantReasons) ||
		!slices.Equal(got.AdvisoryIDs, []string{`ADVISORY-A\n`, "ADVISORY-Z"}) || len(got.Advisories) != 2 ||
		got.Advisories[0].Title != nil || got.Advisories[1].Title == nil || *got.Advisories[1].Title != "Another summary" {
		t.Fatalf("result=%+v", got)
	}
}

func TestAdvisoryTokenLimits(t *testing.T) {
	tests := []struct {
		name         string
		lastPage     int
		repeatToken  bool
		wantStatus   string
		wantRequests int
	}{
		{"complete on tenth", 9, false, "pass", 10},
		{"unfinished tenth", 10, false, "review", 10},
		{"repeated token", 10, true, "review", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fixture{page: func(page int, token string) (provider.AdvisoryPage, error) {
				if page == tt.lastPage {
					return provider.AdvisoryPage{}, nil
				}
				if tt.repeatToken && page > 0 {
					return provider.AdvisoryPage{Next: token}, nil
				}
				return provider.AdvisoryPage{Next: strconv.Itoa(page)}, nil
			}}
			got := runFixture(t, f, "1.2.3", 0, false)
			if got.Status != tt.wantStatus || len(f.calls) != tt.wantRequests+1 {
				t.Fatalf("result=%+v calls=%v", got, f.calls)
			}
		})
	}
}

func TestUnsafeAdvisoryText(t *testing.T) {
	f := &fixture{page: func(_ int, _ string) (provider.AdvisoryPage, error) {
		return provider.AdvisoryPage{Records: []provider.AdvisoryRecord{
			{ID: "https://account:password@host.invalid/issue"},
			{ID: "GHSA-one\x1b[31m", Title: "Details at https://account:password@host.invalid"},
			{ID: "GHSA-two", Title: "Details at https://host.invalid/?api_key=secret"},
			{ID: "GHSA-three", Title: "Details at https://host.invalid/#token=secret"},
			{ID: "GHSA-four", Title: "[Details](https://host.invalid/issue)"},
			{ID: "GHSA-five", Title: "See https://host%broken/issue"},
			{ID: strings.Repeat("A", maxIDRunes+1)},
		}}, nil
	}}
	got := runFixture(t, f, "1.2.3", 0, false)
	if got.Status != "fail" || !slices.Equal(got.Reasons, []string{"ADVISORIES_INCOMPLETE", "ADVISORY_FOUND"}) ||
		len(got.Advisories) != 6 || len([]rune(got.Advisories[0].ID)) != maxIDRunes+1 {
		t.Fatalf("result=%+v", got)
	}
	for _, item := range got.Advisories {
		if item.ID == "GHSA-four" && item.Title != nil && *item.Title == "[Details](https://host.invalid/issue)" {
			continue
		}
		if item.Title != nil || strings.ContainsAny(item.ID, "\x1b@") || strings.Contains(item.ID, "password") {
			t.Fatalf("unsafe advisory: %+v", item)
		}
	}
	if !slices.Contains(got.AdvisoryIDs, `GHSA-one\x1b\u{5b}31m`) {
		t.Fatal("escaped ID is missing")
	}
}
