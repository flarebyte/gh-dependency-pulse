package listing

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/flarebyte/gh-dependency-pulse/internal/check"
)

const (
	MaxCheckedRows    = 50
	maxCheckWorkers   = 5
	workerCheckBudget = 10 * time.Second
	batchPerRowBudget = 5 * time.Second
)

var errBatchTimeout = errors.New("Dependency checks exceeded the listing deadline.")

type releaseKey struct {
	name, version string
}

type releaseJob struct {
	row     Row
	rows    []int
	outcome *RowCheck
}

// Enrich evaluates each distinct eligible release and keeps every original row.
func Enrich(ctx context.Context, result *Result, run func(context.Context, Row) check.Result) bool {
	return enrich(ctx, result, run, workerCheckBudget, batchPerRowBudget)
}

func enrich(ctx context.Context, result *Result, run func(context.Context, Row) check.Result, workerBudget, perRowBudget time.Duration) bool {
	if len(result.Packages) == 0 {
		return true
	}
	ctx, cancel := context.WithTimeoutCause(ctx, perRowBudget*time.Duration(len(result.Packages)), errBatchTimeout)
	defer cancel()

	jobs := batchJobs(result)
	var next atomic.Int64
	var workers sync.WaitGroup
	for range min(maxCheckWorkers, len(jobs)) {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for ctx.Err() == nil {
				index := int(next.Add(1) - 1)
				if index >= len(jobs) || ctx.Err() != nil {
					return
				}
				job := &jobs[index]
				jobCtx, stop := context.WithTimeout(ctx, workerBudget)
				outcome := run(jobCtx, job.row)
				stop()
				job.outcome = rowOutcome(outcome)
			}
		}()
	}
	workers.Wait()
	for _, job := range jobs {
		outcome := job.outcome
		if outcome == nil {
			outcome = unchecked("METADATA_UNAVAILABLE")
		}
		for _, index := range job.rows {
			result.Packages[index].RowCheck = outcome
		}
	}
	if context.Cause(ctx) == errBatchTimeout {
		result.Warnings = append(result.Warnings, errBatchTimeout.Error())
	}
	for _, row := range result.Packages {
		if row.RowCheck.Status != "pass" {
			return false
		}
	}
	return true
}

func batchJobs(result *Result) []releaseJob {
	byRelease := make(map[releaseKey]int)
	var jobs []releaseJob
	for index := range result.Packages {
		row := &result.Packages[index]
		if row.UnsupportedSource {
			row.RowCheck = unchecked("UNSUPPORTED_SOURCE")
			continue
		}
		if !row.Eligible || value(row.Version) == "" {
			row.RowCheck = unchecked("EXACT_VERSION_UNKNOWN")
			continue
		}
		key := releaseKey{row.Package, *row.Version}
		job, exists := byRelease[key]
		if !exists {
			job = len(jobs)
			byRelease[key] = job
			jobs = append(jobs, releaseJob{row: *row})
		}
		jobs[job].rows = append(jobs[job].rows, index)
	}
	return jobs
}

func unchecked(reason string) *RowCheck {
	return &RowCheck{Status: "review", Reasons: []string{reason}, Advisories: []check.Advisory{}}
}

func rowOutcome(result check.Result) *RowCheck {
	reasons, advisories := result.Reasons, result.Advisories
	if reasons == nil {
		reasons = []string{}
	}
	if advisories == nil {
		advisories = []check.Advisory{}
	}
	return &RowCheck{
		Status: result.Status, Reasons: reasons, AgeDays: result.AgeDays,
		LatestVersion: result.LatestVersion, Advisories: advisories,
	}
}
