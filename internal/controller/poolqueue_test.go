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
			InstallationID: pool.InstallationID, PoolID: pool.ID, Matched: true, QueuedAt: queued, EligibleAt: &queued, StartedAt: &started, CompletedAt: &done,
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
// advice was impossible to take and the one-click remedy changed nothing. The
// other way round is as bad: a burst that exactly fills the maximum is at it for as
// long as its images take to pull, and none of those jobs waited for another one.
func TestLongWaitsAreBlamedOnThePoolsMaximumOnlyWhereJobsWaitedBehindIt(t *testing.T) {
	for _, tc := range []struct {
		name string
		// maximum is the pool's, and own says that each slow job was given a runner
		// of its own at once, which took the whole wait to start.
		maximum  int
		own      bool
		detail   string
		wantWarm bool
	}{
		{"two runners were busy with other jobs", 2, false, "maximum of 2", false},
		{"every slow job had its own runner, slow to start", 10, true, "keeps no runner warm", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, pool := queueFleet(t, 12*time.Minute, 10)
			// Shorter than the period this reads, and no reason for the problems list
			// to come back incomplete.
			h.c.UpdateConfig(func(c *config.Config) { c.Limits.JobStatsWindow = 2 * time.Hour })
			pool.MaxRunners = tc.maximum
			if err := h.st.UpdatePool(h.ctx, pool); err != nil {
				t.Fatal(err)
			}
			hosts, err := h.st.ListHosts(h.ctx)
			if err != nil {
				t.Fatal(err)
			}
			for i := range tc.maximum {
				job := h.jobByGitHubID(int64(9000 + i))
				registered, done := job.QueuedAt, *job.CompletedAt
				if tc.own {
					registered = *job.StartedAt
				}
				r := &store.Runner{PoolID: pool.ID, HostID: hosts[0].ID, Name: store.NewRunnerName(pool),
					State: store.RunnerRemoved, Ephemeral: true, StartedAt: &registered, RegisteredAt: &registered, FinishedAt: &done}
				if err := h.st.CreateRunner(h.ctx, r); err != nil {
					t.Fatal(err)
				}
				if err := h.st.SetRunnerCreatedAt(h.ctx, r.ID, job.QueuedAt); err != nil {
					t.Fatal(err)
				}
				if tc.own {
					job.RunnerID = r.ID
					if _, err := h.st.UpsertJob(h.ctx, job); err != nil {
						t.Fatal(err)
					}
				}
			}
			p := h.problemOrNil("pool.queue_wait_high")
			if p == nil || (p.Remedy != nil) != tc.wantWarm {
				t.Fatalf("problem = %+v; want a warm runner offered: %v", p, tc.wantWarm)
			}
			if !strings.Contains(p.Detail, tc.detail) || strings.Contains(p.Fix, "warm") != tc.wantWarm {
				t.Errorf("the advice does not name the cause: %s / %s", p.Detail, p.Fix)
			}
			// The command is there to be copied, and the CLI takes the pool's ID.
			if command := "zoomies pools edit " + pool.ID + " --min 2)"; tc.wantWarm && !strings.Contains(p.Fix, command) {
				t.Errorf("fix = %q, want it to give %q", p.Fix, command)
			}
		})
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
	if command := "zoomies pools edit " + pool.ID + " --max 2)"; !strings.Contains(p.Fix, command) {
		t.Errorf("fix = %q, want it to give %q", p.Fix, command)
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

// Runners come in more than one size, so counting them says nothing about the room
// beside them: two can fill a machine that would hold eight of another pool's, and
// two tiny ones can stand where a large one still fits.
func TestAPoolAtItsMaximumIsJudgedByTheRoomLeftBesideOtherPoolsRunners(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		memoryMB, neighbours int64
		neighbourMB          int64
		want                 bool
	}{
		{"a small pool beside a runner that takes the rest", 1024, 1, 14 * 1024, false},
		{"a large pool beside two tiny runners", 6 * 1024, 2, 512, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			inst := h.installation()
			host := h.measuredHost("box-1", 16, 16384, 8, enforcesEverything)
			full, other := h.pool(inst, "full"), h.pool(inst, "other", "self-hosted", "linux", "x64", "other")
			full.MaxRunners, full.Resources = 1, store.Resources{CPUs: 1, MemoryMB: tc.memoryMB}
			other.Resources = store.Resources{CPUs: 1, MemoryMB: tc.neighbourMB}
			for _, p := range []*store.Pool{full, other} {
				if err := h.st.UpdatePool(h.ctx, p); err != nil {
					t.Fatal(err)
				}
			}
			h.runnerRow(full, host, store.RunnerBusy)
			for range tc.neighbours {
				h.runnerRow(other, host, store.RunnerBusy)
			}
			h.deliverJob(jobEvent{Action: "queued", JobID: 71, Labels: full.Labels})
			h.advance(20 * time.Minute)
			h.beatAll()
			if err := h.c.Reconcile(h.ctx); err != nil {
				t.Fatal(err)
			}
			if p := h.problemOrNil("pool.at_maximum"); (p != nil) != tc.want {
				t.Errorf("problem = %+v; want one raised: %v", p, tc.want)
			}
		})
	}
}

// The maximum of a pool the controller keeps is its hosts' own slots, which nobody
// chose and nobody can raise, unless an operator has capped it: then the jobs wait
// behind a decision, beside free slots, like those of any other pool.
func TestAnAutomaticPoolIsAtItsMaximumOnlyWhereItsCapHoldsIt(t *testing.T) {
	for _, tc := range []struct {
		name string
		cap  int
		want bool
	}{
		{"no cap", 0, false},
		{"a cap that holds it", 1, true},
		{"a cap above what the hosts give", 50, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			h.installation()
			h.autoPoolsOn("on")
			host := h.mediumHost("build-1")
			h.autoPass()
			pool := h.poolNamed("zoomies-medium")
			pool.AutoCap = tc.cap
			if err := h.st.UpdatePool(h.ctx, pool); err != nil {
				t.Fatal(err)
			}
			h.autoPass()
			pool = h.poolNamed("zoomies-medium")
			for range pool.MaxRunners {
				h.runnerRow(pool, host, store.RunnerBusy)
			}
			// A second machine with room, which only the cap keeps the pool off.
			h.mediumHost("build-2")
			h.deliverJob(jobEvent{Action: "queued", JobID: 71, Labels: pool.Labels})
			h.advance(20 * time.Minute)
			h.beatAll()
			if err := h.c.Reconcile(h.ctx); err != nil {
				t.Fatal(err)
			}
			p := h.problemOrNil("pool.at_maximum")
			if (p != nil) != tc.want {
				t.Fatalf("problem = %+v; want one raised: %v", p, tc.want)
			}
			// The API refuses max_runners on these pools, so the advice is the cap.
			if command := "zoomies pools edit " + pool.ID + " --cap 2"; tc.want && !strings.Contains(p.Fix, command) {
				t.Errorf("fix = %q, want it to give %q", p.Fix, command)
			}
		})
	}
}
