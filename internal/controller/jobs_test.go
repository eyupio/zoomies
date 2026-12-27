package controller

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eyupio/zoomies/internal/agent"
	"github.com/eyupio/zoomies/internal/events"
	"github.com/eyupio/zoomies/internal/store"
)

func kindsOfEvents(events []*store.JobEvent) []store.JobEventKind {
	out := make([]store.JobEventKind, 0, len(events))
	for _, e := range events {
		out = append(out, e.Kind)
	}
	return out
}

// runnerLostTotal reads the lost-runner counter back through the registry, the
// way a scrape would, so the test needs nothing the production code does not.
func (h *harness) runnerLostTotal() float64 {
	h.t.Helper()
	families, err := h.c.metrics.reg.Gather()
	if err != nil {
		h.t.Fatalf("Gather: %v", err)
	}
	total := 0.0
	for _, mf := range families {
		if mf.GetName() != "zoomies_jobs_runner_lost_total" {
			continue
		}
		for _, m := range mf.GetMetric() {
			total += m.GetCounter().GetValue()
		}
	}
	return total
}

func (h *harness) timeline(jobID string) []*store.JobEvent {
	h.t.Helper()
	events, err := h.c.JobEvents(h.ctx, jobID)
	if err != nil {
		h.t.Fatalf("JobEvents: %v", err)
	}
	return events
}

// The timeline is the answer to "what happened to my job?", and it has to stay
// honest under GitHub's delivery guarantees: at least once, and out of order. A
// redelivery must not add a line, and a completed job must say where it failed
// in the words of the step that failed.
func TestJobDeliveriesWriteTheTimelineOnceEach(t *testing.T) {
	h := newHarness(t)
	_, pool, host := h.fleet()
	labels := []string{"self-hosted", "linux", "x64", "demo"}

	h.deliverJob(jobEvent{Action: "queued", JobID: 7007, Name: "test", Workflow: "CI", Labels: labels})
	job, err := h.st.GetJobByGitHubID(h.ctx, 7007)
	if err != nil {
		t.Fatalf("GetJobByGitHubID: %v", err)
	}
	events := h.timeline(job.ID)
	if got := kindsOfEvents(events); !slices.Equal(got, []store.JobEventKind{store.JobEventQueued, store.JobEventClaimed}) {
		t.Fatalf("after queued: %v, want queued then claimed", got)
	}
	if !strings.Contains(events[0].Message, "CI / test") || !strings.Contains(events[0].Message, "acme/widgets") {
		t.Fatalf("queued entry does not name the job: %q", events[0].Message)
	}
	if !strings.Contains(events[1].Message, pool.Name) || events[1].Source != sourceWebhook {
		t.Fatalf("claimed entry = %+v, want the pool named and the webhook as source", events[1])
	}

	// GitHub sends the same delivery again.
	h.deliverJob(jobEvent{Action: "queued", JobID: 7007, Name: "test", Workflow: "CI", Labels: labels})
	if got := h.timeline(job.ID); len(got) != 2 {
		t.Fatalf("a redelivered queued added a timeline entry: %v", kindsOfEvents(got))
	}

	if err := h.c.Reconcile(h.ctx); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	r := h.onlyRunner()
	mustReport(t, h, host.ID, r.ID, store.RunnerRegistering)
	mustReportRunning(t, h, host.ID, r.ID)

	h.deliverJob(jobEvent{Action: "in_progress", JobID: 7007, Name: "test", Workflow: "CI", Labels: labels, RunnerName: r.Name})
	events = h.timeline(job.ID)
	if got := kindsOfEvents(events); !slices.Equal(got, []store.JobEventKind{store.JobEventQueued, store.JobEventClaimed, store.JobEventStarted}) {
		t.Fatalf("after in_progress: %v", got)
	}
	started := events[2]
	if !strings.Contains(started.Message, r.Name) || !strings.Contains(started.Message, host.Name) || started.RunnerID != r.ID {
		t.Fatalf("started entry = %+v, want the runner and its host named", started)
	}

	h.deliverJob(jobEvent{Action: "completed", JobID: 7007, Name: "test", Workflow: "CI", Labels: labels,
		RunnerName: r.Name, Conclusion: "failure", Steps: failingSteps()})
	events = h.timeline(job.ID)
	if got := kindsOfEvents(events); len(got) != 4 || got[3] != store.JobEventCompleted {
		t.Fatalf("after completed: %v", got)
	}
	if want := "failed at step 2, Run tests"; !strings.Contains(events[3].Message, want) {
		t.Fatalf("completed entry = %q, want it to say %q", events[3].Message, want)
	}

	// And the row itself carries what the drawer shows.
	job, _ = h.st.GetJobByGitHubID(h.ctx, 7007)
	if step := job.FailedStep(); step == nil || step.Name != "Run tests" {
		t.Fatalf("FailedStep = %+v", step)
	}
	view := h.c.jobView(h.ctx, job)
	if view.FailedStep == nil || view.FailedStep.Number != 2 || len(view.Steps) != 3 {
		t.Fatalf("job view = %+v, want the failed step named and every step carried", view)
	}

	// A duplicate completed delivery is the commonest redelivery of all.
	h.deliverJob(jobEvent{Action: "completed", JobID: 7007, Name: "test", Workflow: "CI", Labels: labels,
		RunnerName: r.Name, Conclusion: "failure", Steps: failingSteps()})
	if got := h.timeline(job.ID); len(got) != 4 {
		t.Fatalf("a redelivered completed added a timeline entry: %v", kindsOfEvents(got))
	}
}

// An unmatched job says so on its timeline, and says when that changed: the
// operator who creates the missing pool should see the job claimed without
// having to work out which delivery did it.
func TestAnUnmatchedJobIsClaimedWhenAPoolAppears(t *testing.T) {
	h := newHarness(t)
	inst, _, _ := h.fleet()
	labels := []string{"self-hosted", "linux", "gpu"}

	h.deliverJob(jobEvent{Action: "queued", JobID: 8008, Labels: labels})
	job, err := h.st.GetJobByGitHubID(h.ctx, 8008)
	if err != nil {
		t.Fatalf("GetJobByGitHubID: %v", err)
	}
	events := h.timeline(job.ID)
	if got := kindsOfEvents(events); !slices.Equal(got, []store.JobEventKind{store.JobEventQueued, store.JobEventUnmatched}) {
		t.Fatalf("timeline = %v, want queued then unmatched", got)
	}
	if !strings.Contains(events[1].Message, "no enabled pool") {
		t.Fatalf("unmatched entry does not explain itself: %q", events[1].Message)
	}

	gpu := h.pool(inst, "gpu", labels...)
	// GitHub redelivers, or the poller re-lists the queue; either way the
	// same payload arrives again and this time a pool answers it.
	h.deliverJob(jobEvent{Action: "queued", JobID: 8008, Labels: labels})
	events = h.timeline(job.ID)
	if got := kindsOfEvents(events); !slices.Equal(got, []store.JobEventKind{store.JobEventQueued, store.JobEventUnmatched, store.JobEventClaimed}) {
		t.Fatalf("timeline = %v, want a claimed entry added", got)
	}
	if !strings.Contains(events[2].Message, gpu.Name) {
		t.Fatalf("claimed entry = %q, want the new pool named", events[2].Message)
	}
}

// startJobOnRunner takes a job from queued to running on a runner this fleet
// started, the way the real sequence does.
func startJobOnRunner(t *testing.T, h *harness, hostID string, jobID int64, labels []string) (*store.Job, *store.Runner) {
	t.Helper()
	h.deliverJob(jobEvent{Action: "queued", JobID: jobID, Name: "test", Workflow: "CI", Labels: labels})
	if err := h.c.Reconcile(h.ctx); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	// The pass detaches the credential call that finishes creating the runner. Until it
	// has returned the runner's row is still being written, and a test that changes the
	// runner's state first (a drain, say) races it: on a loaded machine the call lands
	// late, finds the runner draining and removes it as a late credential for a runner
	// nobody wants -- which is the right thing for it to do, and not what the test is about.
	h.c.lifecycleCalls.Wait()
	r := h.onlyRunner()
	mustReport(t, h, hostID, r.ID, store.RunnerRegistering)
	mustReportRunning(t, h, hostID, r.ID)
	h.deliverJob(jobEvent{Action: "in_progress", JobID: jobID, Name: "test", Workflow: "CI", Labels: labels, RunnerName: r.Name})
	job, err := h.st.GetJobByGitHubID(h.ctx, jobID)
	if err != nil {
		t.Fatalf("GetJobByGitHubID: %v", err)
	}
	if job.RunnerID != r.ID {
		t.Fatalf("the job was not linked to runner %s", r.ID)
	}
	return job, r
}

// A runner that dies under a job produces a failure GitHub cannot tell from a
// test failure. The job has to say the fleet did it: on the row, on the
// timeline, in the problems drawer, and in the failed filter -- before GitHub
// has even noticed.
func TestARunnerFailingUnderItsJobIsRecordedOnTheJob(t *testing.T) {
	h := newHarness(t)
	_, _, host := h.fleet()
	labels := []string{"self-hosted", "linux", "x64", "demo"}
	job, r := startJobOnRunner(t, h, host.ID, 9009, labels)

	err := h.c.ReportRunners(h.ctx, host.ID, []agent.RunnerReport{{
		RunnerID: r.ID, State: store.RunnerFailed, ExitCode: 137,
		Message:    "runner exited with code 137: the container was killed for exceeding its memory limit",
		ObservedAt: time.Now(),
	}})
	if err != nil {
		t.Fatalf("ReportRunners: %v", err)
	}

	after, err := h.st.GetJob(h.ctx, job.ID)
	if err != nil {
		t.Fatalf("GetJob: %v", err)
	}
	if after.State != store.JobInProgress {
		t.Fatalf("job state = %q; GitHub has not said the job is over, so Zoomies must not", after.State)
	}
	if !strings.Contains(after.RunnerFault, r.Name) || !strings.Contains(after.RunnerFault, "code 137") {
		t.Fatalf("runner fault = %q, want the runner named and the agent's message kept", after.RunnerFault)
	}

	events := h.timeline(job.ID)
	last := events[len(events)-1]
	if last.Kind != store.JobEventRunnerLost || last.Source != sourceAgent || last.RunnerID != r.ID {
		t.Fatalf("last timeline entry = %+v, want runner_lost from the agent", last)
	}

	// The agent reports the same exit again -- a runner report and then the
	// task result that carries it both arrive -- and the failed runner is
	// terminal, so the second report is dropped by the state machine. The
	// job must still carry exactly one line and one count for it.
	before := h.runnerLostTotal()
	if before != 1 {
		t.Fatalf("zoomies_jobs_runner_lost_total = %v after one lost runner, want 1", before)
	}
	h.c.noteRunnerLost(h.ctx, r, sourceAgent, "runner exited with code 137: reported again", store.FaultOutOfMemory)
	if got := h.timeline(job.ID); len(got) != len(events) {
		t.Fatalf("a repeated report added a timeline entry: %v", kindsOfEvents(got))
	}
	if after := h.runnerLostTotal(); after != before {
		t.Fatalf("a repeated report counted the runner as lost again: %v -> %v", before, after)
	}
	if again, _ := h.st.GetJob(h.ctx, job.ID); !strings.Contains(again.RunnerFault, "memory limit") {
		t.Fatalf("a repeated report replaced the first fault: %q", again.RunnerFault)
	}

	if codes := h.problemCodes(); !slices.Contains(codes, "jobs.runner_lost") {
		t.Fatalf("problems = %v, want jobs.runner_lost", codes)
	}
	failed, total, err := h.st.ListJobs(h.ctx, store.JobFilter{FailedOnly: true}, store.Page{})
	if err != nil {
		t.Fatalf("ListJobs: %v", err)
	}
	if total != 1 || failed[0].ID != job.ID {
		t.Fatalf("failed jobs = %+v, want the orphaned job before GitHub reports it", failed)
	}

	// GitHub catches up, and the completed entry says the fleet's part in it.
	h.deliverJob(jobEvent{Action: "completed", JobID: 9009, Name: "test", Workflow: "CI", Labels: labels,
		RunnerName: r.Name, Conclusion: "failure"})
	events = h.timeline(job.ID)
	done := events[len(events)-1]
	if done.Kind != store.JobEventCompleted || !strings.Contains(done.Message, "the runner had stopped under it") {
		t.Fatalf("completed entry = %+v", done)
	}
	if after, _ = h.st.GetJob(h.ctx, job.ID); after.RunnerFault == "" {
		t.Fatal("the completed delivery erased the fault")
	}
}

// An ephemeral runner exits after every job, and GitHub's completed delivery
// races the agent noticing. A clean exit is never a fault, whichever arrives
// first -- or every finished job would be reported as a runner lost.
func TestACleanExitUnderAJobIsNotAFault(t *testing.T) {
	h := newHarness(t)
	_, _, host := h.fleet()
	labels := []string{"self-hosted", "linux", "x64", "demo"}
	job, r := startJobOnRunner(t, h, host.ID, 1010, labels)

	err := h.c.ReportRunners(h.ctx, host.ID, []agent.RunnerReport{{
		RunnerID: r.ID, State: store.RunnerRemoved, Message: "ephemeral runner exited cleanly after its job", ObservedAt: time.Now(),
	}})
	if err != nil {
		t.Fatalf("ReportRunners: %v", err)
	}
	after, _ := h.st.GetJob(h.ctx, job.ID)
	if after.RunnerFault != "" {
		t.Fatalf("a clean exit was recorded as a fault: %q", after.RunnerFault)
	}
	for _, e := range h.timeline(job.ID) {
		if e.Kind == store.JobEventRunnerLost {
			t.Fatalf("a clean exit wrote a runner_lost entry: %+v", e)
		}
	}
	if codes := h.problemCodes(); slices.Contains(codes, "jobs.runner_lost") {
		t.Fatalf("problems = %v; a clean exit is not a lost runner", codes)
	}
}

// Force-removing a busy runner is the operator's decision, and the job it was
// running is the one that pays for it. The job's timeline should say so rather
// than leaving GitHub's "failure" to be blamed on the tests.
func TestForceRemovingABusyRunnerIsRecordedOnItsJob(t *testing.T) {
	h := newHarness(t)
	_, _, host := h.fleet()
	labels := []string{"self-hosted", "linux", "x64", "demo"}
	job, r := startJobOnRunner(t, h, host.ID, 1111, labels)

	if _, err := h.c.RemoveRunner(h.ctx, r.ID, "removed by an operator", true, false); err != nil {
		t.Fatalf("RemoveRunner: %v", err)
	}
	after, _ := h.st.GetJob(h.ctx, job.ID)
	if !strings.Contains(after.RunnerFault, "removed by an operator") {
		t.Fatalf("runner fault = %q, want the operator's reason", after.RunnerFault)
	}
	// The agent did not see this one go; the controller did it, and the
	// timeline says so rather than blaming the host.
	events := h.timeline(job.ID)
	if last := events[len(events)-1]; last.Kind != store.JobEventRunnerLost || last.Source != sourceController {
		t.Fatalf("last timeline entry = %+v, want runner_lost from the controller", last)
	}

	// Without force the runner drains, the job keeps running, and nothing is
	// written against it.
	h2 := newHarness(t)
	_, _, host2 := h2.fleet()
	job2, r2 := startJobOnRunner(t, h2, host2.ID, 1212, labels)
	if _, err := h2.c.RemoveRunner(h2.ctx, r2.ID, "removed by an operator", false, true); err != nil {
		t.Fatalf("RemoveRunner without force: %v", err)
	}
	if after2, _ := h2.st.GetJob(h2.ctx, job2.ID); after2.RunnerFault != "" {
		t.Fatalf("a drain was recorded as a fault: %q", after2.RunnerFault)
	}
}

func TestCompletionMessagesReadAsSentences(t *testing.T) {
	started := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	done := started.Add(3*time.Minute + 10*time.Second)
	base := store.Job{State: store.JobCompleted, RunnerName: "r", QueuedAt: started, StartedAt: &started, CompletedAt: &done}
	cases := []struct {
		name string
		mod  func(j *store.Job)
		want string
	}{
		{"success", func(j *store.Job) { j.Conclusion = "success" }, "succeeded after 3m 10s"},
		{"failure without steps", func(j *store.Job) { j.Conclusion = "failure" }, "failed after 3m 10s"},
		{"failure at a step", func(j *store.Job) {
			j.Conclusion = "failure"
			j.Steps = store.JobSteps{{Number: 1, Name: "Checkout", Conclusion: "success"}, {Number: 2, Name: "Run tests", Conclusion: "failure"}}
		}, "failed at step 2, Run tests, after 3m 10s"},
		{"timed out", func(j *store.Job) { j.Conclusion = "timed_out" }, "timed out after 3m 10s"},
		{"cancelled", func(j *store.Job) { j.Conclusion = "cancelled" }, "cancelled after 3m 10s"},
		{"cancelled in the queue", func(j *store.Job) { j.Conclusion, j.RunnerName = "cancelled", "" }, "cancelled after 3m 10s, before a runner took it"},
		{"cancelled in a deployment review", func(j *store.Job) { j.Conclusion, j.RunnerName, j.QueuedAt = "cancelled", "", done }, "cancelled before a runner took it"},
		{"runner lost", func(j *store.Job) { j.Conclusion = "failure"; j.RunnerFault = "x" }, "the runner had stopped under it"},
	}
	for _, tc := range cases {
		j := base
		tc.mod(&j)
		if got := completionMessage(&j); !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q does not contain %q", tc.name, got, tc.want)
		}
	}
	if got := roundDuration(90 * time.Minute); got != "1h 30m" {
		t.Errorf("roundDuration(90m) = %q", got)
	}
}

// GitHub gives a job cancelled in the queue a start: the time it was queued. The
// timeline used to say it started after no wait at all, and then ran for all of it.
func TestAJobCancelledInTheQueueIsNeverSaidToHaveStarted(t *testing.T) {
	h := newHarness(t)
	queued := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	done := queued.Add(9 * time.Minute)
	saved, change, err := h.st.ApplyJob(h.ctx, &store.Job{GitHubJobID: 7070, GitHubRunID: 7, Repo: "acme/widgets", Workflow: "CI", JobName: "test",
		Labels: store.StringSlice{"self-hosted", "linux", "x64"}, State: store.JobCompleted, Conclusion: "cancelled",
		QueuedAt: queued, StartedAt: &queued, CompletedAt: &done})
	if err != nil {
		t.Fatal(err)
	}
	h.c.recordJobChange(h.ctx, saved, change, sourceWebhook, nil)
	events := h.timeline(saved.ID)
	if slices.Contains(kindsOfEvents(events), store.JobEventStarted) {
		t.Errorf("the timeline says it started: %v", kindsOfEvents(events))
	}
	if last := events[len(events)-1]; !strings.Contains(last.Message, "cancelled after 9m 00s, before a runner took it") {
		t.Errorf("the last entry is %q", last.Message)
	}
	// One recorded before the timeline knew better still holds the line.
	if err := h.st.AppendJobEvent(h.ctx, &store.JobEvent{JobID: saved.ID, Kind: store.JobEventStarted, At: queued, Message: "started after no time in the queue"}); err != nil {
		t.Fatal(err)
	}
	if kinds := kindsOfEvents(h.timeline(saved.ID)); slices.Contains(kinds, store.JobEventStarted) {
		t.Errorf("the timeline repeats an old start: %v", kinds)
	}
	for _, e := range baseEvidence(whySnapshot{Job: saved, Now: done.Add(time.Hour)}) {
		if e.Kind == "queue_wait" && e.Value != "540" {
			t.Errorf("the explanation says it waited %ss, want 540", e.Value)
		}
	}
	if v := NewJobView(saved, ""); v.QueueWaitMS != 540_000 || v.DurationMS != 0 {
		t.Errorf("the API says it waited %d and ran %d, want 540000 and 0", v.QueueWaitMS, v.DurationMS)
	}

	// The histograms go on counting the stamps, so that no series steps on an upgrade.
	h.c.observeJobCompletion(saved)
	if n, _, _ := gatherHistogram(t, h.c, "zoomies_job_queue_wait_seconds", nil); n != 0 {
		t.Errorf("the queue wait histogram counted %d, want 0", n)
	}
	if n, sum, _ := gatherHistogram(t, h.c, "zoomies_job_duration_seconds", nil); n != 1 || sum != 540 {
		t.Errorf("the duration histogram counted %d of %gs, want 1 of 540s", n, sum)
	}
}

// A job GitHub holds for a deployment review spends that time on GitHub, not
// in the queue. The timeline says so, and the approval is the moment the queue
// wait and the claim start, so a redelivered approval must not repeat either.
func TestAHeldJobsTimelineSaysWhoItWasWaitingFor(t *testing.T) {
	h := newHarness(t)
	_, pool, _ := h.fleet()
	labels := []string{"self-hosted", "linux", "x64", "demo"}

	h.deliverJob(jobEvent{Action: "waiting", JobID: 8201, Name: "deploy", Workflow: "Release", Labels: labels})
	job, err := h.st.GetJobByGitHubID(h.ctx, 8201)
	if err != nil {
		t.Fatalf("GetJobByGitHubID: %v", err)
	}
	events := h.timeline(job.ID)
	if got := kindsOfEvents(events); !slices.Equal(got, []store.JobEventKind{store.JobEventWaiting}) {
		t.Fatalf("after waiting: %v, want one waiting entry and no queued one", got)
	}
	if !strings.Contains(events[0].Message, "deployment review") || !strings.Contains(events[0].Message, "Release / deploy") {
		t.Fatalf("waiting entry does not say who is holding the job: %q", events[0].Message)
	}

	h.deliverJob(jobEvent{Action: "queued", JobID: 8201, Name: "deploy", Workflow: "Release", Labels: labels})
	events = h.timeline(job.ID)
	if got := kindsOfEvents(events); !slices.Equal(got, []store.JobEventKind{store.JobEventWaiting, store.JobEventApproved, store.JobEventClaimed}) {
		t.Fatalf("after approval: %v, want waiting, approved, then the claim", got)
	}
	if !strings.Contains(events[1].Message, "approved") || !strings.Contains(events[2].Message, pool.Name) {
		t.Fatalf("approval entries = %q, %q; want the approval said and the pool named", events[1].Message, events[2].Message)
	}

	// GitHub sends the approval again.
	h.deliverJob(jobEvent{Action: "queued", JobID: 8201, Name: "deploy", Workflow: "Release", Labels: labels})
	if got := h.timeline(job.ID); len(got) != 3 {
		t.Fatalf("a redelivered approval added a timeline entry: %v", kindsOfEvents(got))
	}
}

// Acknowledging a failure is the fleet's triage record, so it has to be
// visible on the job's own timeline, name the person who looked, and stay put
// under a second press. Reopening is the undo, and it says so too. Neither
// changes the failure: the conclusion and the row are exactly what they were.
func TestAcknowledgingAFailureIsRecordedOnceWithTheFirstName(t *testing.T) {
	h := newHarness(t)
	done := time.Now().UTC().Add(-time.Minute)
	job, err := h.st.UpsertJob(h.ctx, &store.Job{
		GitHubJobID: 9001, GitHubRunID: 44, Repo: "acme/widgets", Workflow: "CI", JobName: "test",
		State: store.JobCompleted, Conclusion: "failure",
		QueuedAt: done.Add(-time.Minute), CompletedAt: &done,
	})
	if err != nil {
		t.Fatalf("UpsertJob: %v", err)
	}

	got, recorded, err := h.c.AcknowledgeJob(h.ctx, job.ID, "alice")
	if err != nil || !recorded {
		t.Fatalf("AcknowledgeJob recorded = %v (err %v), want the first press to be the one that recorded", recorded, err)
	}
	if got.AcknowledgedAt == nil || got.AcknowledgedBy != "alice" {
		t.Fatalf("acknowledgement = %+v, want alice named", got)
	}
	if got.Conclusion != "failure" || got.State != store.JobCompleted {
		t.Fatalf("acknowledging changed the job: %+v", got)
	}
	events := h.timeline(job.ID)
	last := events[len(events)-1]
	if last.Kind != store.JobEventAcknowledged || !strings.Contains(last.Message, "alice") {
		t.Fatalf("timeline entry = %+v, want an acknowledged entry naming alice", last)
	}

	got, recorded, err = h.c.AcknowledgeJob(h.ctx, job.ID, "bob")
	if err != nil || recorded {
		t.Fatalf("second AcknowledgeJob recorded = %v (err %v), want a press that changed nothing to say so", recorded, err)
	}
	if got.AcknowledgedBy != "alice" {
		t.Fatalf("a second acknowledgement replaced the first: %+v", got)
	}
	if entries := h.timeline(job.ID); len(entries) != len(events) {
		t.Fatalf("a second acknowledgement added a timeline entry: %v", kindsOfEvents(entries))
	}

	got, recorded, err = h.c.ReopenJobAttention(h.ctx, job.ID, "bob")
	if err != nil || !recorded {
		t.Fatalf("ReopenJobAttention recorded = %v (err %v), want the acknowledgement taken back", recorded, err)
	}
	if got.AcknowledgedAt != nil || got.AcknowledgedBy != "" {
		t.Fatalf("reopening left an acknowledgement behind: %+v", got)
	}
	events = h.timeline(job.ID)
	last = events[len(events)-1]
	if last.Kind != store.JobEventReopened || !strings.Contains(last.Message, "bob") {
		t.Fatalf("timeline entry = %+v, want a reopened entry naming bob", last)
	}
	if _, recorded, err := h.c.ReopenJobAttention(h.ctx, job.ID, "bob"); err != nil || recorded {
		t.Fatalf("second ReopenJobAttention recorded = %v (err %v), want a press that changed nothing to say so", recorded, err)
	}
	if entries := h.timeline(job.ID); len(entries) != len(events) {
		t.Fatalf("reopening twice added a timeline entry: %v", kindsOfEvents(entries))
	}
	if _, _, err := h.st.AcknowledgeJob(h.ctx, job.ID, "alice"); err != nil {
		t.Fatalf("acknowledging after reopening: %v", err)
	}

	// A job that has not failed has nothing to triage yet.
	queued, err := h.st.UpsertJob(h.ctx, &store.Job{GitHubJobID: 9002, State: store.JobQueued})
	if err != nil {
		t.Fatalf("UpsertJob queued: %v", err)
	}
	if _, _, err := h.c.AcknowledgeJob(h.ctx, queued.ID, "alice"); !errors.Is(err, ErrJobDidNotFail) {
		t.Fatalf("acknowledging a queued job: %v, want ErrJobDidNotFail", err)
	}
}

// The Jobs page and the Queue read the claim off the job's row, and GitHub sends
// nothing when an operator changes a pool. The row went on saying "No matching
// pool" over a job whose runner was already starting, and "waiting" over one
// whose pool had been switched off.
func TestAWaitingJobFollowsItsPoolsWithoutAnotherDelivery(t *testing.T) {
	h := newHarness(t)
	inst, _, _ := h.fleet()
	labels := []string{"self-hosted", "linux", "gpu"}
	h.deliverJob(jobEvent{Action: "queued", JobID: 8009, Labels: labels})
	stored := func() *store.Job {
		t.Helper()
		if err := h.c.Reconcile(h.ctx); err != nil {
			t.Fatalf("Reconcile: %v", err)
		}
		job, err := h.st.GetJobByGitHubID(h.ctx, 8009)
		if err != nil {
			t.Fatalf("GetJobByGitHubID: %v", err)
		}
		return job
	}
	if job := stored(); job.Matched {
		t.Fatalf("job = %+v, want it unclaimed before any pool answers it", job)
	}

	gpu := h.pool(inst, "gpu", labels...)
	job := stored()
	if !job.Matched || job.PoolID != gpu.ID {
		t.Fatalf("matched=%v pool=%q after a pool appeared, want it claimed by %s", job.Matched, job.PoolID, gpu.ID)
	}
	if job.EligibleAt == nil {
		t.Error("the job became this fleet's to run and nothing says when, so its scheduling delay cannot be measured")
	}

	// A delivery that finds the row already claimed adds no second line.
	h.deliverJob(jobEvent{Action: "queued", JobID: 8009, Labels: labels})

	gpu.Enabled = false
	if err := h.st.UpdatePool(h.ctx, gpu); err != nil {
		t.Fatalf("UpdatePool: %v", err)
	}
	job = stored()
	if job.Matched || job.PoolID != "" {
		t.Fatalf("matched=%v pool=%q after the pool was switched off, want no pool", job.Matched, job.PoolID)
	}
	// The timeline says each change too, or the job's history goes on saying that
	// nothing here will start it while its runner does.
	if got := kindsOfEvents(h.timeline(job.ID)); !slices.Equal(got, []store.JobEventKind{
		store.JobEventQueued, store.JobEventUnmatched, store.JobEventClaimed, store.JobEventUnmatched,
	}) {
		t.Errorf("timeline = %v, want the claim and its loss each said once", got)
	}
}

// A pool can be switched off in the moment between GitHub handing a job to its
// runner and the delivery that says so. The pass in between takes the claim off
// the row, and nothing put it back: usage and the pool's history filed a job the
// pool had run under no pool for good.
func TestAJobASwitchedOffPoolsRunnerHadAlreadyTakenIsFiledUnderThatPool(t *testing.T) {
	h := newHarness(t)
	_, pool, host := h.fleet()
	labels := []string{"self-hosted", "linux", "x64", "demo"}
	runner := h.seedRunner(t, pool, host, store.RunnerIdle)
	h.deliverJob(jobEvent{Action: "queued", JobID: 8010, Labels: labels})
	pool.Enabled = false
	if err := h.st.UpdatePool(h.ctx, pool); err != nil {
		t.Fatalf("UpdatePool: %v", err)
	}
	if err := h.c.Reconcile(h.ctx); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	for _, e := range []jobEvent{
		{Action: "in_progress", JobID: 8010, Labels: labels, RunnerName: runner.Name},
		{Action: "completed", JobID: 8010, Labels: labels, RunnerName: runner.Name, Conclusion: "success"},
	} {
		h.deliverJob(e)
		job, err := h.st.GetJobByGitHubID(h.ctx, 8010)
		if err != nil {
			t.Fatalf("GetJobByGitHubID: %v", err)
		}
		if !job.Matched || job.PoolID != pool.ID {
			t.Errorf("after %s: matched=%v pool=%q, want the pool whose runner took it, %s", e.Action, job.Matched, job.PoolID, pool.ID)
		}
	}
}

// Every waiting job of a pool changes hands at once when the pool is switched
// off. A frame for each fills a subscriber's queue, and the bus cuts off every
// open tab that falls behind.
func TestSwitchingOffAPoolWithALongQueueAnnouncesOnce(t *testing.T) {
	h := newHarness(t)
	_, pool, _ := h.fleet()
	for range announceEach + 5 {
		h.queuedJob(t, pool, pool.Labels)
	}
	pool.Enabled = false
	if err := h.st.UpdatePool(h.ctx, pool); err != nil {
		t.Fatalf("UpdatePool: %v", err)
	}
	sub := h.listen(events.KindJobUpdated, events.KindResync)
	if err := h.c.Reconcile(h.ctx); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	var got []events.Kind
	for len(sub.C) > 0 {
		got = append(got, (<-sub.C).Kind)
	}
	if !slices.Equal(got, []events.Kind{events.KindResync}) {
		t.Fatalf("%d frames were sent, want one resync: %v", len(got), got)
	}
}
