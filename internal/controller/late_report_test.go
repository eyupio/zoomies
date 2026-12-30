package controller

import (
	"strings"
	"testing"
	"time"

	"github.com/eyupio/zoomies/internal/agent"
	"github.com/eyupio/zoomies/internal/backend"
	"github.com/eyupio/zoomies/internal/store"
)

// lostRunnerOnAJob builds the situation the late-report path exists for: a
// runner executing a job, whose host went quiet long enough that the
// controller gave up and failed it as lost.
//
// It goes through failRunnerID rather than writing the row, because the point
// of the fixture is the state the reclaim actually leaves behind -- including
// the cleared current_job_id, which is why the job has to be found from the
// other end.
func lostRunnerOnAJob(t *testing.T, h *harness) (*store.Runner, *store.Job) {
	t.Helper()
	_, pool, host := h.fleet()
	r := h.runnerRow(pool, host, store.RunnerIdle)

	h.deliverJob(jobEvent{Action: "queued", JobID: 8801, Name: "build", Workflow: "CI",
		Labels: []string{"self-hosted", "linux", "x64", "demo"}})
	h.deliverJob(jobEvent{Action: "in_progress", JobID: 8801, Name: "build", Workflow: "CI",
		Labels: []string{"self-hosted", "linux", "x64", "demo"}, RunnerName: r.Name})

	job, err := h.st.GetJobByGitHubID(h.ctx, 8801)
	if err != nil {
		t.Fatalf("GetJobByGitHubID: %v", err)
	}
	if job.RunnerID != r.ID {
		t.Fatalf("job.RunnerID = %q, want the runner %q; the fixture needs the job linked", job.RunnerID, r.ID)
	}
	if err := h.st.AssignRunnerJob(h.ctx, r.ID, job.ID); err != nil {
		t.Fatalf("AssignRunnerJob: %v", err)
	}
	if err := h.c.failRunnerID(h.ctx, r.ID, "host went quiet", store.FaultHostLost); err != nil {
		t.Fatalf("failRunnerID: %v", err)
	}
	lost, err := h.st.GetRunner(h.ctx, r.ID)
	if err != nil {
		t.Fatalf("GetRunner: %v", err)
	}
	if lost.State != store.RunnerFailed {
		t.Fatalf("state = %q, want failed", lost.State)
	}
	_ = host
	return lost, job
}

func liveReport(r *store.Runner) []agent.RunnerReport {
	return []agent.RunnerReport{{RunnerID: r.ID, Phase: backend.PhaseRunning, ObservedAt: time.Now()}}
}

// "Lost" is a guess made from silence. A network partition, a long agent
// restart or a paused VM all end with the host back and the container exactly
// where it was, still executing its job -- and before this the report was
// dropped as an illegal transition, so the row stayed failed, the agent kept
// the workload because the controller never disowned it, and the container ran
// for ever on a host nobody was accounting for.
//
// The row is not resurrected: the fleet has already told an operator, and this
// job's timeline, that the runner was gone. What it must do is stop lying in
// the message and leave the job alone to finish.
func TestARunnerThatComesBackStillWorkingKeepsItsJob(t *testing.T) {
	h := newHarness(t)
	r, job := lostRunnerOnAJob(t, h)

	if err := h.c.ReportRunners(h.ctx, r.HostID, liveReport(r)); err != nil {
		t.Fatalf("ReportRunners: %v", err)
	}

	after, err := h.st.GetRunner(h.ctx, r.ID)
	if err != nil {
		t.Fatalf("GetRunner: %v", err)
	}
	if after.State != store.RunnerFailed {
		t.Fatalf("state = %q, want it to stay failed: a terminal row is what the timeline already reported", after.State)
	}
	if after.Message == r.Message {
		t.Fatalf("message = %q, unchanged; an operator reading the row is still told it is gone", after.Message)
	}
	if h.hasTaskOfKind(r.HostID, agent.TaskRemoveRunner) {
		t.Fatal("a remove task was queued while the job was still running; that fails a job for tidiness")
	}

	var returned int
	for _, e := range h.timeline(job.ID) {
		if e.Kind == store.JobEventRunnerReturned {
			returned++
		}
	}
	if returned != 1 {
		t.Fatalf("runner_returned entries = %d, want exactly 1", returned)
	}
}

// A host reports every runner on every heartbeat, so the timeline entry needs
// a guard: without one, a job that takes ten minutes to finish collects one
// identical line per heartbeat and the timeline becomes unreadable.
func TestARunnerThatKeepsReportingWritesOneReturnedEntry(t *testing.T) {
	h := newHarness(t)
	r, job := lostRunnerOnAJob(t, h)

	for range 5 {
		if err := h.c.ReportRunners(h.ctx, r.HostID, liveReport(r)); err != nil {
			t.Fatalf("ReportRunners: %v", err)
		}
	}

	var returned int
	for _, e := range h.timeline(job.ID) {
		if e.Kind == store.JobEventRunnerReturned {
			returned++
		}
	}
	if returned != 1 {
		t.Fatalf("runner_returned entries = %d after five heartbeats, want exactly 1", returned)
	}
}

// The other half. Once the job is over, the container is genuinely litter: the
// row is terminal, the slot has already been given to a replacement, and
// nothing else in the system will ever remove it -- the agent keeps it tracked
// precisely because the controller still has a row for it.
func TestARunnerThatComesBackWithNoJobLeftIsRemoved(t *testing.T) {
	h := newHarness(t)
	r, _ := lostRunnerOnAJob(t, h)

	h.deliverJob(jobEvent{Action: "completed", JobID: 8801, Name: "build", Workflow: "CI",
		Labels: []string{"self-hosted", "linux", "x64", "demo"}, RunnerName: r.Name, Conclusion: "success"})

	if err := h.c.ReportRunners(h.ctx, r.HostID, liveReport(r)); err != nil {
		t.Fatalf("ReportRunners: %v", err)
	}

	after, err := h.st.GetRunner(h.ctx, r.ID)
	if err != nil {
		t.Fatalf("GetRunner: %v", err)
	}
	if after.State != store.RunnerRemoved {
		t.Fatalf("state = %q, want removed once nothing is running on it", after.State)
	}
	if !h.hasTaskOfKind(r.HostID, agent.TaskRemoveRunner) {
		t.Fatal("no remove task was queued; the container would run on the host for ever")
	}
}

// The late-report path leaves a returned runner's container to finish its job,
// and the scheduler's reap has to agree with it. The reap spares a failed
// runner only while it knows a job is running on it, and a pass used to tell it
// about queued jobs alone, so ten minutes after the failure it removed the row
// and the container with it, and GitHub failed the job as the runner losing
// communication. A fleet lost a job exactly that way, three minutes after the
// controller had written that the job was still running on the runner.
func TestAReturnedRunnerIsNotReapedWhileItsJobIsStillRunning(t *testing.T) {
	h := newHarness(t)
	r, _ := lostRunnerOnAJob(t, h)
	if err := h.c.ReportRunners(h.ctx, r.HostID, liveReport(r)); err != nil {
		t.Fatalf("ReportRunners: %v", err)
	}

	// The first pass crosses failed retention; the second crosses the host
	// cleanup grace too. Each deletion path must spare the same live job.
	for _, elapsed := range []time.Duration{11 * time.Minute, 5 * time.Minute} {
		h.advance(elapsed)
		if err := h.c.Reconcile(h.ctx); err != nil {
			t.Fatalf("Reconcile: %v", err)
		}
		h.c.lifecycleCalls.Wait()
		if h.hasTaskOfKind(r.HostID, agent.TaskRemoveRunner) {
			t.Fatal("a deletion path queued a remove task while the job was still running; that kills the job the late-report path kept alive")
		}
		kept, err := h.st.GetRunner(h.ctx, r.ID)
		if err != nil {
			t.Fatalf("GetRunner: %v", err)
		}
		if kept.State != store.RunnerFailed {
			t.Fatalf("state = %q, want it to stay failed while its job runs", kept.State)
		}
	}

	// Once the job is over the row is litter like any other failed runner's,
	// and the next pass reaps it. The state is what says the reap did it: the
	// pass's host cleanup queues the container's removal for a finished job on
	// its own, and leaves the row where it was.
	h.deliverJob(jobEvent{Action: "completed", JobID: 8801, Name: "build", Workflow: "CI",
		Labels: []string{"self-hosted", "linux", "x64", "demo"}, RunnerName: r.Name, Conclusion: "success"})
	if err := h.c.Reconcile(h.ctx); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	h.c.lifecycleCalls.Wait()
	reaped, err := h.st.GetRunner(h.ctx, r.ID)
	if err != nil {
		t.Fatalf("GetRunner: %v", err)
	}
	if reaped.State != store.RunnerRemoved {
		t.Fatalf("state = %q once the job had ended, want removed: nothing is running on it any more", reaped.State)
	}
	// The note outlives the job, so it cannot be written as though the job were
	// still going.
	if strings.Contains(reaped.Message, "is being left") || !strings.Contains(reaped.Message, "its job was left to finish") {
		t.Errorf("message = %q, want one that stays true once the job is over", reaped.Message)
	}
	if !h.hasTaskOfKind(r.HostID, agent.TaskRemoveRunner) {
		t.Fatal("no remove task once the job had ended; the container would stay on the host for ever")
	}
}

// A removed row is already the answer: the heartbeat names it as unknown, the
// agent releases it and the reconciler collects the workload. Reaching the
// late-report path for one would enqueue a second removal for a runner whose
// removal is already in flight.
func TestAReportForAnAlreadyRemovedRunnerQueuesNothing(t *testing.T) {
	h := newHarness(t)
	_, pool, host := h.fleet()
	r := h.runnerRow(pool, host, store.RunnerIdle)
	if _, err := h.st.TransitionRunner(h.ctx, r.ID, store.RunnerRemoved, "removed"); err != nil {
		t.Fatalf("TransitionRunner: %v", err)
	}

	if err := h.c.ReportRunners(h.ctx, host.ID, liveReport(r)); err != nil {
		t.Fatalf("ReportRunners: %v", err)
	}
	if h.hasTaskOfKind(host.ID, agent.TaskRemoveRunner) {
		t.Fatal("a remove task was queued for an already-removed runner")
	}
}

// A duplicated credential -- a cloned VM, or a state directory copied to
// another machine -- gives two agents one host id. From the controller's side
// they are indistinguishable: both hold a valid token and both report real
// work. What they cannot hide is handing the session back and forth.
//
// It is reported and not refused, by decision: both are running jobs, and
// picking one to reject would end the other's work on a coin toss.
func TestTwoAgentsOnOneHostAreReportedButNotRefused(t *testing.T) {
	h := newHarness(t)
	_, _, host := h.fleet()

	h.c.NoteAgentSession(h.ctx, host.ID, "ses_one")
	h.c.NoteAgentSession(h.ctx, host.ID, "ses_two")
	if contains(h.problemCodes(), "host.duplicate_agent") {
		t.Fatalf("problems = %v; one change of session is an ordinary restart", h.problemCodes())
	}

	h.c.NoteAgentSession(h.ctx, host.ID, "ses_one")
	if !contains(h.problemCodes(), "host.duplicate_agent") {
		t.Fatalf("problems = %v, want host.duplicate_agent once the sessions swap back", h.problemCodes())
	}
}

// The problem ages out on its own. An operator who has stopped the second
// agent should not have to clear anything by hand, and a host that was
// duplicated last month is not a fault today.
func TestADuplicateAgentStopsBeingReportedOnceItIsGone(t *testing.T) {
	h := newHarness(t)
	_, _, host := h.fleet()

	h.c.NoteAgentSession(h.ctx, host.ID, "ses_one")
	h.c.NoteAgentSession(h.ctx, host.ID, "ses_two")
	h.c.NoteAgentSession(h.ctx, host.ID, "ses_one")
	if !contains(h.problemCodes(), "host.duplicate_agent") {
		t.Fatalf("problems = %v, want the duplicate reported first", h.problemCodes())
	}

	h.advance(duplicateAgentWindow + time.Minute)
	if contains(h.problemCodes(), "host.duplicate_agent") {
		t.Fatalf("problems = %v; the duplicate should age out once the sessions stop swapping", h.problemCodes())
	}
}
