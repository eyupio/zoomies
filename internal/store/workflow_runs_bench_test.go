package store

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// BenchmarkListWorkflowRuns is the Workflows page: a page of runs and the count
// of every run the page's filters match, for each view, sent as the page sends
// it. Running is the page's default, so it is the one an operator waits for
// every time they open it; All names every state rather than none.
//
// The history is the Jobs page's, in which every job is a run of its own (the
// repository moves with each job and the run number with every third), so each
// view's expected count is the jobs page's figure for it. That is checked before
// anything is timed, so that a view that matched nothing is not timed under the
// name of the one that did not.
func BenchmarkListWorkflowRuns(b *testing.B) {
	ctx := context.Background()
	for _, n := range []int{2000, 10000, 40000} {
		b.Run(fmt.Sprintf("jobs=%d", n), func(b *testing.B) {
			now := time.Now().Truncate(time.Millisecond)
			s := newTestStoreAt(b, func() time.Time { return now })
			written, want := pageHistory(b, s, now, n)
			runs := map[string]bool{}
			for _, j := range written {
				key := fmt.Sprintf("%s#%d", j.Repo, j.GitHubRunID)
				if runs[key] {
					b.Fatalf("run %s has more than one job; the expected counts assume one each", key)
				}
				runs[key] = true
			}
			notCancelling := false
			views := []struct {
				name   string
				filter JobFilter
				total  int
			}{
				{"running", JobFilter{ManagedOnly: true, States: []JobState{JobInProgress}, Cancelling: &notCancelling}, want.running},
				{"queued", JobFilter{ManagedOnly: true, States: []JobState{JobQueued}, Cancelling: &notCancelling}, want.queued},
				{"failed", JobFilter{ManagedOnly: true, FailedOnly: true}, want.failed},
				{"finished", JobFilter{ManagedOnly: true, States: []JobState{JobCompleted}}, want.finished},
				{"all", JobFilter{ManagedOnly: true, States: []JobState{JobWaiting, JobQueued, JobInProgress, JobCompleted}}, want.all},
			}
			page := Page{Limit: 50, Desc: true}
			for _, v := range views {
				b.Run("view="+v.name, func(b *testing.B) {
					got, total, err := s.ListWorkflowRuns(ctx, v.filter, page)
					if err != nil {
						b.Fatalf("ListWorkflowRuns: %v", err)
					}
					if total != v.total || len(got) != min(v.total, page.Limit) {
						b.Fatalf("the %s view found %d runs and returned %d; the history holds %d for it", v.name, total, len(got), v.total)
					}
					b.ReportAllocs()
					for b.Loop() {
						if _, _, err := s.ListWorkflowRuns(ctx, v.filter, page); err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		})
	}
}
