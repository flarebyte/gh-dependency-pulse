package check

import (
	"time"

	"github.com/flarebyte/gh-dependency-pulse/internal/evidence"
)

func (r *Result) review(reason string) {
	r.Reasons = append(r.Reasons, reason)
	if r.Status == "pass" {
		r.Status = "review"
	}
}

func (r *Result) fail(reason string) {
	r.Reasons = append(r.Reasons, reason)
	r.Status = "fail"
}

func (r *Result) applyReleaseStatus(release evidence.Release) {
	if release.Deprecated {
		r.fail("RELEASE_DEPRECATED")
	}
	if release.Retracted {
		r.fail("RELEASE_RETRACTED")
	}
}

func (r *Result) applyAge(publishedAt *time.Time, now time.Time, minimumAge int) {
	switch {
	case publishedAt == nil:
		if minimumAge > 0 {
			r.review("AGE_UNKNOWN")
		}
	case publishedAt.After(now):
		if minimumAge > 0 {
			r.review("PUBLICATION_IN_FUTURE")
		}
	default:
		const secondsPerDay = 86400
		// Unix seconds avoid the approximately 290-year limit of time.Duration.
		seconds := now.Unix() - publishedAt.Unix()
		if now.Nanosecond() < publishedAt.Nanosecond() {
			seconds--
		}
		days := seconds / secondsPerDay
		r.AgeDays = &days
		if days < int64(minimumAge) {
			r.review("RELEASE_TOO_YOUNG")
		}
	}
}
