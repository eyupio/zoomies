package controller

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eyupio/zoomies/internal/github"
	"github.com/eyupio/zoomies/internal/store"
)

// The poller is what stops a misconfigured webhook from silently ending the
// fleet's scaling. It feeds the same rows the webhook path writes.
func TestPollerDiscoversQueuedJobs(t *testing.T) {
	h := newHarness(t)
	_, pool, _ := h.fleet()
	queued := h.gh.AddQueuedJob("acme/widgets", "CI", "build", []string{"self-hosted", "linux", "x64", "demo"})

	h.c.pollOnce(h.ctx)

	job, err := h.st.GetJobByGitHubID(h.ctx, queued.ID)
	if err != nil {
		t.Fatalf("the poller did not record the queued job: %v", err)
	}
	if job.State != store.JobQueued || job.PoolID != pool.ID || !job.Matched {
		t.Fatalf("job = %+v, want it queued and matched to %s", job, pool.ID)
	}
	if !h.c.PollingOnly() {
		t.Fatal("no webhook has ever arrived, so the controller is polling-only and should say so")
	}

	// And the pass that follows creates a runner for it, exactly as the
	// webhook path would.
	if err := h.c.Reconcile(h.ctx); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if got := len(h.runners()); got != 1 {
		t.Fatalf("created %d runners for the polled job, want 1", got)
	}
}

// When webhooks are working the poller must cost nothing at all -- one local
// query and no GitHub calls -- which is what makes leaving it on by default
// defensible.
func TestPollerStandsDownWhenWebhooksAreRecent(t *testing.T) {
	h := newHarness(t)
	h.fleet()
	h.gh.AddQueuedJob("acme/widgets", "CI", "build", []string{"self-hosted", "linux", "x64", "demo"})

	// The repository is what credits the delivery to an installation, and a
	// real workflow_job delivery always carries one.
	if err := h.st.RecordDelivery(h.ctx, &store.WebhookDelivery{
		DeliveryID: "recent", Event: "workflow_job", Repo: "acme/widgets",
		Status: "accepted", ReceivedAt: time.Now(),
	}); err != nil {
		t.Fatalf("RecordDelivery: %v", err)
	}
	before := len(h.gh.Requests())

	h.c.pollOnce(h.ctx)

	if after := len(h.gh.Requests()); after != before {
		t.Fatalf("the poller made %d GitHub calls despite a webhook arriving seconds ago", after-before)
	}
	if h.c.PollingOnly() {
		t.Fatal("a delivery has arrived, so the controller is not polling-only")
	}
}

// A rejected delivery -- a mistyped webhook secret, say -- records a job for
// nobody. The poller must not take it as proof that webhooks work, or a fleet
// with the wrong secret never starts a runner and never says why.
func TestPollerKeepsGoingWhenDeliveriesAreRejected(t *testing.T) {
	h := newHarness(t)
	h.fleet()
	h.gh.AddQueuedJob("acme/widgets", "CI", "build", []string{"self-hosted", "linux", "x64", "demo"})

	if err := h.st.RecordDelivery(h.ctx, &store.WebhookDelivery{
		DeliveryID: "bad-secret", Event: "workflow_job", Status: "rejected", ReceivedAt: time.Now(),
	}); err != nil {
		t.Fatalf("RecordDelivery: %v", err)
	}
	before := len(h.gh.Requests())

	h.c.pollOnce(h.ctx)

	if after := len(h.gh.Requests()); after == before {
		t.Fatal("the poller stood down on a delivery whose signature did not verify")
	}
	if !h.c.PollingOnly() {
		t.Fatal("no delivery has verified, so the controller is still polling-only")
	}
}

// A rate-limited installation must make the poller stand down rather than
// spend the quota the webhook path's own calls need.
func TestPollerBacksOffWhenRateLimited(t *testing.T) {
	h := newHarness(t)
	inst, _, _ := h.fleet()
	reset := time.Now().Add(time.Hour)
	h.gh.SetRateLimit(5000, 0, reset)
	h.gh.SetError("/installation/repositories", 403, "API rate limit exceeded")

	h.c.pollOnce(h.ctx)

	if !h.c.githubHeld(inst.ID, time.Now()) {
		t.Fatal("the poller did not back off after GitHub reported a rate limit")
	}

	before := len(h.gh.Requests())
	h.c.pollOnce(h.ctx)
	if after := len(h.gh.Requests()); after != before {
		t.Fatalf("the poller made %d more calls while backed off", after-before)
	}
}

// A flat fifteen minutes is either most of a window wasted or most of a window
// spent rediscovering the same refusal. GitHub says when the quota returns, so
// the fixed wait is only what to do when it did not.
func TestAStandDownLastsAsLongAsGitHubAsked(t *testing.T) {
	now := time.Date(2025, 3, 4, 12, 0, 0, 0, time.UTC)
	reset := now.Add(2 * time.Minute)

	got := rateLimitHold(&github.RateLimitedError{ResetAt: reset}, now)

	// A little past the reset: resuming on the exact second races GitHub's own
	// accounting and buys another refusal.
	if !got.After(reset) {
		t.Fatalf("hold = %v; it must clear the reset at %v", got, reset)
	}
	if got.Sub(reset) > time.Minute {
		t.Fatalf("hold = %v, which is far past the reset at %v", got, reset)
	}
	if got.Sub(now) >= rateLimitBackoff {
		t.Fatalf("hold of %s is no better than the flat %s it replaces", got.Sub(now), rateLimitBackoff)
	}
}

// GitHub does not always say -- an older enterprise server, a proxy that drops
// the headers -- and the fixed wait is what that case still gets.
func TestAStandDownFallsBackToTheFixedWaitWhenGitHubSaysNothing(t *testing.T) {
	now := time.Date(2025, 3, 4, 12, 0, 0, 0, time.UTC)

	got := rateLimitHold(&github.RateLimitedError{}, now)

	if !got.Equal(now.Add(rateLimitBackoff)) {
		t.Fatalf("hold = %v, want the fixed %s", got, rateLimitBackoff)
	}
}

// A reset days away is a clock out of step or a proxy inventing a header.
// Believing it would take an installation out of service until somebody
// noticed, which is a worse failure than one more refused call.
func TestAnAbsurdResetDoesNotParkAnInstallationForEver(t *testing.T) {
	now := time.Date(2025, 3, 4, 12, 0, 0, 0, time.UTC)

	got := rateLimitHold(&github.RateLimitedError{ResetAt: now.Add(72 * time.Hour)}, now)

	if got.Sub(now) > maxRateLimitBackoff {
		t.Fatalf("hold of %s exceeds the %s cap", got.Sub(now), maxRateLimitBackoff)
	}
}

// The stamp is the only evidence that the safety net is still sweeping, so the
// thing to pin is that a sweep writes it -- the failure being designed out is a
// stamp nothing ever moves, which reads as a poller that stopped the moment the
// controller started and would make poller.stale permanent.
func TestACompletedSweepStampsWhenItFinished(t *testing.T) {
	h := newHarness(t)
	h.fleet()

	if !h.c.LastPollAt().IsZero() {
		t.Fatal("a controller that has not swept reported a last poll")
	}

	before := h.c.Now()
	h.c.pollOnce(h.ctx)
	first := h.c.LastPollAt()
	if first.Before(before) {
		t.Fatalf("a completed sweep did not stamp: LastPollAt = %v, sweep started %v", first, before)
	}

	// And it moves with each sweep, or the second one is invisible.
	h.advance(time.Minute)
	h.c.pollOnce(h.ctx)
	if !h.c.LastPollAt().After(first) {
		t.Errorf("a second sweep left the stamp at %v", first)
	}
}

// Fresh deliveries say webhooks arrive, not that every one does. GitHub gives a
// delivery up after ten seconds, and the job that delivery announced is then
// known to nobody: with others still arriving the poller used to stand down,
// and the job got no runner until webhooks went quiet, which on a busy fleet
// they never do. While deliveries are being lost the poller lists the queue
// anyway, but not on every pass, and it stands down again once they stop.
func TestPollerListsTheQueueWhileDeliveriesAreBeingLost(t *testing.T) {
	var clock atomic.Int64
	start := time.Now().UTC().Truncate(time.Second)
	clock.Store(start.UnixNano())
	now := func() time.Time { return time.Unix(0, clock.Load()).UTC() }
	h := newHarnessAt(t, now)
	h.fleet()
	labels := []string{"self-hosted", "linux", "x64", "demo"}

	deliver := func(id, status string) {
		t.Helper()
		if err := h.st.RecordDelivery(h.ctx, &store.WebhookDelivery{
			DeliveryID: id, Event: "workflow_job", Repo: "acme/widgets",
			Status: status, ReceivedAt: now(),
		}); err != nil {
			t.Fatalf("RecordDelivery: %v", err)
		}
	}
	known := func(id int64) bool {
		_, err := h.st.GetJobByGitHubID(h.ctx, id)
		return err == nil
	}

	deliver("arrived-1", "accepted")
	deliver("lost-1", "error")
	first := h.gh.AddQueuedJob("acme/widgets", "CI", "build", labels)
	h.c.pollOnce(h.ctx)
	if !known(first.ID) {
		t.Fatal("a job whose delivery was lost stayed unknown while other deliveries arrived")
	}

	// Within the spacing the queue is not listed again.
	clock.Add(int64(time.Minute))
	deliver("arrived-2", "accepted")
	second := h.gh.AddQueuedJob("acme/widgets", "CI", "test", labels)
	h.c.pollOnce(h.ctx)
	if known(second.ID) {
		t.Fatalf("the poller listed the queue again %s after it last did", time.Minute)
	}

	clock.Add(int64(lossyDiscoveryEvery))
	deliver("arrived-3", "accepted")
	h.c.pollOnce(h.ctx)
	if !known(second.ID) {
		t.Fatal("the poller did not list the queue again once the spacing had passed")
	}

	// Once no delivery has been lost for the window, fresh deliveries make
	// the poller stand down as before.
	clock.Add(int64(lossyDiscoveryWindow))
	deliver("arrived-4", "accepted")
	third := h.gh.AddQueuedJob("acme/widgets", "CI", "lint", labels)
	h.c.pollOnce(h.ctx)
	if known(third.ID) {
		t.Fatal("the poller kept listing the queue after deliveries had stopped being lost")
	}
}

// Webhooks that worked once and stopped raised nothing until the last delivery
// was pruned, a week later; jobs only started one polling interval late. The
// evidence is a job GitHub queued while this controller was listening that only
// the poller knows about.
func TestWebhooksThatStopArrivingForAnInstallationAreReported(t *testing.T) {
	h := newHarness(t)
	h.fleet()
	labels := []string{"self-hosted", "linux", "x64", "demo"}
	deliver := func(id, repo string) {
		t.Helper()
		if err := h.st.RecordDelivery(h.ctx, &store.WebhookDelivery{
			DeliveryID: id, Event: "workflow_job", Repo: repo, Status: "accepted", ReceivedAt: h.c.Now(),
		}); err != nil {
			t.Fatalf("RecordDelivery: %v", err)
		}
	}
	queue := func(name string) {
		h.gh.AddQueuedJobAt("acme/widgets", "CI", name, labels, h.c.Now())
	}
	deliver("first", "acme/widgets")

	// A quiet day is not a fault: nothing was queued, so nothing was missed.
	h.advance(24 * time.Hour)
	h.c.pollOnce(h.ctx)
	if p := h.problemOrNil("webhook.stopped"); p != nil {
		t.Fatalf("a quiet fleet was told its webhooks had stopped: %+v", p)
	}

	// The poller and the webhook race for every job, and the poller sometimes wins.
	queue("raced")
	h.c.pollOnce(h.ctx)
	deliver("second", "acme/widgets")
	h.advance(30 * time.Second)
	h.c.pollOnce(h.ctx)
	h.advance(10 * time.Minute)
	if p := h.problemOrNil("webhook.stopped"); p != nil {
		t.Fatalf("a job the poller saw first was taken for a lost webhook: %+v", p)
	}

	queue("unannounced")
	h.c.pollOnce(h.ctx)
	if p := h.problemOrNil("webhook.stopped"); p != nil {
		t.Fatalf("raised before the delivery had time to arrive: %+v", p)
	}
	h.advance(10 * time.Minute)
	// Another organisation's deliveries say nothing about this one's.
	deliver("elsewhere", "globex/anvils")
	h.c.pollOnce(h.ctx)
	p := h.problemOrNil("webhook.stopped")
	if p == nil || p.TargetKind != "installation" || !strings.Contains(p.Title, "acme") {
		t.Fatalf("problem = %+v; want one naming the installation", p)
	}
	if got, err := h.c.StoppedWebhooks(h.ctx); err != nil || len(got) != 1 || got[0] != "acme" {
		t.Errorf("the webhook check is told %v, %v; want acme", got, err)
	}

	// Deliveries that arrive and are refused are not a tunnel that is down, and
	// "nothing has arrived" beside webhook.rejected was one fault with two cures.
	if !strings.HasPrefix(p.Fix, "open the App's Advanced page") || strings.Contains(p.Detail, "nothing has arrived") {
		t.Errorf("with no delivery refused the advice is %s / %s", p.Detail, p.Fix)
	}
	if err := h.st.RecordDelivery(h.ctx, &store.WebhookDelivery{
		DeliveryID: "refused", Event: "workflow_job", Repo: "acme/widgets", Status: "rejected", ReceivedAt: h.c.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if p := h.problemOrNil("webhook.stopped"); p == nil || !strings.HasPrefix(p.Fix, "read the refused and failed deliveries") || !strings.Contains(p.Fix, "webhook secret") {
		t.Errorf("with a delivery refused the problem is %+v; want the secret named first", p)
	}

	deliver("back", "acme/widgets")
	h.c.pollOnce(h.ctx)
	if p := h.problemOrNil("webhook.stopped"); p != nil {
		t.Fatalf("still raised after a delivery arrived: %+v", p)
	}
}

// The poller wins the race for a job and the delivery lands two seconds later. The
// next sweep can be minutes off (one that walks a large organisation, a fence, a long
// poll interval), and it looks for deliveries over the last two intervals only.
func TestADeliveryIsHeardHoweverLongTheNextSweepTakes(t *testing.T) {
	h := newHarness(t)
	_, pool, _ := h.fleet()
	h.deliverJob(jobEvent{Action: "queued", JobID: 5001, Labels: pool.Labels})
	h.advance(time.Hour)
	raced := h.gh.AddQueuedJobAt("acme/widgets", "CI", "raced", pool.Labels, h.c.Now())
	h.c.pollOnce(h.ctx)
	installations, err := h.st.ListInstallations(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	// It verified against acme's secret, and is another organisation's delivery.
	h.deliverJob(jobEvent{Action: "queued", JobID: 5002, Repo: "globex/anvils", Labels: pool.Labels})
	h.advance(6 * time.Minute)
	if !h.c.WebhooksStopped(installations[0].ID) {
		t.Fatal("another organisation's delivery was taken for this one's")
	}
	h.deliverJob(jobEvent{Action: "queued", JobID: raced.ID, Labels: pool.Labels, QueuedAt: raced.QueuedAt})
	if p := h.problemOrNil("webhook.stopped"); p != nil {
		t.Errorf("the job's webhook arrived, and the problem still stands: %+v", p)
	}
}

// GitHub does not send a delivery twice, so the ones it sent while the controller
// was down for an upgrade are gone, and say nothing about the webhook.
func TestAJobQueuedWhileTheControllerWasDownIsNotALostWebhook(t *testing.T) {
	h := newHarness(t)
	h.fleet()
	if err := h.st.RecordDelivery(h.ctx, &store.WebhookDelivery{
		DeliveryID: "first", Event: "workflow_job", Repo: "acme/widgets", Status: "accepted", ReceivedAt: h.c.Now().Add(-time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	h.gh.AddQueuedJobAt("acme/widgets", "CI", "build", []string{"self-hosted", "linux", "x64", "demo"}, h.c.Now().Add(-10*time.Minute))
	h.c.pollOnce(h.ctx)
	h.advance(10 * time.Minute)
	if p := h.problemOrNil("webhook.stopped"); p != nil {
		t.Errorf("an upgrade was taken for a broken webhook: %+v", p)
	}
}
