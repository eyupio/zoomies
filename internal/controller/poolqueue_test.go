package controller

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/eyupio/zoomies/internal/config"
	"github.com/eyupio/zoomies/internal/store"
)

// queueFleet is a pool that keeps nothing warm and a hundred jobs of which most
// started at once: the shape the median hides. The last few waited the given time.
func queueFleet(t *testing.T, tail time.Duration, slow int) (*harness, *store.Pool) {
	t.Helper()
	h := newHarness(t)
	inst := h.installation()
	pool := h.pool(inst, "builders")
	pool.MaxRunners = 8
	if err := h.st.UpdatePool(h.ctx, pool); err != nil {
		t.Fatal(err)
	}
	h.measuredHost("box-1", 8, 16384, 4, enforcesEverything)
	for i := 0; i < 100; i++ {
		wait := 5 * time.Second
		if i < slow {
			wait = tail
		}
		queued := h.c.Now().Add(-time.Hour)
		started, done := queued.Add(wait), queued.Add(wait+3*time.Minute)
		job := &store.Job{
			GitHubJobID: int64(9000 + i), GitHubRunID: 1, Repo: "acme/widgets", Workflow: "ci", JobName: fmt.Sprintf("build-%d", i),
			Labels: store.StringSlice{"self-hosted", "linux", "x64"}, State: store.JobCompleted, Conclusion: "success",
			InstallationID: pool.InstallationID, PoolID: pool.ID, Matched: true, QueuedAt: queued, StartedAt: &started, CompletedAt: &done,
		}
		if _, err := h.st.UpsertJob(h.ctx, job); err != nil {
			t.Fatal(err)
		}
	}
	return h, pool
}

// The slowest twentieth waiting minutes while the median starts at once is the
// cold-start shape, and the cure is a runner already running: so the problem says
// it, and offers a minimum that applies as the pool's own partial update.
func TestAPoolWhoseSlowestJobsWaitMinutesIsOfferedAWarmRunner(t *testing.T) {
	h, pool := queueFleet(t, 12*time.Minute, 10)
	p := h.problemOrNil("pool.queue_wait_high")
	if p == nil || p.TargetID != pool.ID {
		t.Fatalf("problem = %+v; want one for the pool", p)
	}
	if p.Remedy == nil || p.Remedy.Kind != RemedyPoolUpdate || p.Remedy.TargetID != pool.ID {
		t.Fatalf("remedy = %+v; want a pool update", p.Remedy)
	}
	if got := string(p.Remedy.Body); got != `{"min_runners":2}` {
		t.Errorf("the request must change the minimum and nothing else, got %s", got)
	}
	if p.Remedy.Base != "" {
		t.Errorf("a request that replaces none of the pool's resources has no base to compare, or every apply is refused as out of date: %q", p.Remedy.Base)
	}
}

func TestQueueWaitIsNotRaisedWithoutATail(t *testing.T) {
	h, _ := queueFleet(t, 12*time.Minute, 2)
	if p := h.problemOrNil("pool.queue_wait_high"); p != nil {
		t.Errorf("two slow jobs in a hundred are not a pattern: %+v", p)
	}
}

// A pool that already keeps a runner warm has decided how warm it wants to be.
func TestQueueWaitIsNotRaisedForAPoolThatAlreadyKeepsARunnerWarm(t *testing.T) {
	h, pool := queueFleet(t, 12*time.Minute, 10)
	pool.MinRunners = 1
	if err := h.st.UpdatePool(h.ctx, pool); err != nil {
		t.Fatal(err)
	}
	if p := h.problemOrNil("pool.queue_wait_high"); p != nil {
		t.Errorf("advised a minimum on a pool that has one: %+v", p)
	}
}

// A pool that has every runner it may have cannot keep another one warm, so the
// advice was impossible to take and the one-click remedy changed nothing.
func TestLongWaitsBehindAPoolsMaximumAreNotBlamedOnColdRunners(t *testing.T) {
	h, pool := queueFleet(t, 12*time.Minute, 10)
	pool.MaxRunners = 2
	if err := h.st.UpdatePool(h.ctx, pool); err != nil {
		t.Fatal(err)
	}
	hosts, err := h.st.ListHosts(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Two runners at once for ten minutes of the period, long gone by the end.
	from, to := h.c.Now(), h.c.Now().Add(10*time.Minute)
	for range 2 {
		if err := h.st.CreateRunner(h.ctx, &store.Runner{PoolID: pool.ID, HostID: hosts[0].ID, Name: store.NewRunnerName(pool),
			State: store.RunnerRemoved, Ephemeral: true, StartedAt: &from, RegisteredAt: &from, FinishedAt: &to}); err != nil {
			t.Fatal(err)
		}
	}
	h.advance(30 * time.Minute)
	if err := h.st.Heartbeat(h.ctx, hosts[0].ID, h.c.Now()); err != nil {
		t.Fatal(err)
	}
	p := h.problemOrNil("pool.queue_wait_high")
	if p == nil || p.Remedy != nil {
		t.Fatalf("problem = %+v; want the wait reported with no remedy", p)
	}
	if !strings.Contains(p.Detail, "maximum of 2") || !strings.Contains(p.Fix, "raise") || strings.Contains(p.Fix, "warm") {
		t.Errorf("the advice does not name the maximum: %s / %s", p.Detail, p.Fix)
	}
}

// With the pool full, its queue long and a host standing half empty, every page
// was green and nothing said why jobs had been waiting for hours.
func TestJobsWaitingBehindAPoolsMaximumAreReportedWhileAHostHasRoom(t *testing.T) {
	h := newHarness(t)
	_, pool, host := h.fleet()
	pool.MaxRunners = 1
	if err := h.st.UpdatePool(h.ctx, pool); err != nil {
		t.Fatal(err)
	}
	h.runnerRow(pool, host, store.RunnerBusy)
	h.deliverJob(jobEvent{Action: "queued", JobID: 71, Labels: pool.Labels})
	pass := func(d time.Duration) *Problem {
		t.Helper()
		h.advance(d)
		if err := h.st.Heartbeat(h.ctx, host.ID, h.c.Now()); err != nil {
			t.Fatal(err)
		}
		if err := h.c.Reconcile(h.ctx); err != nil {
			t.Fatal(err)
		}
		return h.problemOrNil("pool.at_maximum")
	}
	if p := pass(0); p != nil {
		t.Fatalf("raised for a job that has only just been queued: %+v", p)
	}
	p := pass(20 * time.Minute)
	if p == nil || p.TargetID != pool.ID || p.Severity != config.SeverityWarning || p.Remedy != nil {
		t.Fatalf("problem = %+v; want a warning about the pool", p)
	}
	for _, want := range []string{"1 job", "21m"} {
		if !strings.Contains(p.Title+p.Detail, want) {
			t.Errorf("the problem should say %q: %s / %s", want, p.Title, p.Detail)
		}
	}

	// A full host is the fleet being busy, and a higher maximum would change
	// nothing.
	if err := h.st.SetHostCordoned(h.ctx, host.ID, true); err != nil {
		t.Fatal(err)
	}
	if p := pass(time.Minute); p != nil {
		t.Errorf("raised with no host to run another runner: %+v", p)
	}
}
