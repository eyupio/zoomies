package controller

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eyupio/zoomies/internal/agent"
	"github.com/eyupio/zoomies/internal/github"
	"github.com/eyupio/zoomies/internal/store"
)

// This is the product's core promise: a job is queued on GitHub, and a runner
// appears on a host to run it.
func TestQueuedJobWebhookProducesARunnerAndACreateTask(t *testing.T) {
	h := newHarness(t)
	_, pool, host := h.fleet()

	rec := h.deliverJob(jobEvent{
		Action: "queued", JobID: 1001, RunID: 5001,
		Name: "build", Workflow: "CI",
		Labels: []string{"self-hosted", "linux", "x64", "demo"},
	})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("webhook status = %d, want %d (%s)", rec.Code, http.StatusAccepted, rec.Body.String())
	}

	job, err := h.st.GetJobByGitHubID(h.ctx, 1001)
	if err != nil {
		t.Fatalf("the delivery did not produce a job row: %v", err)
	}
	if job.State != store.JobQueued || !job.Matched || job.PoolID != pool.ID {
		t.Fatalf("job = %+v, want queued and matched to pool %s", job, pool.ID)
	}

	if err := h.c.Reconcile(h.ctx); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	h.c.lifecycleCalls.Wait()

	r := h.onlyRunner()
	if r.State != store.RunnerProvisioning {
		t.Fatalf("runner state = %q, want %q", r.State, store.RunnerProvisioning)
	}
	if r.HostID != host.ID || r.PoolID != pool.ID {
		t.Fatalf("runner placed on host %s in pool %s, want %s/%s", r.HostID, r.PoolID, host.ID, pool.ID)
	}
	if !store.IsRunnerName(r.Name) {
		t.Fatalf("runner name %q does not carry the %q prefix", r.Name, store.RunnerNamePrefix)
	}
	if r.GitHubRunnerID == 0 {
		t.Fatal("the runner has no GitHub runner ID, so no JIT config was minted for it")
	}

	task := h.taskOfKind(host.ID, agent.TaskCreateRunner)
	if task.RunnerID != r.ID {
		t.Fatalf("create task is for runner %s, want %s", task.RunnerID, r.ID)
	}
	if task.Spec == nil || task.Spec.Credentials.JITConfig == "" {
		t.Fatal("the create task carries no JIT configuration, so the agent could not register the runner")
	}
	if task.Spec.Name != r.Name || task.Backend != pool.Backend {
		t.Fatalf("spec = %+v, want name %s on the %s backend", task.Spec, r.Name, pool.Backend)
	}
	if task.Spec.PullPolicy != pool.PullPolicy {
		t.Fatalf("create task pull policy = %q, want pool policy %q", task.Spec.PullPolicy, pool.PullPolicy)
	}
}

func TestWebhookWithABadSignatureIsRejectedAndRecorded(t *testing.T) {
	h := newHarness(t)
	h.fleet()

	body := jobEvent{
		Action: "queued", JobID: 2002,
		Labels: []string{"self-hosted", "linux", "x64", "demo"},
	}.body()
	rec := h.deliver("workflow_job", body, "the-wrong-secret")

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
	if _, err := h.st.GetJobByGitHubID(h.ctx, 2002); err == nil {
		t.Fatal("a delivery that failed verification created a job row")
	}

	ds := h.deliveries()
	if len(ds) != 1 {
		t.Fatalf("recorded %d deliveries, want 1", len(ds))
	}
	if ds[0].Status != "rejected" {
		t.Fatalf("delivery status = %q, want rejected", ds[0].Status)
	}
	if ds[0].Error == "" {
		t.Fatal("a rejected delivery was recorded without saying why")
	}
}

func TestUnsignedWebhookIsRejected(t *testing.T) {
	h := newHarness(t)
	h.fleet()

	rec := h.deliver("workflow_job", jobEvent{Action: "queued", JobID: 3003}.body(), "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d; an unsigned delivery lets anyone start runners", rec.Code, http.StatusUnauthorized)
	}
}

// A delivery for a repository no installation covers is still verified against
// every secret Zoomies holds, and the delivery records that it had to.
func TestWebhookForAnUnknownRepositoryTriesEverySecret(t *testing.T) {
	h := newHarness(t)
	h.fleet()

	rec := h.deliverJob(jobEvent{
		Action: "queued", JobID: 4004, Repo: "other-org/thing",
		Labels: []string{"self-hosted", "linux", "x64", "demo"},
	})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d (%s)", rec.Code, http.StatusAccepted, rec.Body.String())
	}
	ds := h.deliveries()
	if len(ds) != 1 || ds[0].Status != "accepted" {
		t.Fatalf("deliveries = %+v, want one accepted", ds)
	}
	if !strings.Contains(ds[0].Error, "no installation covers") {
		t.Fatalf("the delivery does not record that no installation matched: %q", ds[0].Error)
	}
}

func TestPingIsAccepted(t *testing.T) {
	h := newHarness(t)
	h.installation()

	rec := h.deliver("ping", []byte(`{"zen":"Anything added dilutes everything else.","hook_id":1,"repository":{"full_name":"acme/widgets"}}`), testWebhookSecret)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	ds := h.deliveries()
	if len(ds) != 1 || ds[0].Status != "accepted" || ds[0].Event != "ping" {
		t.Fatalf("deliveries = %+v, want one accepted ping", ds)
	}
	if h.c.PollingOnly() {
		t.Fatal("a delivery arrived, so the controller is no longer polling-only")
	}
}

func TestOnlyPostIsAccepted(t *testing.T) {
	h := newHarness(t)
	req := newGetRequest()
	rec := recorder()
	h.c.HandleWebhook(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
}

// Deliveries are at-least-once and can arrive out of order. A late "queued"
// must not resurrect a job that has already finished, or the scheduler would
// create a runner for work that is over.
func TestLateQueuedDeliveryDoesNotRewindAJob(t *testing.T) {
	h := newHarness(t)
	h.fleet()
	labels := []string{"self-hosted", "linux", "x64", "demo"}
	queued := time.Now().Add(-5 * time.Minute)

	h.deliverJob(jobEvent{Action: "completed", JobID: 5005, Labels: labels, Conclusion: "success", QueuedAt: queued})
	h.deliverJob(jobEvent{Action: "queued", JobID: 5005, Labels: labels, QueuedAt: queued})

	job, err := h.st.GetJobByGitHubID(h.ctx, 5005)
	if err != nil {
		t.Fatalf("GetJobByGitHubID: %v", err)
	}
	if job.State != store.JobCompleted {
		t.Fatalf("job state = %q, want %q; the late queued delivery rewound it", job.State, store.JobCompleted)
	}
	if job.Conclusion != "success" {
		t.Fatalf("conclusion = %q, want success", job.Conclusion)
	}

	if err := h.c.Reconcile(h.ctx); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if rs := h.runners(); len(rs) != 0 {
		t.Fatalf("created %d runners for a job that had already completed", len(rs))
	}
}

// An in_progress delivery is what links a job to the runner GitHub gave it to.
func TestInProgressDeliveryLinksTheRunner(t *testing.T) {
	h := newHarness(t)
	_, _, host := h.fleet()
	labels := []string{"self-hosted", "linux", "x64", "demo"}

	h.deliverJob(jobEvent{Action: "queued", JobID: 6006, Labels: labels})
	if err := h.c.Reconcile(h.ctx); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	r := h.onlyRunner()
	// The agent brings it up and stops asserting a state once it is running.
	mustReport(t, h, host.ID, r.ID, store.RunnerRegistering)
	mustReportRunning(t, h, host.ID, r.ID)

	h.deliverJob(jobEvent{Action: "in_progress", JobID: 6006, Labels: labels, RunnerName: r.Name})

	job, err := h.st.GetJobByGitHubID(h.ctx, 6006)
	if err != nil {
		t.Fatalf("GetJobByGitHubID: %v", err)
	}
	if job.RunnerID != r.ID {
		t.Fatalf("job.RunnerID = %q, want %q", job.RunnerID, r.ID)
	}
	after, err := h.st.GetRunner(h.ctx, r.ID)
	if err != nil {
		t.Fatalf("GetRunner: %v", err)
	}
	if after.State != store.RunnerBusy {
		t.Fatalf("runner state = %q, want %q", after.State, store.RunnerBusy)
	}
	if after.CurrentJobID != job.ID {
		t.Fatalf("runner.CurrentJobID = %q, want %q", after.CurrentJobID, job.ID)
	}
}

// The row is allowed to be behind. GitHub saying a job is running on a runner
// means that runner registered and took the work, whatever the fleet has got
// round to writing down -- the agent's create result and this delivery race,
// and on a loaded host the delivery wins often enough to matter.
//
// Before this the two halves of the handler disagreed: the job was linked and
// the transition was dropped, leaving a runner carrying a job it was not busy
// with. The agent cannot put it right -- it stops asserting a state once the
// workload is up, so busy has exactly one source -- so the row lands in one of
// two wrong places. From provisioning it stays there until the provision timeout
// fails a runner mid-build; from registering the next report asks GitHub, is
// told "online" (which a busy runner also is), promotes it to idle, and idle
// clears the job link, leaving the fleet holding a runner it thinks is free.
// reconcileKnownJobs re-applies the delivery two minutes later, which is what
// makes this a window rather than a wedge -- and two minutes of being wrong
// about who is working is still worth closing.
func TestAJobStartIsNotLostOnARunnerTheRowHasNotCaughtUpWith(t *testing.T) {
	// Both states a runner can still be in when the delivery lands. The second
	// is what CI hit: the agent's create result had already committed
	// registering, and the copy the handler was judging against still said
	// provisioning.
	for i, from := range []store.RunnerState{store.RunnerProvisioning, store.RunnerRegistering} {
		t.Run(string(from), func(t *testing.T) {
			h := newHarness(t)
			_, pool, host := h.fleet()
			r := h.runnerRow(pool, host, from)
			labels := []string{"self-hosted", "linux", "x64", "demo"}
			id := int64(6101 + i)

			h.deliverJob(jobEvent{Action: "queued", JobID: id, Name: "build", Workflow: "CI", Labels: labels})
			h.deliverJob(jobEvent{Action: "in_progress", JobID: id, Name: "build", Workflow: "CI",
				Labels: labels, RunnerName: r.Name})

			job, err := h.st.GetJobByGitHubID(h.ctx, id)
			if err != nil {
				t.Fatalf("GetJobByGitHubID: %v", err)
			}
			after := h.runnerByID(t, r.ID)
			if after.State != store.RunnerBusy {
				t.Errorf("runner is %q, want busy: GitHub said a job is running on it", after.State)
			}
			if after.CurrentJobID != job.ID {
				t.Errorf("runner.CurrentJobID = %q, want %q", after.CurrentJobID, job.ID)
			}
			if after.RegisteredAt == nil || after.StartedAt == nil {
				t.Error("a runner that reached busy by this route is missing the timings every other one has")
			}
		})
	}
}

// Bringing a behind row forward must not become a way to move a runner between
// jobs. A second start naming a runner that is already working is the fleet
// being told something it cannot act on, not permission to reassign it.
func TestAJobStartNeverTakesARunnerOffTheJobItIsOn(t *testing.T) {
	h := newHarness(t)
	_, pool, host := h.fleet()
	r := h.runnerRow(pool, host, store.RunnerIdle)
	labels := []string{"self-hosted", "linux", "x64", "demo"}

	h.deliverJob(jobEvent{Action: "queued", JobID: 6102, Name: "first", Workflow: "CI", Labels: labels})
	h.deliverJob(jobEvent{Action: "in_progress", JobID: 6102, Name: "first", Workflow: "CI",
		Labels: labels, RunnerName: r.Name})
	first, err := h.st.GetJobByGitHubID(h.ctx, 6102)
	if err != nil {
		t.Fatalf("GetJobByGitHubID: %v", err)
	}

	h.deliverJob(jobEvent{Action: "queued", JobID: 6103, Name: "second", Workflow: "CI", Labels: labels})
	h.deliverJob(jobEvent{Action: "in_progress", JobID: 6103, Name: "second", Workflow: "CI",
		Labels: labels, RunnerName: r.Name})

	after := h.runnerByID(t, r.ID)
	if after.CurrentJobID != first.ID {
		t.Errorf("runner.CurrentJobID = %q, want the job it was already on (%q)", after.CurrentJobID, first.ID)
	}
}

// A drain waits for the job on the runner, and the drain timeout only fires on
// a drain with nothing left to wait for. So a start that arrives after the drain
// began still has to write the link, or the timeout would fail a runner that is
// doing exactly what the drain asked. The state stays draining: the runner is
// still on its way out.
func TestAJobStartStillLinksADrainingRunnerSoItsDrainWaits(t *testing.T) {
	h := newHarness(t)
	_, pool, host := h.fleet()
	r := h.runnerRow(pool, host, store.RunnerDraining)
	labels := []string{"self-hosted", "linux", "x64", "demo"}

	h.deliverJob(jobEvent{Action: "queued", JobID: 6104, Name: "build", Workflow: "CI", Labels: labels})
	h.deliverJob(jobEvent{Action: "in_progress", JobID: 6104, Name: "build", Workflow: "CI",
		Labels: labels, RunnerName: r.Name})

	job, err := h.st.GetJobByGitHubID(h.ctx, 6104)
	if err != nil {
		t.Fatalf("GetJobByGitHubID: %v", err)
	}
	after := h.runnerByID(t, r.ID)
	if after.CurrentJobID != job.ID {
		t.Errorf("runner.CurrentJobID = %q, want %q; the drain timeout would fail a runner mid-job", after.CurrentJobID, job.ID)
	}
	if after.State != store.RunnerDraining {
		t.Errorf("runner is %q, want draining; a start does not call a drain off", after.State)
	}
}

// A runner that is finished with is finished with. Linking a job to it would
// point the Jobs page at a runner nobody can look at, and the row's own
// contract is that a terminal state carries no current job.
func TestAJobStartLeavesAFinishedRunnerAlone(t *testing.T) {
	h := newHarness(t)
	_, pool, host := h.fleet()
	r := h.runnerRow(pool, host, store.RunnerRemoved)
	labels := []string{"self-hosted", "linux", "x64", "demo"}

	h.deliverJob(jobEvent{Action: "queued", JobID: 6105, Name: "build", Workflow: "CI", Labels: labels})
	h.deliverJob(jobEvent{Action: "in_progress", JobID: 6105, Name: "build", Workflow: "CI",
		Labels: labels, RunnerName: r.Name})

	after := h.runnerByID(t, r.ID)
	if after.CurrentJobID != "" {
		t.Errorf("runner.CurrentJobID = %q, want none: the runner is %q", after.CurrentJobID, after.State)
	}
	if after.State != store.RunnerRemoved {
		t.Errorf("runner is %q, want removed", after.State)
	}
}

func TestCompletedJobExplicitlyRemovesItsEphemeralRunner(t *testing.T) {
	h := newHarness(t)
	_, _, host := h.fleet()
	labels := []string{"self-hosted", "linux", "x64", "demo"}
	job, runner := startJobOnRunner(t, h, host.ID, 6010, labels)

	// Recovery responses are allowed to omit runner_name; the durable link
	// from the in-progress event must still lead completion to this runner.
	h.deliverJob(jobEvent{Action: "completed", JobID: 6010, Name: "test", Workflow: "CI",
		Labels: labels, Conclusion: "success"})

	finished := h.runnerByID(t, runner.ID)
	if finished.State != store.RunnerRemoved || finished.CurrentJobID != "" {
		t.Fatalf("runner after completion = state %q, current job %q; want removed with no job",
			finished.State, finished.CurrentJobID)
	}
	if finished.JobsHandled != 1 {
		t.Fatalf("jobs handled = %d, want 1", finished.JobsHandled)
	}
	if !h.hasTaskOfKind(host.ID, agent.TaskRemoveRunner) {
		t.Fatal("job completion did not queue removal of the ephemeral workload")
	}
	got, err := h.st.GetJob(h.ctx, job.ID)
	if err != nil || got.State != store.JobCompleted || got.Conclusion != "success" {
		t.Fatalf("completed job = %+v, err = %v", got, err)
	}

	// GitHub redelivers completion events. The job guard prevents a second
	// retirement or a second jobs-handled count.
	h.deliverJob(jobEvent{Action: "completed", JobID: 6010, Name: "test", Workflow: "CI",
		Labels: labels, RunnerName: runner.Name, Conclusion: "success"})
	if again := h.runnerByID(t, runner.ID); again.JobsHandled != 1 {
		t.Fatalf("duplicate completion counted %d jobs, want 1", again.JobsHandled)
	}
}

func TestCompletedJobReturnsAPersistentRunnerToIdle(t *testing.T) {
	h := newHarness(t)
	_, pool, host := h.fleet()
	pool.Ephemeral = false
	if err := h.st.UpdatePool(h.ctx, pool); err != nil {
		t.Fatalf("UpdatePool: %v", err)
	}
	labels := []string{"self-hosted", "linux", "x64", "demo"}
	_, runner := startJobOnRunner(t, h, host.ID, 6011, labels)

	h.deliverJob(jobEvent{Action: "completed", JobID: 6011, Name: "test", Workflow: "CI",
		Labels: labels, RunnerName: runner.Name, Conclusion: "success"})

	finished := h.runnerByID(t, runner.ID)
	if finished.State != store.RunnerIdle || finished.CurrentJobID != "" || finished.JobsHandled != 1 {
		t.Fatalf("persistent runner after completion = state %q, current job %q, jobs %d; want idle, empty, 1",
			finished.State, finished.CurrentJobID, finished.JobsHandled)
	}
	if h.hasTaskOfKind(host.ID, agent.TaskRemoveRunner) {
		t.Fatal("completion queued removal of a persistent runner")
	}
}

// liveRunnerOf brings one runner of the harness's only pool up the way a job's
// arrival would, without giving it a job.
func liveRunnerOf(t *testing.T, h *harness, hostID string, jobID int64, labels []string) *store.Runner {
	t.Helper()
	h.deliverJob(jobEvent{Action: "queued", JobID: jobID, Name: "test", Workflow: "CI", Labels: labels})
	if err := h.c.Reconcile(h.ctx); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	h.c.lifecycleCalls.Wait()
	r := h.onlyRunner()
	mustReport(t, h, hostID, r.ID, store.RunnerRegistering)
	mustReportRunning(t, h, hostID, r.ID)
	return h.runnerByID(t, r.ID)
}

// A delivery is verified with the webhook secret of the installation that
// covers its repository, which says who sent it and nothing about whose runner
// it names. Runner names are not secret (any viewer sees them, and they are in
// the logs of a public repository), so the holder of one installation's secret
// could sign a completed delivery naming another installation's idle runner and
// have it removed.
func TestADeliveryCannotMoveAnotherInstallationsRunner(t *testing.T) {
	for _, action := range []string{"in_progress", "completed"} {
		t.Run(action, func(t *testing.T) {
			h := newHarness(t)
			_, _, host := h.fleet()
			labels := []string{"self-hosted", "linux", "x64", "demo"}
			victim := liveRunnerOf(t, h, host.ID, 7000, labels)
			h.installationOn("globex", store.TargetOrg)

			h.deliverJob(jobEvent{Action: action, JobID: 7001, Repo: "globex/app", Name: "test", Workflow: "CI",
				Labels: labels, RunnerName: victim.Name, Conclusion: "success"})

			after := h.runnerByID(t, victim.ID)
			// The runner may settle from registering to idle meanwhile, as the
			// enrichment that runs with every delivery sees it registered; what a
			// delivery for another installation must not do is give it a job or
			// take it away.
			if (after.State != store.RunnerRegistering && after.State != store.RunnerIdle) || after.CurrentJobID != "" || after.JobsHandled != 0 {
				t.Fatalf("a %s delivery for globex moved acme's runner: state %q (was %q), current job %q, jobs %d",
					action, after.State, victim.State, after.CurrentJobID, after.JobsHandled)
			}
			if h.hasTaskOfKind(host.ID, agent.TaskRemoveRunner) {
				t.Fatalf("a %s delivery for globex queued the removal of acme's runner", action)
			}
			job, err := h.st.GetJobByGitHubID(h.ctx, 7001)
			if err != nil {
				t.Fatalf("the delivery's own job was not recorded: %v", err)
			}
			if job.RunnerID != "" {
				t.Fatalf("the globex job was linked to acme's runner %s", job.RunnerID)
			}
		})
	}
}

// The boundary is the installation that covers the repository, not the one that
// happened to be picked. A repository can be covered twice, by an installation
// of its own and by the organisation's, and the lookup prefers the repository's.
// GitHub may still hand the job to an organisation runner, and that runner is
// this fleet's own: it has to stay linked to the job it ran.
func TestARunnerOfAnInstallationThatCoversTheRepositoryStaysLinked(t *testing.T) {
	h := newHarness(t)
	_, _, host := h.fleet()
	labels := []string{"self-hosted", "linux", "x64", "demo"}
	runner := liveRunnerOf(t, h, host.ID, 7100, labels)
	h.installationOn("acme/widgets", store.TargetRepo)

	h.deliverJob(jobEvent{Action: "in_progress", JobID: 7101, Name: "test", Workflow: "CI",
		Labels: labels, RunnerName: runner.Name})

	job, err := h.st.GetJobByGitHubID(h.ctx, 7101)
	if err != nil {
		t.Fatal(err)
	}
	if job.RunnerID != runner.ID {
		t.Fatalf("the job from acme/widgets is linked to %q; want acme's own runner %s, which covers the repository", job.RunnerID, runner.ID)
	}
	if got := h.runnerByID(t, runner.ID); got.State != store.RunnerBusy {
		t.Fatalf("the runner is %q after taking the job; want busy", got.State)
	}
}

// A delivery that verifies but is not a workflow_job event this controller can
// read is not a failure on this side. It used to be answered with a 500, which
// is the status that asks GitHub to redeliver, so a malformed body came back
// for ever.
func TestAMalformedWorkflowJobIsRejectedNotRetried(t *testing.T) {
	h := newHarness(t)
	h.fleet()

	rec := h.deliver("workflow_job", []byte(`{"action":"queued","workflow_job":"not an object"}`), testWebhookSecret)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d so GitHub does not redeliver", rec.Code, http.StatusBadRequest)
	}
	ds := h.deliveries()
	if len(ds) != 1 || ds[0].Status != "rejected" || ds[0].Error == "" {
		t.Fatalf("deliveries = %+v, want one rejected delivery that says why", ds)
	}
}

// TestADeliveryIsNotVerifiedWithAnotherInstallationsSecret covers the boundary
// between two organisations sharing one controller.
//
// Every configured webhook secret is held by somebody: the GitHub admin of each
// organisation pasted their own into their own App. Trying them all against a
// delivery whose repository already has an installation meant the holder of one
// organisation's secret could sign a workflow_job naming another's repository
// and be believed -- and the job that follows is scheduled on the named
// organisation's pools and registers a runner in it, using its App credentials,
// not the sender's.
func TestADeliveryIsNotVerifiedWithAnotherInstallationsSecret(t *testing.T) {
	h := newHarness(t)
	h.fleet() // acme, signing with testWebhookSecret

	// A second organisation on the same controller, with a secret of its own.
	beta := h.installationOn("beta", store.TargetOrg)
	const betaSecret = "beta-organisations-own-webhook-secret"
	sealed, err := h.key.SealString(betaSecret)
	if err != nil {
		t.Fatalf("sealing beta's secret: %v", err)
	}
	beta.WebhookSecretEnc = sealed
	if err := h.st.UpdateInstallation(h.ctx, beta); err != nil {
		t.Fatalf("UpdateInstallation: %v", err)
	}

	// beta signs a delivery that names one of acme's repositories.
	rec := h.deliver("workflow_job", jobEvent{
		Action: "queued", JobID: 5005, Repo: "acme/widgets",
		Labels: []string{"self-hosted", "linux", "x64", "demo"},
	}.body(), betaSecret)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d: beta's secret verified a delivery for acme's repository",
			rec.Code, http.StatusUnauthorized)
	}
	if _, err := h.st.GetJobByGitHubID(h.ctx, 5005); err == nil {
		t.Error("a forged delivery created a job in the other organisation's fleet")
	}
	ds := h.deliveries()
	if len(ds) != 1 || ds[0].Status != "rejected" {
		t.Fatalf("deliveries = %+v, want one rejected", ds)
	}
}

// TestAnOwnedRepositorysDeliveryStillNeedsItsOwnSecret is the same rule stated
// from the other side, and the one an operator meets: acme's own delivery,
// signed with a secret that is simply wrong, is refused rather than quietly
// checked against everything else the controller holds.
func TestAnOwnedRepositorysDeliveryStillNeedsItsOwnSecret(t *testing.T) {
	h := newHarness(t)
	h.fleet()
	h.installationOn("beta", store.TargetOrg) // holds testWebhookSecret too

	rec := h.deliver("workflow_job", jobEvent{
		Action: "queued", JobID: 6006, Repo: "acme/widgets",
		Labels: []string{"self-hosted", "linux", "x64", "demo"},
	}.body(), "not-anybodys-secret")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

// TestARejectedDeliveryIsNotProofThatWebhooksWork covers the diagnostic that
// tells an operator nothing is scaling.
//
// The webhook endpoint is public and unauthenticated by necessity, so anybody
// can put a row in the delivery table. Gating the warning on "a delivery
// arrived" rather than "a delivery verified" meant one probe from a passing
// scanner took the message off the screen for the whole retention window --
// including its error-severity form, which is the only thing that says no
// queued job will ever be noticed.
func TestARejectedDeliveryIsNotProofThatWebhooksWork(t *testing.T) {
	h := newHarness(t)
	h.fleet()
	h.advance(11 * time.Minute) // past the time a new installation is given

	problemPresent := func() bool {
		t.Helper()
		ps, err := h.c.Problems(h.ctx)
		if err != nil {
			t.Fatalf("Problems: %v", err)
		}
		for _, p := range ps {
			if p.Code == "webhook.never_received" {
				return true
			}
		}
		return false
	}

	if !problemPresent() {
		t.Fatal("a fleet that has never had a webhook does not report webhook.never_received")
	}

	// A stranger probes the endpoint. It is rejected, and recorded.
	rec := h.deliver("workflow_job", jobEvent{Action: "queued", JobID: 7007}.body(), "not-the-secret")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("probe status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
	if ds := h.deliveries(); len(ds) != 1 || ds[0].Status != "rejected" {
		t.Fatalf("deliveries = %+v, want one rejected", ds)
	}

	if !problemPresent() {
		t.Error("a rejected delivery silenced webhook.never_received: an unauthenticated stranger can hide the fact that nothing is scaling")
	}

	// A delivery that actually verifies is what clears it.
	if rec := h.deliverJob(jobEvent{
		Action: "queued", JobID: 7008,
		Labels: []string{"self-hosted", "linux", "x64", "demo"},
	}); rec.Code != http.StatusAccepted {
		t.Fatalf("accepted delivery status = %d, want %d (%s)", rec.Code, http.StatusAccepted, rec.Body.String())
	}
	if problemPresent() {
		t.Error("webhook.never_received survived a delivery that verified")
	}
}

// Nothing an unverified delivery says about itself is written down whole.
//
// The envelope is parsed before the signature is checked, because the
// repository is what chooses the secret to check it with. So the repository
// name, the action and both headers arrive from an unauthenticated request and
// are then kept: a database row, a line in the log, and a frame on the event
// stream every watching browser holds in memory. Unbounded, that is five
// megabytes of "repository.full_name" per request from anyone who can reach the
// endpoint, with no credential of any kind.
func TestAnUnverifiedDeliveryCannotWriteDownWhateverItLikes(t *testing.T) {
	h := newHarness(t)
	h.fleet()

	huge := strings.Repeat("A", 2<<20)
	body := []byte(`{"action":"` + huge + `","repository":{"full_name":"` + huge + `"}}`)

	req := httptest.NewRequest(http.MethodPost, "/webhooks/github", bytes.NewReader(body))
	req.Header.Set(github.EventTypeHeader, "workflow_job")
	req.Header.Set(github.DeliveryIDHeader, huge)
	rec := httptest.NewRecorder()
	h.c.HandleWebhook(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
	ds := h.deliveries()
	if len(ds) != 1 {
		t.Fatalf("recorded %d deliveries, want 1", len(ds))
	}
	d := ds[0]
	for _, f := range []struct {
		name  string
		value string
		max   int
	}{
		{"repo", d.Repo, maxDeliveryRepo},
		{"delivery id", d.DeliveryID, maxDeliveryID},
		{"event", d.Event, maxDeliveryEvent},
	} {
		// The clamp says what it cut, so the allowance is the limit plus that
		// note rather than the limit exactly.
		if len(f.value) > f.max+64 {
			t.Errorf("the recorded %s is %d bytes; an unverified delivery chose that", f.name, len(f.value))
		}
	}
	// The reason a delivery was rejected quotes the repository back, so it has
	// to be bounded too or the clamp is undone by the error beside it.
	if len(d.Error) > 4096 {
		t.Errorf("the recorded rejection reason is %d bytes", len(d.Error))
	}
}

// A stream of unverifiable deliveries from one address is bounded in what it
// writes down, without any of it reaching a delivery that verifies.
func TestAFloodOfProbesStopsBeingWrittenDown(t *testing.T) {
	h := newHarness(t)
	h.fleet()

	body := jobEvent{Action: "queued", JobID: 4004}.body()
	for i := 0; i < 200; i++ {
		if rec := h.deliver("workflow_job", body, "the-wrong-secret"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("probe %d: status = %d, want %d; the refusal itself must not change", i, rec.Code, http.StatusUnauthorized)
		}
	}
	// Counted straight out of the store, at the largest page it will serve.
	// The harness helper pages at 100, which would hide exactly the failure
	// this test is for -- and ListDeliveries silently falls back to 50 for any
	// limit above 500, so asking for more than it allows hides it just as well.
	ds, err := h.st.ListDeliveries(h.ctx, "", 500)
	if err != nil {
		t.Fatalf("ListDeliveries: %v", err)
	}
	if len(ds) == 0 {
		t.Fatal("no probe was recorded at all; a burst is worth knowing about")
	}
	if len(ds) > 100 {
		t.Errorf("recorded %d of 200 probes, so one address can still fill the database", len(ds))
	}

	// And the fleet still works: a real delivery is never touched by this.
	if rec := h.deliverJob(jobEvent{
		Action: "queued", JobID: 4005,
		Labels: []string{"self-hosted", "linux", "x64", "demo"},
	}); rec.Code != http.StatusOK && rec.Code != http.StatusAccepted {
		t.Fatalf("a signed delivery after the flood = %d; GitHub must never be throttled here", rec.Code)
	}
	if _, err := h.st.GetJobByGitHubID(h.ctx, 4005); err != nil {
		t.Errorf("the signed delivery did not create its job: %v", err)
	}
}

// A delivery with no signature header cannot verify, so it is refused before
// its body is read. Reading, parsing and checking a body against every
// installation's secret is the expensive part of the endpoint, and the
// endpoint is public: a probe used to get all of that for free, and a large
// unsigned body was answered as too large rather than as unsigned, which told
// the prober something and cost the controller the whole body cap to say it.
func TestAnUnsignedDeliveryIsRefusedBeforeItsBodyIsRead(t *testing.T) {
	h := newHarness(t)
	h.fleet()

	body := make([]byte, maxWebhookBody+1)
	rec := h.deliver("workflow_job", body, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d: an unsigned delivery is unsigned before it is too large", rec.Code, http.StatusUnauthorized)
	}
	ds := h.deliveries()
	if len(ds) != 1 || ds[0].Status != "rejected" {
		t.Fatalf("deliveries = %+v, want one rejected", ds)
	}
	if !strings.Contains(ds[0].Error, github.SignatureHeader) {
		t.Fatalf("the record does not name the missing header: %q", ds[0].Error)
	}
	if ds[0].Repo != "" {
		t.Fatalf("the body was parsed for a delivery that could never verify: repo = %q", ds[0].Repo)
	}
}

// A signed delivery larger than the cap is refused as too large, and one of
// the size GitHub really sends is not. The cap is what one request on the
// public endpoint costs before its signature can be checked, so it is kept to
// a megabyte -- and a cap set below a real workflow_job would stop the fleet
// hearing about work, which is the failure on the other side of this line.
func TestADeliveryOverTheBodyCapIsRefusedAndARealOneIsNot(t *testing.T) {
	h := newHarness(t)
	h.fleet()

	if maxWebhookBody > 1<<20 {
		t.Fatalf("the webhook body cap is %d bytes; a workflow_job is tens of kilobytes, and a megabyte is already twenty times that", maxWebhookBody)
	}

	over := make([]byte, maxWebhookBody+1)
	if rec := h.deliver("workflow_job", over, testWebhookSecret); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("a %d-byte signed delivery: status = %d, want %d", len(over), rec.Code, http.StatusRequestEntityTooLarge)
	}

	// A real delivery padded well past what GitHub sends: the steps array of a
	// long job is the part that grows, and it is still nowhere near the cap.
	steps := make([]map[string]any, 500)
	for i := range steps {
		steps[i] = map[string]any{"number": i + 1, "name": fmt.Sprintf("Step %d of a very long job with a descriptive name", i+1), "status": "completed", "conclusion": "success"}
	}
	long := jobEvent{Action: "completed", JobID: 1001, RunID: 77, Labels: []string{"self-hosted", "linux"}, Conclusion: "success", Steps: steps}
	if n := len(long.body()); n > maxWebhookBody/4 {
		t.Fatalf("the fixture is %d bytes; it is meant to be a long job, well inside the cap", n)
	}
	if rec := h.deliverJob(long); rec.Code == http.StatusRequestEntityTooLarge || rec.Code >= 500 {
		t.Fatalf("a real workflow_job delivery for a 500-step job: status = %d; it must be accepted, not refused as too large", rec.Code)
	}
}

// A run's number was saved only on the job that looked it up: a sibling that
// found it already recorded used it for one delivery and never wrote it down,
// so the Runners page showed "#1114" beside one job of a run and nothing
// beside the rest. Every job of the run now carries it.
func TestEveryJobOfARunKeepsTheRunsNumber(t *testing.T) {
	h := newHarness(t)
	h.fleet()
	labels := []string{"self-hosted", "linux", "x64", "demo"}

	h.deliverJob(jobEvent{Action: "queued", JobID: 7101, RunID: 7100, Name: "lint", Workflow: "CI", Labels: labels})
	first, err := h.st.GetJobByGitHubID(h.ctx, 7101)
	if err != nil {
		t.Fatal(err)
	}
	// What the one lookup of GitHub for the run's number records.
	if err := h.st.SetRunNumberForRun(h.ctx, first.Repo, 7100, 1114); err != nil {
		t.Fatal(err)
	}

	h.deliverJob(jobEvent{Action: "queued", JobID: 7102, RunID: 7100, Name: "test", Workflow: "CI", Labels: labels})
	second, err := h.st.GetJobByGitHubID(h.ctx, 7102)
	if err != nil {
		t.Fatal(err)
	}
	if second.RunNumber != 1114 {
		t.Fatalf("second job's stored run number = %d, want 1114 from its sibling", second.RunNumber)
	}
}

// completeJobRowOnly records a job as completed the way a delivery does and
// stops there, as one does when its context is cancelled between the job's
// write and the runner's.
func completeJobRowOnly(t *testing.T, h *harness, job *store.Job) {
	t.Helper()
	done := job.StartedAt.Add(10 * time.Second)
	update := *job
	update.State, update.Conclusion, update.CompletedAt = store.JobCompleted, "success", &done
	if _, _, err := h.st.ApplyJob(h.ctx, &update); err != nil {
		t.Fatalf("ApplyJob: %v", err)
	}
}

// A completion whose runner release was lost left a reusable runner busy on a
// job that was over, for good: every later start on it was refused because it
// had a job, every later completion because it was not that job, and nothing
// that checks jobs against GitHub looks at a completed one again. The recovery
// sweep puts it back to idle, once.
func TestARunnerHeldByACompletedJobIsReleasedByTheRecoverySweep(t *testing.T) {
	h := newHarness(t)
	_, pool, host := h.fleet()
	pool.Ephemeral = false
	if err := h.st.UpdatePool(h.ctx, pool); err != nil {
		t.Fatalf("UpdatePool: %v", err)
	}
	labels := []string{"self-hosted", "linux", "x64", "demo"}
	job, runner := startJobOnRunner(t, h, host.ID, 6020, labels)
	completeJobRowOnly(t, h, job)
	if held := h.runnerByID(t, runner.ID); held.State != store.RunnerBusy || held.CurrentJobID != job.ID {
		t.Fatalf("before the sweep the runner is %q on %q; the test needs it busy on %q", held.State, held.CurrentJobID, job.ID)
	}

	h.c.releaseRunnersOfCompletedJobs(h.ctx)
	released := h.runnerByID(t, runner.ID)
	if released.State != store.RunnerIdle || released.CurrentJobID != "" || released.JobsHandled != 1 {
		t.Fatalf("after the sweep the runner is state %q, current job %q, jobs %d; want idle, none, 1",
			released.State, released.CurrentJobID, released.JobsHandled)
	}
	if h.hasTaskOfKind(host.ID, agent.TaskRemoveRunner) {
		t.Fatal("the sweep queued removal of a reusable runner")
	}

	// The next job starts on it as on any idle runner.
	h.deliverJob(jobEvent{Action: "queued", JobID: 6021, Name: "test", Workflow: "CI", Labels: labels})
	h.deliverJob(jobEvent{Action: "in_progress", JobID: 6021, Name: "test", Workflow: "CI", Labels: labels, RunnerName: runner.Name})
	next, err := h.st.GetJobByGitHubID(h.ctx, 6021)
	if err != nil {
		t.Fatalf("GetJobByGitHubID: %v", err)
	}
	if busy := h.runnerByID(t, runner.ID); busy.State != store.RunnerBusy || busy.CurrentJobID != next.ID {
		t.Fatalf("the next job did not take the runner: state %q, current job %q", busy.State, busy.CurrentJobID)
	}

	// A second sweep finds nothing to do.
	h.c.releaseRunnersOfCompletedJobs(h.ctx)
	if again := h.runnerByID(t, runner.ID); again.CurrentJobID != next.ID || again.JobsHandled != 1 {
		t.Fatalf("a second sweep moved the runner: current job %q, jobs %d", again.CurrentJobID, again.JobsHandled)
	}
}

// The runner held by a finished job went on taking jobs, and the start of the
// one it is running was refused because it still had the finished one. The
// sweep releases it and starts it on that job, as GitHub's start would have:
// left idle, a runner at work could be handed another job or drained.
func TestARunnerReleasedByTheRecoverySweepIsBusyOnTheJobItIsRunning(t *testing.T) {
	h := newHarness(t)
	_, pool, host := h.fleet()
	pool.Ephemeral = false
	if err := h.st.UpdatePool(h.ctx, pool); err != nil {
		t.Fatalf("UpdatePool: %v", err)
	}
	labels := []string{"self-hosted", "linux", "x64", "demo"}
	job, runner := startJobOnRunner(t, h, host.ID, 6024, labels)
	completeJobRowOnly(t, h, job)
	h.deliverJob(jobEvent{Action: "queued", JobID: 6025, Name: "test", Workflow: "CI", Labels: labels})
	h.deliverJob(jobEvent{Action: "in_progress", JobID: 6025, Name: "test", Workflow: "CI", Labels: labels, RunnerName: runner.Name})
	next, err := h.st.GetJobByGitHubID(h.ctx, 6025)
	if err != nil {
		t.Fatalf("GetJobByGitHubID: %v", err)
	}
	if held := h.runnerByID(t, runner.ID); held.CurrentJobID != job.ID || next.State != store.JobInProgress || next.RunnerID != runner.ID {
		t.Fatalf("before the sweep the runner is on %q and the next job %q on %q; the test needs the runner held by %q while the next job runs on it",
			held.CurrentJobID, next.State, next.RunnerID, job.ID)
	}

	h.c.releaseRunnersOfCompletedJobs(h.ctx)
	resumed := h.runnerByID(t, runner.ID)
	if resumed.State != store.RunnerBusy || resumed.CurrentJobID != next.ID || resumed.JobsHandled != 1 {
		t.Fatalf("after the sweep the runner is state %q, current job %q, jobs %d; want busy, %q, 1",
			resumed.State, resumed.CurrentJobID, resumed.JobsHandled, next.ID)
	}
}

// A runner runs one job at a time, so when it is released and more than one
// in-progress row names it (the completion of the others was lost too), the
// job that started last is the one it has now. Queue order says nothing about
// start order: a job that waited longer for a runner was queued first and
// started last, and picking by queue time would hand the runner a job that
// had finished, which refuses the real job's completion until recovery settles it.
func TestAReleasedRunnerIsStartedOnTheJobThatStartedLastNotTheOneQueuedLast(t *testing.T) {
	h := newHarness(t)
	_, pool, host := h.fleet()
	pool.Ephemeral = false
	if err := h.st.UpdatePool(h.ctx, pool); err != nil {
		t.Fatalf("UpdatePool: %v", err)
	}
	labels := []string{"self-hosted", "linux", "x64", "demo"}
	held, runner := startJobOnRunner(t, h, host.ID, 6026, labels)
	completeJobRowOnly(t, h, held)

	// Both started after the held job did: a row that started before it is
	// not one the runner can still be running, and is never resumed.
	base := *held.StartedAt
	for _, j := range []struct {
		ghID            int64
		name            string
		queued, started time.Time
	}{
		{6027, "running", base.Add(-30 * time.Minute), base.Add(20 * time.Minute)},
		{6028, "finished", base.Add(-20 * time.Minute), base.Add(time.Minute)},
	} {
		started := j.started
		if _, _, err := h.st.ApplyJob(h.ctx, &store.Job{
			GitHubJobID: j.ghID, Repo: held.Repo, Workflow: "CI", JobName: j.name, Labels: store.StringSlice(labels),
			State: store.JobInProgress, QueuedAt: j.queued, StartedAt: &started, Matched: true, PoolID: pool.ID, RunnerID: runner.ID,
		}); err != nil {
			t.Fatalf("ApplyJob %s: %v", j.name, err)
		}
	}
	running, err := h.st.GetJobByGitHubID(h.ctx, 6027)
	if err != nil {
		t.Fatalf("GetJobByGitHubID: %v", err)
	}

	h.c.releaseRunnersOfCompletedJobs(h.ctx)
	got := h.runnerByID(t, runner.ID)
	if got.State != store.RunnerBusy || got.CurrentJobID != running.ID {
		t.Fatalf("after the sweep the runner is state %q on job %q; want busy on %q, the job that started last",
			got.State, got.CurrentJobID, running.ID)
	}
}

// A runner runs one job at a time, so an in-progress row that started before
// the job the runner has just finished is not a job it is running: it ended
// before that one began and its completion was lost. Started on it, an idle
// runner read busy until job recovery settled the stale row with GitHub, and
// the start of the next real job was refused in the meantime and never linked.
func TestAReleasedRunnerIsNotStartedOnAJobThatStartedBeforeTheOneItFinished(t *testing.T) {
	h := newHarness(t)
	_, pool, host := h.fleet()
	pool.Ephemeral = false
	if err := h.st.UpdatePool(h.ctx, pool); err != nil {
		t.Fatalf("UpdatePool: %v", err)
	}
	labels := []string{"self-hosted", "linux", "x64", "demo"}
	held, runner := startJobOnRunner(t, h, host.ID, 6040, labels)
	completeJobRowOnly(t, h, held)
	earlier := held.StartedAt.Add(-10 * time.Minute)
	if _, _, err := h.st.ApplyJob(h.ctx, &store.Job{
		GitHubJobID: 6041, Repo: held.Repo, Workflow: "CI", JobName: "lost", Labels: store.StringSlice(labels),
		State: store.JobInProgress, QueuedAt: earlier.Add(-time.Minute), StartedAt: &earlier, Matched: true, PoolID: pool.ID, RunnerID: runner.ID,
	}); err != nil {
		t.Fatalf("ApplyJob: %v", err)
	}

	h.c.releaseRunnersOfCompletedJobs(h.ctx)
	if got := h.runnerByID(t, runner.ID); got.State != store.RunnerIdle || got.CurrentJobID != "" {
		t.Fatalf("after the sweep the runner is state %q on job %q; want idle, none: the only in-progress job started before the one it finished",
			got.State, got.CurrentJobID)
	}

	h.deliverJob(jobEvent{Action: "queued", JobID: 6042, Name: "test", Workflow: "CI", Labels: labels})
	h.deliverJob(jobEvent{Action: "in_progress", JobID: 6042, Name: "test", Workflow: "CI", Labels: labels, RunnerName: runner.Name})
	next, err := h.st.GetJobByGitHubID(h.ctx, 6042)
	if err != nil {
		t.Fatalf("GetJobByGitHubID: %v", err)
	}
	if busy := h.runnerByID(t, runner.ID); busy.State != store.RunnerBusy || busy.CurrentJobID != next.ID {
		t.Fatalf("the next job did not take the runner: state %q, current job %q", busy.State, busy.CurrentJobID)
	}
}

// A row that started while the finished job ran is stale as well, and is
// resumed all the same. The end of the finished job is too fine a line to rule
// a job out on: the next one starts within a second or two of it, GitHub's
// times are whole seconds, and a completion with no time in it carries this
// controller's clock. Ruling a real job out calls a working runner idle, where
// it can be drained under its job; resuming a stale one calls an idle runner
// busy until job recovery settles the row. This holds the choice in place.
func TestAReleasedRunnerIsStillStartedOnAJobThatStartedWhileTheFinishedOneRan(t *testing.T) {
	h := newHarness(t)
	_, pool, host := h.fleet()
	pool.Ephemeral = false
	if err := h.st.UpdatePool(h.ctx, pool); err != nil {
		t.Fatalf("UpdatePool: %v", err)
	}
	labels := []string{"self-hosted", "linux", "x64", "demo"}
	held, runner := startJobOnRunner(t, h, host.ID, 6050, labels)
	completeJobRowOnly(t, h, held) // ends it ten seconds in
	during := held.StartedAt.Add(5 * time.Second)
	if _, _, err := h.st.ApplyJob(h.ctx, &store.Job{
		GitHubJobID: 6051, Repo: held.Repo, Workflow: "CI", JobName: "next", Labels: store.StringSlice(labels),
		State: store.JobInProgress, QueuedAt: during.Add(-time.Minute), StartedAt: &during, Matched: true, PoolID: pool.ID, RunnerID: runner.ID,
	}); err != nil {
		t.Fatalf("ApplyJob: %v", err)
	}
	next, err := h.st.GetJobByGitHubID(h.ctx, 6051)
	if err != nil {
		t.Fatalf("GetJobByGitHubID: %v", err)
	}

	h.c.releaseRunnersOfCompletedJobs(h.ctx)
	if got := h.runnerByID(t, runner.ID); got.State != store.RunnerBusy || got.CurrentJobID != next.ID {
		t.Fatalf("after the sweep the runner is state %q on job %q; want busy on %q", got.State, got.CurrentJobID, next.ID)
	}
}

// An ephemeral runner held the same way is finished and its workload removed,
// as the completion would have done.
func TestAnEphemeralRunnerHeldByACompletedJobIsRemovedByTheRecoverySweep(t *testing.T) {
	h := newHarness(t)
	_, _, host := h.fleet()
	labels := []string{"self-hosted", "linux", "x64", "demo"}
	job, runner := startJobOnRunner(t, h, host.ID, 6022, labels)
	completeJobRowOnly(t, h, job)

	h.c.releaseRunnersOfCompletedJobs(h.ctx)
	finished := h.runnerByID(t, runner.ID)
	if finished.State != store.RunnerRemoved || finished.CurrentJobID != "" {
		t.Fatalf("after the sweep the runner is state %q, current job %q; want removed, none", finished.State, finished.CurrentJobID)
	}
	if !h.hasTaskOfKind(host.ID, agent.TaskRemoveRunner) {
		t.Fatal("the sweep did not queue removal of the ephemeral workload")
	}
}

// GitHub hangs up on a delivery after ten seconds and the request's context is
// cancelled with it. The job's row is written by then, so the runner's release
// has to finish regardless, or the two rows disagree.
func TestARunnerReleaseOutlivesTheDeliveryThatAskedForIt(t *testing.T) {
	h := newHarness(t)
	_, pool, host := h.fleet()
	pool.Ephemeral = false
	if err := h.st.UpdatePool(h.ctx, pool); err != nil {
		t.Fatalf("UpdatePool: %v", err)
	}
	labels := []string{"self-hosted", "linux", "x64", "demo"}
	job, runner := startJobOnRunner(t, h, host.ID, 6023, labels)
	completeJobRowOnly(t, h, job)

	gone, cancel := context.WithCancel(h.ctx)
	cancel()
	h.c.releaseRunner(gone, runner.ID, job)
	if released := h.runnerByID(t, runner.ID); released.State != store.RunnerIdle || released.CurrentJobID != "" {
		t.Fatalf("a cancelled delivery left the runner state %q, current job %q; want idle, none", released.State, released.CurrentJobID)
	}
}

// GitHub gives a delivery up after ten seconds, and the request is then
// cancelled before the controller has checked its signature. That is the
// controller or the path to it being slow, not a secret that does not match, so
// it is recorded as a failure with a problem of its own: the rejected-delivery
// problem sent an operator to compare a webhook secret that was right.
func TestADeliveryCutOffBeforeItsSignatureWasCheckedIsAFailureNotARejection(t *testing.T) {
	h := newHarness(t)
	h.fleet()
	body := jobEvent{Action: "queued", JobID: 77, Repo: fixtureRepo}.body()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodPost, "/webhooks/github", bytes.NewReader(body)).WithContext(ctx)
	req.Header.Set(github.EventTypeHeader, "workflow_job")
	req.Header.Set(github.DeliveryIDHeader, "delivery-cut-off")
	req.Header.Set(github.SignatureHeader, sign(testWebhookSecret, body))
	rec := httptest.NewRecorder()
	h.c.HandleWebhook(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d: the signature was never checked, so it is not a 401", rec.Code, http.StatusServiceUnavailable)
	}
	ds, err := h.st.ListDeliveries(h.ctx, "", 10)
	if err != nil || len(ds) != 1 {
		t.Fatalf("deliveries = %v, %v; want the one that was cut off", ds, err)
	}
	if ds[0].Status != "error" || !strings.Contains(ds[0].Error, "could not read the configured installations") {
		t.Fatalf("delivery = %q %q, want an error saying the installations could not be read", ds[0].Status, ds[0].Error)
	}
	codes := h.problemCodes()
	if !contains(codes, "webhook.failed") || contains(codes, "webhook.rejected") {
		t.Fatalf("problems = %v, want webhook.failed and not webhook.rejected", codes)
	}

	// And a wrong signature is still a rejection, and only that.
	h2 := newHarness(t)
	h2.fleet()
	h2.deliver("workflow_job", body, "not-the-secret")
	codes = h2.problemCodes()
	if !contains(codes, "webhook.rejected") || contains(codes, "webhook.failed") {
		t.Fatalf("problems = %v, want webhook.rejected and not webhook.failed", codes)
	}
}
