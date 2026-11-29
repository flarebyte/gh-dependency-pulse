package listing

import (
	"context"
	"fmt"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/flarebyte/gh-dependency-pulse/internal/check"
)

func TestEnrichKeepsRowsAndChecksDistinctReleases(t *testing.T) {
	result := Result{Packages: []Row{
		{Package: "a", Version: text("1.0.0"), Scope: "prod", Eligible: true},
		{Package: "a", Version: text("1.0.0"), Scope: "dev", Eligible: true},
		{Package: "a", Version: text("2.0.0"), Scope: "dev", Eligible: true},
		{Package: "a", Scope: "peer"},
		{Package: "b", Version: text("1.0.0"), UnsupportedSource: true},
	}}
	calls := make(chan string, len(result.Packages))
	age := int64(21)
	title := "Example advisory"
	allPass := Enrich(t.Context(), &result, func(_ context.Context, row Row) check.Result {
		calls <- *row.Version
		if *row.Version == "2.0.0" {
			return check.Result{
				Status: "fail", Reasons: []string{"ADVISORY_FOUND"}, AgeDays: &age, LatestVersion: text("3.0.0"),
				Advisories: []check.Advisory{{ID: "TEST-1", Title: &title}},
			}
		}
		return check.Result{Status: "pass"}
	})
	close(calls)
	counts := map[string]int{}
	for version := range calls {
		counts[version]++
	}
	if allPass || !reflect.DeepEqual(counts, map[string]int{"1.0.0": 1, "2.0.0": 1}) {
		t.Fatalf("all pass = %t, calls = %v", allPass, counts)
	}
	want := []struct{ status, reason string }{
		{"pass", ""}, {"pass", ""}, {"fail", "ADVISORY_FOUND"},
		{"review", "EXACT_VERSION_UNKNOWN"}, {"review", "UNSUPPORTED_SOURCE"},
	}
	for i, row := range result.Packages {
		var reasons []string
		if want[i].reason != "" {
			reasons = []string{want[i].reason}
		}
		if row.Status != want[i].status || !reflect.DeepEqual(row.Reasons, append([]string{}, reasons...)) || row.Advisories == nil {
			t.Fatalf("row %d = %+v", i, row.RowCheck)
		}
	}
	failed := result.Packages[2]
	if *failed.AgeDays != age || *failed.LatestVersion != "3.0.0" || *failed.Advisories[0].Title != title {
		t.Fatalf("missing check evidence: %+v", failed.RowCheck)
	}
	if result.Packages[0].Scope != "prod" || result.Packages[1].Scope != "dev" {
		t.Fatal("distinct dependency scopes were lost")
	}
}

func TestEnrichLimitsConcurrentWorkers(t *testing.T) {
	result := batchFixture(12)
	started := make(chan struct{}, len(result.Packages))
	unblock := make(chan struct{})
	var active, maximum atomic.Int32
	done := make(chan bool, 1)
	go func() {
		done <- Enrich(t.Context(), &result, func(ctx context.Context, _ Row) check.Result {
			count := active.Add(1)
			defer active.Add(-1)
			for old := maximum.Load(); count > old && !maximum.CompareAndSwap(old, count); old = maximum.Load() {
			}
			started <- struct{}{}
			select {
			case <-unblock:
			case <-ctx.Done():
			}
			return check.Result{Status: "pass"}
		})
	}()
	for range 5 {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			close(unblock)
			t.Fatal("did not reach five in-flight workers")
		}
	}
	close(unblock)
	if allPass := <-done; !allPass || maximum.Load() != 5 || len(started) != 7 {
		t.Fatalf("all pass = %t, max workers = %d, remaining starts = %d", allPass, maximum.Load(), len(started))
	}
}

func TestEnrichBatchTimeoutKeepsStartedAndQueuedResults(t *testing.T) {
	result := batchFixture(12)
	var calls atomic.Int32
	enrich(t.Context(), &result, func(ctx context.Context, row Row) check.Result {
		calls.Add(1)
		if row.Package == "dep0" {
			return check.Result{Status: "fail", Reasons: []string{"RELEASE_DEPRECATED"}}
		}
		<-ctx.Done()
		return check.Result{Status: "review", Reasons: []string{"ADVISORIES_INCOMPLETE"}}
	}, time.Second, 20*time.Millisecond)
	if len(result.Warnings) != 1 || calls.Load() != 6 {
		t.Fatalf("calls = %d, warnings = %v", calls.Load(), result.Warnings)
	}
	for i, row := range result.Packages {
		status, reason := "review", "METADATA_UNAVAILABLE"
		switch {
		case i == 0:
			status, reason = "fail", "RELEASE_DEPRECATED"
		case i < 6:
			reason = "ADVISORIES_INCOMPLETE"
		}
		if row.Status != status || !reflect.DeepEqual(row.Reasons, []string{reason}) {
			t.Fatalf("row %d = %+v", i, row.RowCheck)
		}
	}
}

func TestEnrichWorkerTimeoutAndCancellation(t *testing.T) {
	result := batchFixture(2)
	var workerDeadlines atomic.Int32
	enrich(t.Context(), &result, func(ctx context.Context, _ Row) check.Result {
		<-ctx.Done()
		if ctx.Err() == context.DeadlineExceeded {
			workerDeadlines.Add(1)
		}
		return check.Result{Status: "pass"}
	}, 5*time.Millisecond, time.Second)
	if workerDeadlines.Load() != 2 || len(result.Warnings) != 0 {
		t.Fatalf("worker deadlines = %d, warnings = %v", workerDeadlines.Load(), result.Warnings)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if Enrich(ctx, &result, func(context.Context, Row) check.Result {
		t.Error("cancelled batch started a check")
		return check.Result{}
	}) {
		t.Fatal("cancelled batch had passing rows")
	}
	for _, row := range result.Packages {
		if row.Status != "review" || row.Reasons[0] != "METADATA_UNAVAILABLE" {
			t.Fatalf("cancelled row = %+v", row.RowCheck)
		}
	}
	if len(result.Warnings) != 0 {
		t.Fatalf("unexpected cancellation warning %v", result.Warnings)
	}
	if !Enrich(ctx, &Result{}, nil) {
		t.Fatal("empty listing should pass")
	}
}

func batchFixture(count int) Result {
	result := Result{Packages: make([]Row, count)}
	for i := range result.Packages {
		result.Packages[i] = Row{Package: fmt.Sprintf("dep%d", i), Version: text("1.0.0"), Eligible: true}
	}
	return result
}

func TestEnrichBatchDeadlineCountsAllRows(t *testing.T) {
	result := Result{Packages: []Row{
		{Package: "a", Version: text("1.0.0"), Eligible: true},
		{Package: "a", Version: text("1.0.0"), Eligible: true},
		{Package: "b", UnsupportedSource: true},
	}}
	start := time.Now()
	enrich(t.Context(), &result, func(ctx context.Context, _ Row) check.Result {
		deadline, ok := ctx.Deadline()
		if !ok || deadline.Before(start.Add(30*time.Second)) ||
			deadline.After(time.Now().Add(30*time.Second)) {
			t.Errorf("batch deadline should count all three rows: %v", deadline)
		}
		return check.Result{Status: "pass"}
	}, time.Minute, 10*time.Second)
}

func TestEnrichActiveCancellationPreservesKnownFailure(t *testing.T) {
	result := batchFixture(6)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{}, len(result.Packages))
	done := make(chan bool, 1)
	go func() {
		done <- Enrich(ctx, &result, func(ctx context.Context, row Row) check.Result {
			started <- struct{}{}
			<-ctx.Done()
			if row.Package == "dep0" {
				return check.Result{Status: "fail", Reasons: []string{"RELEASE_RETRACTED"}}
			}
			return check.Result{Status: "review", Reasons: []string{"ADVISORIES_INCOMPLETE"}}
		})
	}()
	for range 5 {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("five workers did not start")
		}
	}
	cancel()
	if allPass := <-done; allPass || len(started) != 0 || len(result.Warnings) != 0 {
		t.Fatalf("all pass=%t, unexpected starts=%d, warnings=%v", allPass, len(started), result.Warnings)
	}
	known := result.Packages[0]
	if known.Status != "fail" || !reflect.DeepEqual(known.Reasons, []string{"RELEASE_RETRACTED"}) {
		t.Fatalf("known failure lost: %+v", known.RowCheck)
	}
	if got := result.Packages[5]; !reflect.DeepEqual(got.Reasons, []string{"METADATA_UNAVAILABLE"}) {
		t.Fatalf("queued release = %+v", got.RowCheck)
	}
}
