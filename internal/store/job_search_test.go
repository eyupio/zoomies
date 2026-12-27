package store

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"
)

// Somebody looking for one job has whatever GitHub or a colleague gave them: a
// branch, the "#1009" on the run's page, or an ID copied from a drawer. A search
// that read only names answered "no jobs" to all three about jobs it was holding.
func TestAJobIsFoundByItsBranchItsRunNumberAndItsIDs(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	put := func(ghID, runID, runNumber int64, branch string) string {
		t.Helper()
		j := &Job{GitHubJobID: ghID, GitHubRunID: runID, RunNumber: runNumber, Repo: "acme/widgets", Workflow: "CI",
			JobName: "build", HeadBranch: branch, Labels: StringSlice{"self-hosted"}, Matched: true,
			State: JobQueued, QueuedAt: now.Add(-time.Duration(ghID) * time.Second)}
		out, err := s.UpsertJob(ctx, j)
		if err != nil {
			t.Fatalf("UpsertJob: %v", err)
		}
		return out.ID
	}
	login := put(8001, 70001, 1009, "fix/login")
	main := put(8002, 70002, 10, "main")

	for _, tc := range []struct {
		name, q string
		want    []string
	}{
		{"part of a branch", "login", []string{login}},
		{"the run number", "1009", []string{login}},
		{"the run number as GitHub writes it", "#1009", []string{login}},
		{"a run number is whole, so 10 is not 1009", "10", []string{main}},
		{"GitHub's job ID", "8002", []string{main}},
		{"GitHub's run ID", "70001", []string{login}},
		{"the ID the drawer copies", " " + main + " ", []string{main}},
		{"a number nothing has", "4242", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			jobs, total, err := s.ListJobs(ctx, JobFilter{Search: tc.q}, Page{})
			if err != nil {
				t.Fatalf("ListJobs: %v", err)
			}
			var got []string
			for _, j := range jobs {
				got = append(got, j.ID)
			}
			if !slices.Equal(got, tc.want) || total != len(tc.want) {
				t.Errorf("search %q found %v (total %d), want %v", tc.q, got, total, tc.want)
			}
		})
	}
}

// The branch menu is for the branches somebody is working on. In alphabetical
// order a fleet with more branches than the menu holds would offer the same old
// ones for ever and never the one pushed this morning.
func TestTheBranchMenuOffersTheNewestBranchesFirst(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	for i, branch := range []string{"aardvark", "", "main", "zebra", "main"} {
		if _, err := s.UpsertJob(ctx, &Job{GitHubJobID: int64(i + 1), GitHubRunID: int64(i + 1), Repo: "acme/widgets",
			JobName: fmt.Sprintf("job %d", i), HeadBranch: branch, State: JobQueued,
			QueuedAt: now.Add(time.Duration(i) * time.Minute)}); err != nil {
			t.Fatalf("UpsertJob: %v", err)
		}
	}
	got, err := s.RecentJobBranches(ctx, 2)
	if err != nil {
		t.Fatalf("RecentJobBranches: %v", err)
	}
	if want := []string{"main", "zebra"}; !slices.Equal(got, want) {
		t.Errorf("branches = %v, want %v", got, want)
	}
}
