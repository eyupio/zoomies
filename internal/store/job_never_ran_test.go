package store

import (
	"context"
	"testing"
	"time"
)

// GitHub stamps started_at on a job cancelled in the queue with the time it was
// queued, so the stamps alone say it waited for nothing and ran for as long as it
// waited: the fleet's slowness, told as the workflow's.
func TestAJobCancelledInTheQueueWaitedAndNeverRan(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	at := func(m int) *time.Time { v := versionsEpoch.Add(time.Duration(m) * time.Minute); return &v }

	n := 0
	ended := func(run int64, name, conclusion, runner string, queued, started, finished int) *Job {
		t.Helper()
		n++
		got, _, err := s.ApplyJob(ctx, &Job{GitHubJobID: int64(4000 + n), GitHubRunID: run, Repo: "acme/widgets", Workflow: "ci",
			JobName: name, Labels: StringSlice{"self-hosted"}, State: JobCompleted, Conclusion: conclusion, RunnerName: runner,
			QueuedAt: *at(queued), StartedAt: at(started), CompletedAt: at(finished), Matched: true, PoolID: "pool_a"})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	never := ended(1, "never", "cancelled", "", 0, 0, 9)
	short := ended(2, "short", "cancelled", "r", 0, 1, 4)
	long := ended(3, "long", "success", "r", 0, 2, 7)
	// Beside a job that ran, one that never did is not the run's first start.
	ended(4, "never", "cancelled", "", 0, 0, 6)
	ended(4, "ran", "cancelled", "r", 0, 4, 6)

	for _, tc := range []struct {
		job       *Job
		wait, ran time.Duration
	}{
		{never, 9 * time.Minute, 0},
		{short, time.Minute, 3 * time.Minute},
		{long, 2 * time.Minute, 5 * time.Minute},
		// Without the start GitHub gives most of them, it still waited.
		{&Job{Conclusion: "cancelled", QueuedAt: *at(0), CompletedAt: at(9)}, 9 * time.Minute, 0},
		// One GitHub never spoke of again is retired without a start, and its run says it waited.
		{&Job{Conclusion: "stale", QueuedAt: *at(0), CompletedAt: at(9)}, 9 * time.Minute, 0},
		{&Job{Conclusion: "stale", RunnerName: "r", QueuedAt: *at(0), CompletedAt: at(9)}, 0, 0},
		// The host stamp alone says a runner took it.
		{&Job{Conclusion: "cancelled", HostID: "host_1", QueuedAt: *at(0), StartedAt: at(1), CompletedAt: at(9)}, time.Minute, 8 * time.Minute},
	} {
		if tc.job.QueueWait() != tc.wait || tc.job.Duration() != tc.ran {
			t.Errorf("%s %q: waited %s and ran %s, want %s and %s", tc.job.Conclusion, tc.job.JobName,
				tc.job.QueueWait(), tc.job.Duration(), tc.wait, tc.ran)
		}
	}

	// The lists sort on the figures they show.
	first := func(sort string) (string, *WorkflowRun) {
		t.Helper()
		f := JobFilter{RunIDs: []int64{1, 2, 3}}
		jobs, _, err := s.ListJobs(ctx, f, Page{Limit: 5, Sort: sort, Desc: true})
		if err != nil {
			t.Fatal(err)
		}
		runs, _, err := s.ListWorkflowRuns(ctx, f, Page{Limit: 5, Sort: sort, Desc: true})
		if err != nil {
			t.Fatal(err)
		}
		return jobs[0].ID, runs[0]
	}
	if job, run := first("queue_wait"); job != never.ID || run.GitHubRunID != 1 || run.QueueWait() != 9*time.Minute || run.Duration() != 0 {
		t.Errorf("longest wait is job %s and run %d (waited %s, ran %s), want %s and run 1 (9m, 0)",
			job, run.GitHubRunID, run.QueueWait(), run.Duration(), never.ID)
	}
	if job, run := first("duration"); job != long.ID || run.GitHubRunID != 3 {
		t.Errorf("longest duration is job %s and run %d, want %s and run 3", job, run.GitHubRunID, long.ID)
	}

	// The sorts read the same test in SQL.
	stale, _, err := s.ApplyJob(ctx, &Job{GitHubJobID: 5000, GitHubRunID: 5, Repo: "acme/widgets", JobName: "stale",
		State: JobCompleted, Conclusion: "stale", QueuedAt: *at(0), CompletedAt: at(60)})
	if err != nil {
		t.Fatal(err)
	}
	for sort, want := range map[string]string{"queue_wait": stale.ID, "duration": long.ID} {
		jobs, _, err := s.ListJobs(ctx, JobFilter{RunIDs: []int64{1, 2, 3, 5}}, Page{Limit: 1, Sort: sort, Desc: true})
		if err != nil {
			t.Fatal(err)
		}
		if jobs[0].ID != want {
			t.Errorf("the longest %s is %s, want %s", sort, jobs[0].JobName, want)
		}
	}

	runs, _, err := s.ListWorkflowRuns(ctx, JobFilter{RunIDs: []int64{4}}, Page{})
	if err != nil {
		t.Fatal(err)
	}
	if r := runs[0]; r.QueueWait() != 4*time.Minute || r.Duration() != 2*time.Minute {
		t.Errorf("the mixed run waited %s and took %s, want 4m and 2m", r.QueueWait(), r.Duration())
	}
}

// GitHub, not the fleet, held a job for its deployment review. One refused or
// cancelled there never reached the queue, so the review is not queue wait.
func TestAJobThatEndsInsideItsReviewWaitedForNoRunner(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	held, ended := versionsEpoch, versionsEpoch.Add(72*time.Hour)
	for i, tc := range []struct {
		conclusion string
		started    *time.Time
	}{{"cancelled", nil}, {"cancelled", &held}, {"failure", nil}, {"failure", &held}} {
		id := int64(6000 + i)
		job := func(state JobState, conclusion string, started, completed *time.Time) *Job {
			t.Helper()
			got, _, err := s.ApplyJob(ctx, &Job{GitHubJobID: id, GitHubRunID: id, Repo: "acme/widgets", Workflow: "release", JobName: "deploy",
				Labels: StringSlice{"self-hosted"}, State: state, Conclusion: conclusion, QueuedAt: held, StartedAt: started, CompletedAt: completed})
			if err != nil {
				t.Fatal(err)
			}
			return got
		}
		job(JobWaiting, "", nil, nil)
		job(JobCompleted, tc.conclusion, tc.started, &ended)
		// A redelivery must not put the review back.
		got := job(JobCompleted, tc.conclusion, tc.started, &ended)
		runs, _, err := s.ListWorkflowRuns(ctx, JobFilter{RunIDs: []int64{id}}, Page{})
		if err != nil {
			t.Fatal(err)
		}
		if got.QueueWait() != 0 || runs[0].QueueWait() != 0 {
			t.Errorf("%s, start %v: the job waited %s and its run %s, want nothing", tc.conclusion, tc.started, got.QueueWait(), runs[0].QueueWait())
		}
	}
}
