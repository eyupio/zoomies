package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/eyupio/zoomies/internal/agent"
	"github.com/eyupio/zoomies/internal/events"
	"github.com/eyupio/zoomies/internal/github"
	"github.com/eyupio/zoomies/internal/store"
)

// maxWebhookBody caps an inbound delivery. GitHub's own limit is 25 MB, but a
// workflow_job payload is tens of kilobytes; anything approaching this is
// either not from GitHub or not something Zoomies should be parsing. The body
// is read into memory before its signature can be checked -- the repository in
// it chooses the secret -- so this is what one request on a public endpoint
// costs the controller whoever sends it, and a megabyte is still some twenty
// times the largest delivery the fleet acts on.
const maxWebhookBody = 1 << 20

// What a delivery is allowed to say about itself before its signature has been
// checked.
//
// Everything below is read off an unauthenticated request: two headers, and
// three fields of a body that is parsed before verification because the
// repository is what chooses the secret. All of it is then written down --
// a database row that is kept, a line in the log, and a frame on the event
// stream every watching browser holds in memory -- because a rejected delivery
// is worth recording. Unbounded, that is an open invitation: a megabyte of
// "repository.full_name" per request, from anyone who can reach the endpoint,
// with no credential of any kind.
//
// The real values are far smaller. A GitHub repository's full name cannot
// exceed 100 characters either side of the slash, a delivery ID is a UUID, and
// an event name and an action are single words. These leave room and still
// bound the cost.
const (
	maxDeliveryRepo   = 256
	maxDeliveryAction = 64
	maxDeliveryID     = 64
	maxDeliveryEvent  = 64
)

// probeKey is who a rejected delivery is counted against: the address it came
// from, without its port, since a prober gets a new port every connection.
func probeKey(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// clampField bounds one such value. It reports what was cut rather than
// truncating silently, so an operator reading the row sees a probe for what it
// is instead of a repository name that looks merely unfamiliar.
func clampField(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + fmt.Sprintf("... (%d bytes, truncated)", len(s))
}

// HandleWebhook is the endpoint GitHub delivers to, mounted by the API at
// config.GitHub.WebhookPath.
//
// It answers quickly on purpose. GitHub gives a webhook ten seconds before it
// records the delivery as failed, so this verifies, writes one row and returns;
// the scheduling it triggers happens on the reconcile loop, which nothing here
// waits for.
func (c *Controller) HandleWebhook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "webhook deliveries are POSTed; this endpoint accepts nothing else", http.StatusMethodNotAllowed)
		return
	}

	event := clampField(github.ParseEventType(r.Header.Get(github.EventTypeHeader)), maxDeliveryEvent)
	d := &store.WebhookDelivery{
		DeliveryID: clampField(r.Header.Get(github.DeliveryIDHeader), maxDeliveryID),
		Event:      event,
	}

	// A delivery with no signature header cannot verify, so it is refused
	// before its body is read: reading, parsing and checking a body against
	// every installation's secret is the expensive part of this handler, and
	// it is the part a probe of the endpoint would otherwise get for free.
	// The refusal is recorded through the same bounded path as a delivery
	// whose signature was wrong, so a burst of them is still visible.
	signature := r.Header.Get(github.SignatureHeader)
	if strings.TrimSpace(signature) == "" {
		c.rejectDelivery(ctx, w, r, d, event, "",
			fmt.Errorf("the delivery carries no %s header, so it cannot have come from GitHub with the webhook secret Zoomies holds", github.SignatureHeader))
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBody))
	if err != nil {
		c.recordDelivery(ctx, d, "error", fmt.Sprintf("could not read the delivery body (limit %d bytes): %v", maxWebhookBody, err))
		http.Error(w, fmt.Sprintf("the delivery body could not be read, or was larger than %d MiB", maxWebhookBody>>20), http.StatusRequestEntityTooLarge)
		return
	}

	// The envelope is read before the signature is checked, because the
	// repository is what selects the secret to check the signature with.
	// Nothing from it is acted on until the signature verifies.
	env := parseEnvelope(body)
	d.Repo, d.Action = env.Repo, env.Action

	owners := c.newDeliveryOwner()
	inst, note, err := c.verifyDelivery(ctx, body, signature, env.Repo, owners)
	if err != nil {
		if errors.Is(err, errCouldNotVerify) {
			// The signature was never checked, so this is not a refusal: the
			// request was usually gone already (GitHub gives up after ten
			// seconds) and the controller or the path to it was too slow. It is
			// a failure, recorded as one, so the problem it raises does not send
			// an operator to a webhook secret that is right.
			c.recordDelivery(ctx, d, "error", err.Error())
			c.log.Warn("could not verify a webhook delivery", "delivery", d.DeliveryID, "event", event, "repo", env.Repo, "reason", err)
			http.Error(w, "the delivery could not be checked just now; redeliver it", http.StatusServiceUnavailable)
			return
		}
		c.rejectDelivery(ctx, w, r, d, event, env.Repo, err)
		return
	}

	// A delivery that verified proves webhooks reach this controller.
	c.pollingOnly.Store(false)
	d.InstallationID = installationID(inst)

	switch {
	case github.IsPing(event):
		c.recordDelivery(ctx, d, "accepted", note)
		c.log.Info("GitHub's webhook ping arrived; deliveries can reach this controller",
			"installation", installationID(inst), "repo", env.Repo)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"message": "Zoomies received the ping; webhook delivery to this controller works",
		})
	case event == "workflow_job":
		if err := c.handleWorkflowJob(ctx, body, owners); err != nil {
			if errors.Is(err, errMalformedDelivery) {
				// A body that verified but is not a workflow_job event is
				// GitHub's problem or a mistaken sender's, not a failure on
				// this side, and a 500 would have GitHub redeliver it for
				// ever. A 400 is recorded and ends there.
				c.recordDelivery(ctx, d, "rejected", err.Error())
				c.log.Warn("rejected a workflow_job delivery that could not be read", "delivery", d.DeliveryID, "error", err)
				http.Error(w, "the delivery body is not a workflow_job event this controller can read", http.StatusBadRequest)
				return
			}
			c.recordDelivery(ctx, d, "error", err.Error())
			c.log.Error("could not apply a workflow_job delivery", "delivery", d.DeliveryID, "error", err)
			// A 500 makes GitHub's redelivery button useful: this one failed
			// on our side and is worth sending again.
			http.Error(w, "the delivery could not be processed", http.StatusInternalServerError)
			return
		}
		if err := c.enqueueRepairWebhook(ctx, inst, event, body); err != nil {
			c.recordDelivery(ctx, d, "error", err.Error())
			http.Error(w, "the repair request could not be queued", http.StatusInternalServerError)
			return
		}
		c.recordDelivery(ctx, d, "accepted", note)
		w.WriteHeader(http.StatusAccepted)
	case event == "issue_comment":
		if err := c.enqueueRepairWebhook(ctx, inst, event, body); err != nil {
			c.recordDelivery(ctx, d, "error", err.Error())
			http.Error(w, "the repair request could not be queued", http.StatusInternalServerError)
			return
		}
		c.recordDelivery(ctx, d, "accepted", note)
		w.WriteHeader(http.StatusAccepted)
	case event == "pull_request":
		if err := c.admitWatchFromPullRequestWebhook(ctx, inst, body); err != nil {
			if errors.Is(err, errMalformedDelivery) {
				c.recordDelivery(ctx, d, "rejected", err.Error())
				http.Error(w, "the delivery body is not a pull_request event this controller can read", http.StatusBadRequest)
				return
			}
			c.recordDelivery(ctx, d, "error", err.Error())
			http.Error(w, "the watched pull request could not be read", http.StatusInternalServerError)
			return
		}
		c.recordDelivery(ctx, d, "accepted", note)
		w.WriteHeader(http.StatusAccepted)
	default:
		// Zoomies acts on workflow_job, issue_comment and pull_request;
		// anything else is recorded so the delivery log explains what is
		// arriving and ignored.
		c.recordDelivery(ctx, d, "accepted", note)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"message": fmt.Sprintf("Zoomies does not act on %q events; supported events are workflow_job, issue_comment and pull_request", event),
		})
	}
}

// envelope is the part of any delivery that routes it, read before the
// signature has been checked.
type envelope struct {
	Repo           string
	Action         string
	InstallationID int64
}

func parseEnvelope(body []byte) envelope {
	var p struct {
		Action     string `json:"action"`
		Repository struct {
			FullName string `json:"full_name"`
		} `json:"repository"`
		Organization struct {
			Login string `json:"login"`
		} `json:"organization"`
		// The installation GitHub says sent this. It is read for the record
		// only: it is GitHub's numeric identifier rather than the store's, and
		// a delivery asserting which installation it belongs to would be the
		// delivery choosing its own scope. The repository decides instead.
		Installation struct {
			ID int64 `json:"id"`
		} `json:"installation"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return envelope{}
	}
	repo := p.Repository.FullName
	if repo == "" {
		// A ping for an org-wide App carries no repository, but the org is
		// enough to find the installation that should have signed it.
		repo = p.Organization.Login
	}
	return envelope{
		Repo:           clampField(repo, maxDeliveryRepo),
		Action:         clampField(strings.ToLower(strings.TrimSpace(p.Action)), maxDeliveryAction),
		InstallationID: p.Installation.ID,
	}
}

// rejectDelivery answers a delivery that could not be verified, and records it
// within bounds.
//
// A burst of these means somebody is probing the endpoint, which is why they
// are written down rather than only counted -- but written down is what costs,
// so one address gets a bounded number of them.
//
// The limit is on the rejected path alone, deliberately. GitHub sends in bursts
// from a range of addresses and a real delivery has a valid signature, so
// nothing that verifies is ever slowed by this; only something that could not
// have come from GitHub is. Rate-limiting the endpoint itself would throttle
// the deliveries the fleet scales on.
//
// The refusal is unchanged either way: what is dropped is the record, not the
// rejection.
func (c *Controller) rejectDelivery(ctx context.Context, w http.ResponseWriter, r *http.Request, d *store.WebhookDelivery, event, repo string, err error) {
	if c.webhookProbes.Allow(probeKey(r)) {
		c.recordDelivery(ctx, d, "rejected", err.Error())
		c.log.Warn("rejected a webhook delivery",
			"delivery", d.DeliveryID, "event", event, "repo", repo, "reason", err)
	} else {
		c.metrics.webhookDeliveries.WithLabelValues("rejected").Inc()
	}
	http.Error(w, "the delivery signature could not be verified", http.StatusUnauthorized)
}

// errCouldNotVerify marks a delivery whose signature was never checked because
// the controller could not read what it checks it against. It is the
// controller's own failure, not a verdict on the delivery.
var errCouldNotVerify = errors.New("could not read the configured installations to verify this delivery")

// verifyDelivery finds the secret this delivery should have been signed with
// and checks the signature in constant time (github.ValidateSignature uses
// hmac.Equal).
//
// The installation that owns the repository decides it. Only when no
// installation covers the repository at all -- which happens when a repository
// moved between organisations -- is every other configured secret tried, and
// the note that comes back says which one worked, because "your secrets are out
// of step with your installations" is a different problem from "this delivery
// was forged".
//
// The fallback is deliberately not reached when an owner exists and its secret
// fails. Every configured secret is held by somebody: on a controller serving
// two organisations, each one's GitHub admin pasted their own. Trying them all
// against a delivery that names somebody else's repository let the holder of
// one organisation's secret sign a workflow_job for another's, and be believed
// -- the job is then scheduled on the named repository's pools and a runner is
// registered in its organisation with its own App credentials. Nor did the
// wider net ever help the case it was written for: a stale secret for this
// installation cannot be recovered by matching a different installation's.
func (c *Controller) verifyDelivery(ctx context.Context, body []byte, signature, repo string, owners *deliveryOwner) (*store.Installation, string, error) {
	var firstErr error

	var owner *store.Installation
	if repo != "" {
		if inst, err := owners.of(ctx, repo); err == nil {
			owner = inst
			secret, serr := c.unsealString(inst.WebhookSecretEnc, "webhook secret for installation "+inst.ID)
			if serr != nil {
				firstErr = serr
			} else if err := github.ValidateSignature(body, signature, secret); err != nil {
				firstErr = err
			} else {
				return inst, "", nil
			}
		}
	}

	// An owner that did not verify is the end of it. Anything further would be
	// checking this delivery against a secret its own repository's installation
	// does not use.
	if owner != nil {
		if firstErr != nil {
			return nil, "", firstErr
		}
		return nil, "", fmt.Errorf("installation %s covers %q, and this delivery was not signed with its webhook secret",
			owner.ID, repo)
	}

	insts, err := c.st.ListInstallations(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("%w: %w", errCouldNotVerify, err)
	}
	tried := 0
	for _, inst := range insts {
		secret, serr := c.unsealString(inst.WebhookSecretEnc, "webhook secret for installation "+inst.ID)
		if serr != nil || secret == "" {
			continue
		}
		tried++
		if err := github.ValidateSignature(body, signature, secret); err == nil {
			return inst, fmt.Sprintf("no installation covers %q, so this delivery was verified with the webhook secret of installation %s (%s)",
				repo, inst.ID, inst.Target), nil
		}
	}

	if firstErr != nil {
		return nil, "", firstErr
	}
	if len(insts) == 0 {
		return nil, "", errors.New("this controller has no GitHub App installation configured, so it holds no webhook secret to verify deliveries with; add one on the Installations page")
	}
	return nil, "", fmt.Errorf("no installation covers %q and none of the %d configured webhook secrets verified this delivery; "+
		"check that the App's webhook secret matches the one Zoomies holds", repo, tried)
}

// installationCovering is the store's answer to which installation covers a
// repository, unless a test has put its own in the way.
func (c *Controller) installationCovering(ctx context.Context, repo string) (*store.Installation, error) {
	if c.findInstallation != nil {
		return c.findInstallation(ctx, repo)
	}
	return c.st.FindInstallationByTarget(ctx, repo)
}

// deliveryOwner remembers which installation covers a repository for the length
// of one delivery. Verifying a delivery asks, to find the secret its signature
// was made with, and applying the job asks, to say which installation it belongs
// to: the same question about the same repository a few hundred microseconds
// apart, and in a profile about 3% of a delivery for each asking.
//
// Only an answer is kept, as the poller's repoOwners keeps only an answer: an
// installation, or that none covers the repository. A lookup that failed for any
// other reason says nothing about the repository, so the next question goes to
// the store, as both always did. It is for one delivery on one goroutine, and it
// remembers one repository, because a delivery names one; a question about
// another goes to the store.
type deliveryOwner struct {
	ask     func(ctx context.Context, repo string) (*store.Installation, error)
	repo    string
	inst    *store.Installation // nil once settled means no installation covers repo
	settled bool
}

func (c *Controller) newDeliveryOwner() *deliveryOwner {
	return &deliveryOwner{ask: c.installationCovering}
}

// of is the installation covering repo, or an error wrapping store.ErrNotFound
// when none does.
func (o *deliveryOwner) of(ctx context.Context, repo string) (*store.Installation, error) {
	if o.settled && o.repo == repo {
		if o.inst == nil {
			return nil, store.ErrNotFound
		}
		return o.inst, nil
	}
	inst, err := o.ask(ctx, repo)
	switch {
	case err == nil:
		o.repo, o.inst, o.settled = repo, inst, true
	case errors.Is(err, store.ErrNotFound):
		o.repo, o.inst, o.settled = repo, nil, true
	}
	return inst, err
}

// runnerServesDelivery says whether the runner a delivery names may be linked
// to the job it describes. The delivery was verified with the secret of the
// installation that covers its repository, which says who sent it and nothing
// about whose runner it names; runner names are not secret, so without this the
// holder of one installation's secret could mark another's runners busy, or
// have them removed, by naming them.
//
// A runner belongs to its pool's installation. That is the job's installation
// in the usual case, and it needs no lookup. Failing that, the runner's
// installation may still cover the repository: a repository can be covered by an
// installation of its own and by its organisation's, the lookup prefers the
// repository's, and GitHub may hand the job to a runner of the other. A job no
// installation covers can have no runner of ours, and a runner whose pool is
// gone is nobody's.
func (c *Controller) runnerServesDelivery(ctx context.Context, r *store.Runner, pools []*store.Pool, job *store.Job) bool {
	if job.InstallationID == "" {
		return false
	}
	var owner string
	for _, p := range pools {
		if p.ID == r.PoolID {
			owner = p.InstallationID
			break
		}
	}
	switch owner {
	case "":
		return false
	case job.InstallationID:
		return true
	}
	inst, err := c.st.GetInstallation(ctx, owner)
	if err != nil {
		return false
	}
	return installationCovers(inst, job.Repo)
}

// installationCovers is the rule FindInstallationByTarget applies, for one
// installation: its target is the repository itself or the repository's owner.
func installationCovers(inst *store.Installation, repo string) bool {
	repo = strings.ToLower(repo)
	owner, _, _ := strings.Cut(repo, "/")
	target := store.NormalizeTarget(inst.Target)
	return target == repo || target == owner
}

// handleWorkflowJob is the path that actually scales the fleet.
// errMalformedDelivery marks a verified delivery whose body is not a
// workflow_job event, which is answered with a 400 rather than a 500 so that
// GitHub does not redeliver it for ever.
var errMalformedDelivery = errors.New("malformed workflow_job delivery")

func (c *Controller) handleWorkflowJob(ctx context.Context, body []byte, owners *deliveryOwner) error {
	e, err := github.ParseWorkflowJob(body)
	if err != nil {
		return fmt.Errorf("%w: %v", errMalformedDelivery, err)
	}
	return c.applyWorkflowJob(ctx, e, sourceWebhook, owners)
}

// applyWorkflowJob gives polling and webhooks the same monotonic state updates.
// owners is what the delivery has already learned about which installation
// covers its repository, or nil for a caller that has learned nothing.
func (c *Controller) applyWorkflowJob(ctx context.Context, e *github.WorkflowJobEvent, source string, owners *deliveryOwner) error {
	job := e.ToJob()
	if owners == nil {
		owners = c.newDeliveryOwner()
	}

	// Which installation owns this work is the job's repository's question,
	// not the delivery's. Verification deliberately falls back to any secret
	// that answers, so the installation that signed a delivery may be one that
	// has nothing to do with the repository named in it; scoping the job by
	// that would mint runners in the wrong GitHub target. A repository no
	// installation covers is recorded with none, and the eligibility rule says
	// so rather than the delivery being rejected.
	if owner, err := owners.of(ctx, job.Repo); err == nil {
		job.InstallationID = owner.ID
	} else if !errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("resolving the installation covering %s: %w", job.Repo, err)
	}

	// Which pool claims this job is decided here rather than at reconcile time
	// so that "no pool wants this job" is visible on the Jobs page the moment
	// it arrives, instead of only in a scheduler decision nobody is watching.
	//
	// Only what a claim reads of each pool is read, and the pools are used for
	// nothing else here but naming a job's pool, in the frame published for it
	// and in the histogram's labels: see ListPoolsForClaim.
	claimable, err := c.st.ListPoolsForClaim(ctx)
	if err != nil {
		return fmt.Errorf("listing pools to match job %d: %w", e.JobID, err)
	}
	// The class comes first, because the claim below is made for it: a job sent
	// to the large pool has to be claimed by the large pool at the door, or its
	// row names one pool and the scheduler feeds another.
	classing := c.sizeOnArrival(ctx, job, claimable)
	if p := c.bestPool(claimable, job); p != nil {
		job.PoolID = p.ID
		job.Matched = true
	}

	var runner *store.Runner
	if e.RunnerName != "" {
		if r, err := c.st.GetRunnerByName(ctx, e.RunnerName); err == nil {
			if c.runnerServesDelivery(ctx, r, claimable, job) {
				job.RunnerID = r.ID
				runner = r
				// A pool switched off after its runner took the job claims
				// nothing any more, and it is still the pool that ran it.
				if job.PoolID == "" {
					job.PoolID, job.Matched = r.PoolID, true
				}
			} else {
				c.log.Warn("a delivery names a runner that does not belong to the installation covering its repository; the runner was left alone",
					"runner", r.ID, "pool", r.PoolID, "repo", job.Repo, "job", e.JobID, "installation", job.InstallationID)
			}
		}
	}

	saved, change, err := c.st.ApplyJob(ctx, job)
	if err != nil {
		return fmt.Errorf("recording job %d: %w", e.JobID, err)
	}
	saved = c.stampSize(ctx, saved, classing)
	if saved.RunNumber == 0 && saved.GitHubRunID > 0 {
		if n, err := c.st.RunNumberForRun(ctx, saved.GitHubRunID); err == nil {
			c.recordRunNumber(ctx, saved, n)
		}
	}
	// A recovery response may omit runner_name even though the earlier
	// in-progress event linked this job. Use the durable link as the fallback,
	// or a completed job can still miss its runner cleanup. The row is found by
	// job id alone, so the link is held to the rule a named runner is.
	if runner == nil && saved.RunnerID != "" {
		if r, err := c.st.GetRunner(ctx, saved.RunnerID); err == nil && c.runnerServesDelivery(ctx, r, claimable, job) {
			runner = r
		}
	}
	if change.Created || change.StateChanged {
		c.placementVersion.Add(1)
		c.placement.Store(nil)
	}
	c.recordJobChange(ctx, saved, change, source, runner)
	if saved.StartedAt != nil && (change.Created || change.StateChanged) && change.PreviousState != store.JobInProgress {
		poolName, backendName := UnmatchedPool, "unknown"
		if p := poolIn(claimable, saved.PoolID); p != nil {
			poolName, backendName = p.Name, string(p.Backend)
		} else if saved.PoolID != "" {
			if p, e := c.st.GetPool(ctx, saved.PoolID); e == nil {
				poolName, backendName = p.Name, string(p.Backend)
			}
		}
		observeDuration(c.metrics.queuedToStarted, poolName, backendName, saved.QueuedAt, *saved.StartedAt)
	}

	if runner != nil {
		switch saved.State {
		case store.JobInProgress:
			// GitHub's start is authoritative, like its completion below: it
			// means the runner registered and took the job, whatever the row
			// still says. Linked and taken busy in one statement, because the
			// runner read at the top of this handler is already several writes
			// old by the time it gets here -- long enough for the agent's
			// create result to land in between and for a check made against
			// that copy to refuse provisioning -> busy on a row that had since
			// reached registering.
			started, changed, err := c.st.StartRunnerJob(ctx, runner.ID, saved.ID,
				fmt.Sprintf("running %s / %s", saved.Workflow, saved.JobName))
			if err != nil {
				c.log.Warn("could not start a runner on the job GitHub says is running on it",
					"runner", runner.ID, "job", saved.ID, "error", err)
			} else if changed {
				c.observeRunnerReady(ctx, started)
				c.publishRunner(ctx, events.KindRunnerUpdated, started)
			}
		case store.JobCompleted:
			// GitHub's completion is authoritative. An ephemeral runner normally
			// exits and is reported gone by its agent, but relying on that second
			// observation alone leaves the row busy forever when one report is
			// missed. Release it atomically and explicitly remove its workload.
			c.releaseRunner(ctx, runner.ID, saved)
			if change.Created || change.StateChanged {
				c.observeJobCompletion(saved)
			}
		}
	} else if saved.State == store.JobCompleted && (change.Created || change.StateChanged) {
		c.observeJobCompletion(saved)
	}

	// Run metadata and cancellation verification can wait; the job event cannot.
	if saved.GitHubRunID > 0 && saved.InstallationID != "" && (saved.RunNumber == 0 || saved.State == store.JobCompleted && saved.Conclusion == "cancelled") {
		if err := c.st.QueueEnrichment(ctx, "job", saved.ID); err != nil {
			return err
		}
	}

	if !saved.Matched && saved.State == store.JobQueued && !hostedJob(saved.Labels) {
		// Not a warning: next to another runner provider this is every one of
		// its jobs. The problems drawer says so once the job has waited long
		// enough to mean something.
		c.log.Info("no enabled pool here claims a queued job; if it is meant for this fleet, its labels match no pool",
			"job", saved.ID, "repo", saved.Repo, "labels", strings.Join(saved.Labels, ","))
	}

	c.publishJobIn(ctx, saved, claimable)
	// Wake the reconcile loop rather than scheduling inline: GitHub is holding
	// this connection open, and a reconcile can take as long as GitHub's API
	// does to answer.
	c.Nudge()
	return nil
}

// recordRunNumber writes a run's number to every job of the run that lacks
// one, the job in hand included.
func (c *Controller) recordRunNumber(ctx context.Context, saved *store.Job, n int64) {
	saved.RunNumber = n
	if err := c.st.SetRunNumberForRun(ctx, saved.Repo, saved.GitHubRunID, n); err != nil {
		c.log.Warn("could not record a workflow run's number on its jobs",
			"job", saved.ID, "run", saved.GitHubRunID, "error", err)
	}
}

// observeJobCompletion feeds the histograms the Overview's percentiles and the
// Prometheus endpoint are built from.
func (c *Controller) observeJobCompletion(j *store.Job) {
	pool := c.poolLabel(j.PoolID)
	conclusion := j.Conclusion
	if conclusion == "" {
		conclusion = "unknown"
	}
	c.metrics.jobsTotal.WithLabelValues(pool, conclusion).Inc()
	// The fleet's own half is counted when the fault is recorded, which
	// happens before GitHub closes the job and sometimes long before. Counting
	// it again here would double every runner that died mid-job.
	if j.WorkflowFailed() {
		c.metrics.jobFailures.WithLabelValues(pool, store.FaultDomainWorkflow, "").Inc()
	}
	// From the stamps, not Job.QueueWait and Job.Duration: those correct a job
	// cancelled in the queue, and these series would step on the upgrade that did.
	if j.StartedAt != nil {
		if w := j.StartedAt.Sub(j.QueuedAt); w > 0 {
			c.metrics.queueWait.Observe(w.Seconds())
		}
		if j.CompletedAt != nil && j.CompletedAt.After(*j.StartedAt) {
			c.metrics.jobDuration.Observe(j.CompletedAt.Sub(*j.StartedAt).Seconds())
		}
	}
	// Recorded once, when the job ends, because the counters only climb while
	// it runs; observing every sample would count the same job repeatedly.
	if share, ok := j.Throttled(); ok {
		c.metrics.jobCPUThrottled.WithLabelValues(pool).Observe(share)
	}
}

// recordDelivery writes one delivery down and tells the UI about it. Every
// delivery is recorded, accepted or not: a run of rejections is how an
// operator sees that something is probing the endpoint or that a secret has
// drifted.
//
// errMsg doubles as a note on an accepted delivery -- the store has one free
// text column and "this verified against a different installation's secret" is
// exactly the sort of thing the delivery log exists to say.
func (c *Controller) recordDelivery(ctx context.Context, d *store.WebhookDelivery, status, errMsg string) {
	d.Status = status
	d.Error = errMsg
	if d.ReceivedAt.IsZero() {
		d.ReceivedAt = c.Now()
	}
	// The request's context is cancelled the moment the response is written,
	// which must not take the row with it.
	if err := c.st.RecordDelivery(context.WithoutCancel(ctx), d); err != nil {
		c.log.Error("could not record a webhook delivery", "delivery", d.DeliveryID, "error", err)
	}
	if status == "accepted" && d.Repo != "" {
		c.noteDelivered(context.WithoutCancel(ctx), d.Repo)
	}
	c.metrics.webhookDeliveries.WithLabelValues(status).Inc()
	c.publish(events.KindWebhook, "webhook:"+d.ID, d)
}

func installationID(inst *store.Installation) string {
	if inst == nil {
		return ""
	}
	return inst.ID
}

// writeJSON is the one response helper this package needs; the API package has
// its own for everything else.
func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// releaseRunnerTimeout bounds the release once it no longer ends with the
// delivery that asked for it.
const releaseRunnerTimeout = 30 * time.Second

// releaseRunner takes a runner off a job GitHub says has finished: a reusable
// runner goes back to idle, an ephemeral one is finished and its workload
// removed. It is idempotent, so the delivery and the recovery sweep may both
// call it for the same job.
//
// By the time it runs the job's row already says completed, so this write is
// the second half of a fact whose first half is committed. It must not be
// cancelled with the delivery: GitHub hangs up on a delivery after ten seconds,
// which cancels the request's context, and on a busy database that happens
// between the two writes. The runner then stayed busy on a job that was over.
func (c *Controller) releaseRunner(ctx context.Context, runnerID string, j *store.Job) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseRunnerTimeout)
	defer cancel()
	finished, changed, err := c.st.CompleteRunnerJob(ctx, runnerID, j.ID, "finished "+j.JobName)
	if err != nil {
		c.log.Warn("could not release a runner from its completed job",
			"runner", runnerID, "job", j.ID, "error", err)
		return
	}
	if !changed {
		return
	}
	c.publishRunner(ctx, events.KindRunnerUpdated, finished)
	if finished.Ephemeral {
		c.enqueueLifecycle(ctx, finished.HostID, agent.Task{
			Kind: agent.TaskRemoveRunner, RunnerID: finished.ID,
			Backend: c.backendKind(ctx, finished, nil),
		})
		c.Nudge()
		return
	}
	c.resumeRunnerJob(ctx, finished, j)
}

// resumeRunnerJob takes a reusable runner just released busy again on the job
// GitHub already says it is running, if there is one.
//
// While the runner was held by a finished job it went on taking jobs, and the
// start of each one was refused because the runner already had a job. The job
// row kept its side of the link, so once the runner is released it is found
// from there and started as GitHub's own start would have started it. Without
// this the runner would read idle while it works, until job recovery re-checked
// that job against GitHub.
//
// done is the job the runner was just released from. A runner runs one job at
// a time, so an in-progress row that started before done did is not running:
// it ended before done began and its completion was lost. Started on it, an
// idle runner would read busy and refuse the start of its next real job until
// job recovery settled the stale row with GitHub.
func (c *Controller) resumeRunnerJob(ctx context.Context, r *store.Runner, done *store.Job) {
	running, err := c.st.ListRunningJobsForRunner(ctx, r.ID)
	if err != nil {
		c.log.Warn("could not look for the job a released runner is running",
			"runner", r.ID, "error", err)
		return
	}
	// Only a start time that is known and earlier rules a row out: one with
	// no start time says nothing either way, and is kept as before.
	//
	// The line is the start of done and not its end, though a row that started
	// while done ran is stale too. The two mistakes do not cost the same. A
	// stale row resumed leaves an idle runner reading busy until job recovery
	// settles the row, which hurts nobody. A real job ruled out leaves a working
	// runner reading idle, where it can be drained or removed under its job.
	// GitHub's times are whole seconds, the next job starts within a second or
	// two of the last one ending, and a completion with no time in it is
	// stamped with this controller's clock, so the end of done is not a line
	// this can be sure a real job is on the right side of. Its start is, by the
	// whole length of the job.
	if done.StartedAt != nil {
		running = slices.DeleteFunc(running, func(j *store.Job) bool {
			return j.StartedAt != nil && j.StartedAt.Before(*done.StartedAt)
		})
	}
	if len(running) == 0 {
		return
	}
	// A runner runs one job at a time, so the one that started last is the one
	// it has now, and any earlier one is left for job recovery to settle with
	// GitHub. The rows come in queue order, which is not start order (a job
	// that waited longest is queued first and starts last), so queue order only
	// breaks a tie, and a row with no start time counts as the earliest.
	startedAt := func(j *store.Job) time.Time {
		if j.StartedAt == nil {
			return time.Time{}
		}
		return *j.StartedAt
	}
	j := running[0]
	for _, next := range running[1:] {
		if !startedAt(next).Before(startedAt(j)) {
			j = next
		}
	}
	started, changed, err := c.st.StartRunnerJob(ctx, r.ID, j.ID,
		fmt.Sprintf("running %s / %s", j.Workflow, j.JobName))
	if err != nil {
		c.log.Warn("could not start a released runner on the job GitHub says is running on it",
			"runner", r.ID, "job", j.ID, "error", err)
		return
	}
	if changed {
		c.log.Info("a released runner is busy again on the job it is running",
			"runner", r.ID, "job", j.ID)
		c.publishRunner(ctx, events.KindRunnerUpdated, started)
	}
}
