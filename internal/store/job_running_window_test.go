package store

import (
	"context"
	"slices"
	"testing"
	"time"
)

// A point on a host's capacity chart covers a span, and the list behind it has to
// hold every job that ran at some point in it: one that began before the span and
// ended after it was as much of the load as one that fits inside.
func TestRunningWindowKeepsTheJobsThatRanAtSomePointInIt(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	at := func(m int) time.Time { return versionsEpoch.Add(time.Duration(m) * time.Minute) }

	n := 0
	// ran records a job queued at the epoch, started and finished at the given
	// minutes; a negative minute is an instant it has not reached.
	ran := func(host, runner string, started, finished int) *Job {
		t.Helper()
		n++
		j := &Job{GitHubJobID: int64(3000 + n), GitHubRunID: int64(n), Repo: "acme/widgets", Workflow: "ci", JobName: "build",
			Labels: StringSlice{"self-hosted"}, State: JobQueued, QueuedAt: at(0), Matched: true, PoolID: "pool_a", RunnerName: runner}
		if started >= 0 {
			v := at(started)
			j.State, j.StartedAt = JobInProgress, &v
		}
		if finished >= 0 {
			v := at(finished)
			j.State, j.Conclusion, j.CompletedAt = JobCompleted, "success", &v
		}
		got, _, err := s.ApplyJob(ctx, j)
		if err != nil {
			t.Fatal(err)
		}
		if host != "" {
			if got, err = s.StampJobVersions(ctx, got.ID, JobVersions{HostID: host}); err != nil {
				t.Fatal(err)
			}
		}
		return got
	}

	across := ran("host_1", "r", 5, 30)
	inside := ran("host_1", "r", 12, 13)
	endedAtStart := ran("host_1", "r", 5, 10)
	still := ran("host_1", "r", 15, -1)
	elsewhere := ran("host_2", "r", 12, 13)
	// A job stamped with a host ran there, whether or not its runner was named.
	unnamed := ran("host_1", "", 12, 13)
	ran("host_1", "r", 2, 9)   // over before the window
	ran("host_1", "r", 20, 25) // started as the window closed, which is not in it
	ran("host_1", "r", 40, -1) // running now, and not then
	ran("", "", -1, -1)        // waiting: never started
	// Cancelled while it waited. GitHub stamps started_at on one all the same, with
	// the time it was queued, so only the missing runner and host say that it never ran.
	ran("", "", 0, 15)

	from, to := at(10), at(20)
	list := func(f JobFilter) []string {
		t.Helper()
		got, total, err := s.ListJobs(ctx, f, Page{Limit: 20})
		if err != nil {
			t.Fatal(err)
		}
		if total != len(got) {
			t.Errorf("the count says %d jobs and the list holds %d", total, len(got))
		}
		out := ids(got)
		slices.Sort(out)
		return out
	}
	sorted := func(jobs ...*Job) []string {
		out := ids(jobs)
		slices.Sort(out)
		return out
	}

	window := JobFilter{RunningSince: &from, RunningUntil: &to}
	if got, want := list(window), sorted(across, inside, endedAtStart, still, elsewhere, unnamed); !slices.Equal(got, want) {
		t.Errorf("running in [10, 20) = %v, want %v", got, want)
	}
	// The host is a stamp on the job, so it finds jobs whose runner record is gone:
	// no runner was ever recorded here.
	window.HostIDs = []string{"host_1"}
	if got, want := list(window), sorted(across, inside, endedAtStart, still, unnamed); !slices.Equal(got, want) {
		t.Errorf("running on host_1 in [10, 20) = %v, want %v", got, want)
	}
	// Each bound alone still leaves out the jobs that never ran.
	if got := list(JobFilter{RunningSince: &from}); len(got) != 8 {
		t.Errorf("running at or after 10 = %d jobs, want 8", len(got))
	}
	if got := list(JobFilter{RunningUntil: &to}); len(got) != 7 {
		t.Errorf("running before 20 = %d jobs, want 7", len(got))
	}

	// Each job is a run of its own here, so the Workflows page's list and count
	// answer the same question of the same jobs.
	runs, total, err := s.ListWorkflowRuns(ctx, window, Page{Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if total != 5 || len(runs) != 5 {
		t.Errorf("runs with a job running on host_1 in [10, 20) = %d of %d, want 5", len(runs), total)
	}
}
