package controller

import (
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eyupio/zoomies/internal/agent"
	"github.com/eyupio/zoomies/internal/github"
	"github.com/eyupio/zoomies/internal/scheduler"
	"github.com/eyupio/zoomies/internal/store"
)

// retireIdleRunner sets up the drain the scheduler decides for a runner it
// reads as idle -- here by disabling its pool, the plainest way to ask for one
// -- with the runner registered at GitHub, and applies it.
func (h *harness) retireIdleRunner(t *testing.T, prepare func(name string)) (*store.Runner, *store.Host) {
	t.Helper()
	_, pool, host := h.fleet()
	idle := h.runnerRow(pool, host, store.RunnerIdle)
	h.gh.AddRunner(idle.Name, pool.Labels)
	if prepare != nil {
		prepare(idle.Name)
	}
	pool.Enabled = false
	if err := h.st.UpdatePool(h.ctx, pool); err != nil {
		t.Fatalf("UpdatePool: %v", err)
	}
	snap, err := h.c.snapshot(h.ctx)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	plan := scheduler.Decide(snap)
	if !slices.ContainsFunc(plan.Actions, func(a scheduler.Action) bool {
		return a.Kind == scheduler.ActionDrain && a.RunnerID == idle.ID
	}) {
		t.Fatalf("the plan %+v does not drain the idle runner, so this test proves nothing", plan.Actions)
	}
	h.c.apply(h.ctx, snap, plan)
	return h.runnerByID(t, idle.ID), host
}

func (h *harness) registered(name string) bool {
	return slices.ContainsFunc(h.gh.Runners(), func(r github.Runner) bool { return r.Name == name })
}

// The row is what this controller last heard, and on a polling-only fleet that
// can be a whole sweep old. GitHub may have given the runner a job since, and
// the stop a drain sends is a SIGINT, which the runner answers by cancelling
// that job. GitHub knows, and refuses to give up the registration; the drain
// has to take that as its answer and leave the runner alone.
func TestADrainIsRefusedWhenGitHubHasGivenTheRunnerAJobNothingHereHasSeen(t *testing.T) {
	h := newHarness(t)
	after, host := h.retireIdleRunner(t, func(name string) { h.gh.SetRunnerBusy(name, true) })

	if after.State != store.RunnerIdle {
		t.Fatalf("runner = %s, want it left idle for the next sweep to find its job", after.State)
	}
	if h.hasTaskOfKind(host.ID, agent.TaskStopRunner) {
		t.Fatal("a stop was sent to a runner GitHub says is running a job")
	}
	if !h.registered(after.Name) {
		t.Fatal("the registration of a runner with a job on it was removed")
	}
}

// A runner that is going away must not still be able to be handed work, so a
// drain that goes ahead leaves no registration behind it. That the registration
// goes first is what the two refusals around this test pin: a stop sent before
// the answer came back would reach the busy runner and the unanswered one.
func TestADrainThatGoesAheadLeavesNoRegistrationToAssignAJobTo(t *testing.T) {
	h := newHarness(t)
	after, host := h.retireIdleRunner(t, nil)

	if h.registered(after.Name) {
		t.Fatal("the runner was stopped while GitHub could still assign it a job")
	}
	if after.State != store.RunnerDraining {
		t.Fatalf("runner = %s, want it draining", after.State)
	}
	if !h.hasTaskOfKind(host.ID, agent.TaskStopRunner) {
		t.Fatal("nothing was asked to stop the drained runner")
	}
}

// No answer is not permission. A runner that could not be deregistered can
// still be given a job, so it is left running and the next pass asks again.
func TestADrainWaitsWhenGitHubCannotBeAsked(t *testing.T) {
	h := newHarness(t)
	after, host := h.retireIdleRunner(t, func(string) {
		h.gh.SetMethodError(http.MethodDelete, "/actions/runners/", http.StatusInternalServerError, "unavailable")
	})

	if after.State != store.RunnerIdle {
		t.Fatalf("runner = %s, want it left idle until GitHub answers", after.State)
	}
	if h.hasTaskOfKind(host.ID, agent.TaskStopRunner) {
		t.Fatal("a stop was sent to a runner whose registration could not be withdrawn")
	}
	if !h.registered(after.Name) {
		t.Fatal("the registration is gone although the delete failed")
	}
}

// A rate limit met while looking a registration up has to stand the
// installation down like any other, or every drain of every pass asks again,
// under the scheduling lock, for an answer GitHub has said it will not give.
func TestADrainStandsDownWhenLookingUpARegistrationIsRateLimited(t *testing.T) {
	h := newHarness(t)
	inst, pool, host := h.fleet()
	first := h.runnerRow(pool, host, store.RunnerIdle)
	second := h.runnerRow(pool, host, store.RunnerIdle)
	h.gh.AddRunner(first.Name, pool.Labels)
	h.gh.AddRunner(second.Name, pool.Labels)
	h.gh.SetRateLimit(5000, 0, time.Now().Add(time.Hour))
	h.gh.SetMethodError(http.MethodGet, "/actions/runners", http.StatusForbidden, "API rate limit exceeded")

	if _, err := h.c.drainRunner(h.ctx, first, "idle", pool, true); err == nil {
		t.Fatal("a drain went ahead although the registration could not be looked up")
	}
	if !h.c.githubHeld(inst.ID, time.Now()) {
		t.Fatal("the installation was not stood down after the lookup was rate-limited")
	}
	before := len(h.gh.Requests())
	if _, err := h.c.drainRunner(h.ctx, second, "idle", pool, true); err == nil {
		t.Fatal("a drain went ahead while the installation was stood down")
	}
	if asked := len(h.gh.Requests()) - before; asked != 0 {
		t.Fatalf("a second drain made %d GitHub requests during the stand-down", asked)
	}
	for _, r := range []*store.Runner{first, second} {
		if got := h.runnerByID(t, r.ID); got.State != store.RunnerIdle {
			t.Fatalf("runner %s = %s, want it left idle", r.Name, got.State)
		}
	}
}

// A pass holds the scheduling lock for every drain it applies, and each drain
// now waits on GitHub. Disabling a pool with many idle runners must not turn
// into one pass that waits on GitHub that many times; the rest are decided
// again on the next pass, so none is lost.
func TestAPassWithdrawsOnlyAFewRegistrationsAndLeavesTheRestForTheNext(t *testing.T) {
	h := newHarness(t)
	_, pool, host := h.fleet()
	total := maxWithdrawalsPerPass + 4
	ids := make([]string, 0, total)
	for range total {
		r := h.runnerRow(pool, host, store.RunnerIdle)
		h.gh.AddRunner(r.Name, pool.Labels)
		ids = append(ids, r.ID)
	}
	pool.Enabled = false
	if err := h.st.UpdatePool(h.ctx, pool); err != nil {
		t.Fatalf("UpdatePool: %v", err)
	}
	draining := func() int {
		n := 0
		for _, id := range ids {
			if h.runnerByID(t, id).State == store.RunnerDraining {
				n++
			}
		}
		return n
	}
	pass := func() {
		snap, err := h.c.snapshot(h.ctx)
		if err != nil {
			t.Fatalf("snapshot: %v", err)
		}
		h.c.apply(h.ctx, snap, scheduler.Decide(snap))
	}

	pass()
	if got := draining(); got != maxWithdrawalsPerPass {
		t.Fatalf("one pass drained %d runners, want the cap of %d", got, maxWithdrawalsPerPass)
	}
	pass()
	if got := draining(); got != total {
		t.Fatalf("after a second pass %d runners are draining, want all %d", got, total)
	}
}

// busyReusableRunner is a reusable runner of a fresh fleet running a job, with
// its registration at GitHub busy too.
func (h *harness) busyReusableRunner(t *testing.T) (*store.Runner, *store.Host, github.Runner) {
	t.Helper()
	return h.busyRunnerOf(t, false)
}

func (h *harness) busyRunnerOf(t *testing.T, ephemeral bool) (*store.Runner, *store.Host, github.Runner) {
	t.Helper()
	_, pool, host := h.fleet()
	pool.Ephemeral = ephemeral
	if err := h.st.UpdatePool(h.ctx, pool); err != nil {
		t.Fatal(err)
	}
	r := h.runnerRow(pool, host, store.RunnerIdle)
	reg := h.gh.AddRunner(r.Name, pool.Labels)
	if err := h.st.SetRunnerGitHubID(h.ctx, r.ID, reg.ID); err != nil {
		t.Fatal(err)
	}
	job := h.gh.AddQueuedJob("acme/widgets", "CI", "build", pool.Labels)
	for _, action := range []string{"queued", "in_progress"} {
		h.deliverJob(jobEvent{Action: action, JobID: job.ID, RunID: job.RunID, Name: job.JobName,
			Workflow: job.WorkflowName, Labels: pool.Labels, RunnerName: r.Name})
	}
	h.gh.SetRunnerBusy(r.Name, true)
	if got := h.runnerByID(t, r.ID); got.State != store.RunnerBusy {
		t.Fatalf("runner = %s, want it busy on its job", got.State)
	}
	return h.runnerByID(t, r.ID), host, reg
}

// A drain of a busy reusable runner used to stop its container at once with a
// SIGINT, which the runner answers by cancelling the job. GitHub gives a job
// only to a runner whose labels match it, so taking the runner's labels off
// leaves it to finish the job it has and to be given no other: the stop waits
// for the job to end, and the registration goes first, as it does for an idle
// runner.
func TestADrainedBusyRunnerFinishesItsJobAndTakesNoOther(t *testing.T) {
	h := newHarness(t)
	r, host, reg := h.busyReusableRunner(t)

	drained, err := h.c.DrainRunner(h.ctx, r.ID, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if drained.State != store.RunnerDraining || !drained.DrainAfterJob {
		t.Fatalf("drained runner = %s (after job %v), want draining after its job", drained.State, drained.DrainAfterJob)
	}
	if !slices.Contains(h.gh.LabelRemovals(), reg.ID) {
		t.Fatal("the runner's labels were not taken off, so GitHub can still hand it a job")
	}
	if h.hasTaskOfKind(host.ID, agent.TaskStopRunner) || h.hasTaskOfKind(host.ID, agent.TaskRemoveRunner) {
		t.Fatal("a runner with a job on it was stopped, which cancels the job")
	}

	// While the job runs, the sweep leaves it alone.
	h.c.finishDrainsAfterJobs(h.ctx)
	if h.hasTaskOfKind(host.ID, agent.TaskStopRunner) || !h.registered(r.Name) {
		t.Fatal("the sweep stopped a drained runner whose job had not ended")
	}

	// The job ends; GitHub has nothing else to give it.
	j, err := h.st.GetJob(h.ctx, r.CurrentJobID)
	if err != nil {
		t.Fatal(err)
	}
	h.deliverJob(jobEvent{Action: "completed", JobID: j.GitHubJobID, RunID: j.GitHubRunID, Name: j.JobName,
		Workflow: j.Workflow, Labels: j.Labels, RunnerName: r.Name, Conclusion: "success"})
	h.gh.SetRunnerBusy(r.Name, false)
	h.c.finishDrainsAfterJobs(h.ctx)

	if h.registered(r.Name) {
		t.Fatal("the drained runner's registration was left behind after its job")
	}
	if !h.hasTaskOfKind(host.ID, agent.TaskStopRunner) {
		t.Fatal("the drained runner was not stopped once its job had ended")
	}
	if got := h.runnerByID(t, r.ID); got.DrainAfterJob {
		t.Fatal("the runner is still marked as waiting for a job that has ended")
	}
}

// Asking twice is ordinary: a pool with a busy runner answers "still finishing,
// delete it again", and Delete is offered on a runner that is already draining.
// The second request used to find a runner that was no longer busy and stop it
// under its job, minutes into the grace every screen had promised.
func TestAskingAgainDoesNotTakeAwayTheTimeADrainedRunnersJobHas(t *testing.T) {
	h := newHarness(t)
	r, host, _ := h.busyReusableRunner(t)
	if _, err := h.c.DrainRunner(h.ctx, r.ID, "", true); err != nil {
		t.Fatal(err)
	}
	again := map[string]func() (*store.Runner, error){
		"a drain":  func() (*store.Runner, error) { return h.c.DrainRunner(h.ctx, r.ID, "", true) },
		"a delete": func() (*store.Runner, error) { return h.c.RemoveRunner(h.ctx, r.ID, "", false, true) },
	}
	for name, ask := range again {
		got, err := ask()
		if err != nil {
			t.Fatalf("%s of a runner already waiting for its job: %v", name, err)
		}
		if got.State != store.RunnerDraining || !got.DrainAfterJob {
			t.Errorf("%s left the runner %s (after job %v), want it still waiting", name, got.State, got.DrainAfterJob)
		}
		if h.hasTaskOfKind(host.ID, agent.TaskStopRunner) || h.hasTaskOfKind(host.ID, agent.TaskRemoveRunner) {
			t.Fatalf("%s stopped the runner under its job", name)
		}
	}
	// Force is how somebody says they do not want to wait.
	if _, err := h.c.RemoveRunner(h.ctx, r.ID, "", true, true); err != nil {
		t.Fatal(err)
	}
	if !h.hasTaskOfKind(host.ID, agent.TaskRemoveRunner) {
		t.Error("a forced delete waited for the job too")
	}
}

// GitHub can still have handed the runner a job between the labels coming off
// and the last one ending. It then refuses to give up the registration, and
// the sweep waits for that job too instead of stopping the runner under it.
func TestADrainedRunnerGitHubStillCallsBusyIsLeftForTheNextSweep(t *testing.T) {
	h := newHarness(t)
	r, host, _ := h.busyReusableRunner(t)
	if _, err := h.c.DrainRunner(h.ctx, r.ID, "", true); err != nil {
		t.Fatal(err)
	}
	j, err := h.st.GetJob(h.ctx, r.CurrentJobID)
	if err != nil {
		t.Fatal(err)
	}
	h.deliverJob(jobEvent{Action: "completed", JobID: j.GitHubJobID, RunID: j.GitHubRunID, Name: j.JobName,
		Workflow: j.Workflow, Labels: j.Labels, RunnerName: r.Name, Conclusion: "success"})
	// Still busy at GitHub.
	h.c.finishDrainsAfterJobs(h.ctx)

	if h.hasTaskOfKind(host.ID, agent.TaskStopRunner) {
		t.Fatal("a runner GitHub says is running a job was stopped")
	}
	if got := h.runnerByID(t, r.ID); !got.DrainAfterJob || got.State != store.RunnerDraining {
		t.Fatalf("runner = %s (after job %v), want it still draining after its job", got.State, got.DrainAfterJob)
	}
}

// The drain timeout catches a stop that was issued and never carried out, so it
// is counted from when the stop goes out. Counted from the start of the drain, a
// job longer than the timeout left the runner overdue the moment its stop was
// issued, and the next pass failed it while the stop was still on its way.
func TestADrainedRunnerIsTimedFromItsStopNotFromTheJobItWaitedFor(t *testing.T) {
	// One clock for the store and the controller, since the store stamps the
	// drain and the controller times it.
	var at atomic.Int64
	at.Store(time.Now().UnixNano())
	h := newHarnessAt(t, func() time.Time { return time.Unix(0, at.Load()) })
	h.cfg.Scheduler.DrainGrace = 0
	r, host, _ := h.busyReusableRunner(t)
	if _, err := h.c.DrainRunner(h.ctx, r.ID, "", true); err != nil {
		t.Fatal(err)
	}
	at.Add(int64(2 * h.c.cfg().Scheduler.DrainTimeout))
	j, err := h.st.GetJob(h.ctx, r.CurrentJobID)
	if err != nil {
		t.Fatal(err)
	}
	h.deliverJob(jobEvent{Action: "completed", JobID: j.GitHubJobID, RunID: j.GitHubRunID, Name: j.JobName,
		Workflow: j.Workflow, Labels: j.Labels, RunnerName: r.Name, Conclusion: "success"})
	h.gh.SetRunnerBusy(r.Name, false)
	h.c.finishDrainsAfterJobs(h.ctx)
	if !h.hasTaskOfKind(host.ID, agent.TaskStopRunner) {
		t.Fatal("the drained runner was not stopped once its job had ended")
	}

	got := h.runnerByID(t, r.ID)
	if got.DrainingSince == nil || h.c.Now().Sub(*got.DrainingSince) >= h.c.cfg().Scheduler.DrainTimeout {
		t.Fatalf("draining since %v: the runner is overdue the moment its stop was issued", got.DrainingSince)
	}
}

// A runner whose registration this controller never learned cannot have its
// labels taken off, so it is drained the way it always was.
func TestABusyRunnerWithNoKnownRegistrationIsDrainedAsBefore(t *testing.T) {
	h := newHarness(t)
	r, host, _ := h.busyReusableRunner(t)
	if err := h.st.SetRunnerGitHubID(h.ctx, r.ID, 0); err != nil {
		t.Fatal(err)
	}
	drained, err := h.c.DrainRunner(h.ctx, r.ID, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if drained.DrainAfterJob || len(h.gh.LabelRemovals()) != 0 {
		t.Fatal("a runner with no known registration was drained after its job")
	}
	if !h.hasTaskOfKind(host.ID, agent.TaskStopRunner) {
		t.Fatal("the usual drain did not stop the runner")
	}
}

// The drain still has a bound, scheduler.drain_grace, five minutes as every
// drain had: a job that has not ended once the drain is that old is stopped
// with its runner, so a drained host empties rather than waiting on the
// longest job on it.
func TestADrainedRunnerWhoseJobOutlastsTheDrainGraceIsStopped(t *testing.T) {
	h := newHarness(t)
	r, host, _ := h.busyReusableRunner(t)
	if _, err := h.c.DrainRunner(h.ctx, r.ID, "", true); err != nil {
		t.Fatal(err)
	}
	grace := h.c.cfg().Scheduler.DrainGrace
	h.advance(grace - time.Second)
	h.c.finishDrainsAfterJobs(h.ctx)
	if h.hasTaskOfKind(host.ID, agent.TaskStopRunner) {
		t.Fatal("a drained runner's job was cut before the stop timeout")
	}
	h.advance(2 * time.Second)
	h.c.finishDrainsAfterJobs(h.ctx)
	if !h.hasTaskOfKind(host.ID, agent.TaskStopRunner) {
		t.Fatal("a drained runner whose job outlasted the drain grace was never stopped")
	}
	if got := h.runnerByID(t, r.ID); got.DrainAfterJob {
		t.Fatal("the runner is still marked as waiting once its wait is over")
	}
}

// A grace of zero is an operator saying the job matters more than the host
// emptying: the drain waits for it however long it takes.
func TestADrainGraceOfZeroWaitsForTheJob(t *testing.T) {
	h := newHarness(t)
	h.cfg.Scheduler.DrainGrace = 0
	r, host, _ := h.busyReusableRunner(t)
	if _, err := h.c.DrainRunner(h.ctx, r.ID, "", true); err != nil {
		t.Fatal(err)
	}
	h.advance(24 * time.Hour)
	h.c.finishDrainsAfterJobs(h.ctx)
	if h.hasTaskOfKind(host.ID, agent.TaskStopRunner) {
		t.Fatal("a drain with no grace limit stopped a runner whose job was still running")
	}
}

// How long a job may still need depends on the jobs a pool runs, so a pool
// that sets its own grace is timed by it and not by the fleet's.
func TestAPoolsOwnDrainGraceReplacesTheFleets(t *testing.T) {
	h := newHarness(t)
	r, host, _ := h.busyReusableRunner(t)
	fleet := h.c.cfg().Scheduler.DrainGrace
	own := store.Duration(4 * fleet)
	p, err := h.st.GetPool(h.ctx, r.PoolID)
	if err != nil {
		t.Fatal(err)
	}
	p.RunnerSettings.DrainGrace = &own
	if err := h.st.UpdatePool(h.ctx, p); err != nil {
		t.Fatal(err)
	}
	if _, err := h.c.DrainRunner(h.ctx, r.ID, "", true); err != nil {
		t.Fatal(err)
	}
	h.advance(fleet + time.Second)
	h.c.finishDrainsAfterJobs(h.ctx)
	if h.hasTaskOfKind(host.ID, agent.TaskStopRunner) {
		t.Fatal("a pool with a longer grace of its own had a job cut at the fleet's")
	}
	h.advance(own.Duration())
	h.c.finishDrainsAfterJobs(h.ctx)
	if !h.hasTaskOfKind(host.ID, agent.TaskStopRunner) {
		t.Fatal("a job that outlasted its pool's own grace was never stopped")
	}
}

// Zero on the pool is an answer too: this pool's jobs are waited for, whatever
// the fleet gives the others.
func TestAPoolsDrainGraceOfZeroWaitsForTheJob(t *testing.T) {
	h := newHarness(t)
	r, host, _ := h.busyReusableRunner(t)
	zero := store.Duration(0)
	p, err := h.st.GetPool(h.ctx, r.PoolID)
	if err != nil {
		t.Fatal(err)
	}
	p.RunnerSettings.DrainGrace = &zero
	if err := h.st.UpdatePool(h.ctx, p); err != nil {
		t.Fatal(err)
	}
	if _, err := h.c.DrainRunner(h.ctx, r.ID, "", true); err != nil {
		t.Fatal(err)
	}
	h.advance(24 * time.Hour)
	h.c.finishDrainsAfterJobs(h.ctx)
	if h.hasTaskOfKind(host.ID, agent.TaskStopRunner) {
		t.Fatal("a pool that waits for its jobs had one stopped at the fleet's grace")
	}
}

// The runner cancels its job on SIGINT whether it is ephemeral or not, so a
// stop issued at the drain would end an ephemeral runner's job at once, where
// the operator was told it has the drain grace to finish.
func TestADrainedBusyEphemeralRunnerIsNotStoppedUnderItsJob(t *testing.T) {
	h := newHarness(t)
	r, host, _ := h.busyRunnerOf(t, true)
	drained, err := h.c.DrainRunner(h.ctx, r.ID, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if !drained.DrainAfterJob {
		t.Fatal("a busy ephemeral runner was not left to finish its job")
	}
	if h.hasTaskOfKind(host.ID, agent.TaskStopRunner) {
		t.Fatal("a busy ephemeral runner was stopped at once, which cancels its job")
	}
}

// Only custom labels come off, so GitHub can hand a drained runner a job that
// asks for nothing but self-hosted before its registration is withdrawn. That
// job has only just started when the first drain's grace is long gone; cutting
// it then would fail a build seconds in, so it is given a grace of its own.
func TestAJobADrainedRunnerTakesAfterTheDrainGetsAGraceOfItsOwn(t *testing.T) {
	h := newHarness(t)
	r, host, _ := h.busyReusableRunner(t)
	if _, err := h.c.DrainRunner(h.ctx, r.ID, "", true); err != nil {
		t.Fatal(err)
	}
	first, err := h.st.GetJob(h.ctx, r.CurrentJobID)
	if err != nil {
		t.Fatal(err)
	}
	grace := h.c.cfg().Scheduler.DrainGrace
	h.advance(grace - time.Second)
	h.deliverJob(jobEvent{Action: "completed", JobID: first.GitHubJobID, RunID: first.GitHubRunID, Name: first.JobName,
		Workflow: first.Workflow, Labels: first.Labels, RunnerName: r.Name, Conclusion: "success"})
	next := h.gh.AddQueuedJob("acme/widgets", "CI", "lint", []string{"self-hosted"})
	for _, action := range []string{"queued", "in_progress"} {
		h.deliverJob(jobEvent{Action: action, JobID: next.ID, RunID: next.RunID, Name: next.JobName,
			Workflow: next.WorkflowName, Labels: []string{"self-hosted"}, RunnerName: r.Name,
			QueuedAt: h.c.Now().Add(-30 * time.Second)}) // started_at is queued + 30s: now
	}
	if got := h.runnerByID(t, r.ID); got.CurrentJobID == "" || got.CurrentJobID == first.ID {
		t.Fatalf("runner's job = %q, want the second job recorded on it", got.CurrentJobID)
	}

	h.advance(2 * time.Second)
	h.c.finishDrainsAfterJobs(h.ctx)
	if h.hasTaskOfKind(host.ID, agent.TaskStopRunner) {
		t.Fatal("a job that started after the drain was cut by the first job's grace")
	}
	h.advance(grace)
	h.c.finishDrainsAfterJobs(h.ctx)
	if !h.hasTaskOfKind(host.ID, agent.TaskStopRunner) {
		t.Fatal("the later job outlasted its own grace and was never stopped")
	}
}
