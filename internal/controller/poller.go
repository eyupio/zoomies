package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/eyupio/zoomies/internal/github"
	"github.com/eyupio/zoomies/internal/store"
)

// rateLimitBackoff is how long to stand down from an installation when GitHub
// says it is out of quota and does not say when that ends. Polling and reaping
// are background paths; spending the last of an installation's quota on them
// would take the webhook path's own API calls -- minting JIT configs -- down
// with it.
const rateLimitBackoff = 15 * time.Minute

const (
	// rateLimitSlack is added to a reset GitHub named. Resuming on the exact
	// second races its own accounting and buys another refusal, which costs
	// the call and starts the wait again.
	rateLimitSlack = 5 * time.Second

	// maxRateLimitBackoff caps a stand-down however far away the reset says it
	// is. GitHub's primary window is an hour, so anything beyond that is a
	// clock out of step or a proxy inventing a header -- and taking an
	// installation out of service for a day on either would be a far worse
	// failure than one more refused call.
	maxRateLimitBackoff = time.Hour
)

// rateLimitHold is when an installation refused for quota may be used again.
//
// GitHub sends the answer on the response, so the fixed backoff is only what
// to do when it did not: waiting a flat fifteen minutes for a quota that came
// back in two wastes the difference on every sweep, and for one that comes
// back in fifty spends the rest of the window discovering that again.
func rateLimitHold(err error, now time.Time) time.Time {
	until, ok := github.RetryAfterRateLimit(err, now)
	if !ok {
		return now.Add(rateLimitBackoff)
	}
	until = until.Add(rateLimitSlack)
	if capped := now.Add(maxRateLimitBackoff); until.After(capped) {
		return capped
	}
	return until
}

// pollLoop is the webhook fallback.
//
// A controller behind NAT, or one whose webhook secret was mistyped, would
// otherwise stop scaling silently, and a fleet that has quietly stopped
// scaling looks exactly like a quiet fleet.
func (c *Controller) pollLoop(ctx context.Context) {
	if !c.cfg().GitHub.PollFallback {
		c.log.Info("the fallback poller is off; scaling depends entirely on webhooks reaching this controller")
		return
	}
	interval := c.pollInterval()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// The poller exists to find work this fleet should run. A fenced
			// fleet is not going to run any, and sweeping would spend the
			// installation's GitHub quota to learn something it cannot act on.
			if !c.Fenced().Fenced {
				c.discoverJobs(ctx)
				c.polls.Add(1)
			}
		case <-c.pollSettingsChanged:
			// github.poll_interval is a runtime setting. The timer was built
			// from the old value, so it is rebuilt here rather than left to
			// fire once more on the old interval.
		}
		if d := c.pollInterval(); d != interval {
			interval = d
			ticker.Reset(d)
		}
	}
}

// lossyDiscoveryWindow is how recent a lost delivery makes the poller list the
// queue of installations whose deliveries are otherwise arriving, and
// lossyDiscoveryEvery how often it does so while that lasts.
const (
	lossyDiscoveryWindow = 5 * time.Minute
	lossyDiscoveryEvery  = 2 * time.Minute
)

func (c *Controller) pollInterval() time.Duration {
	if d := c.cfg().GitHub.PollInterval; d > 0 {
		return d
	}
	return 30 * time.Second
}

// pollOnce lists unfinished jobs for every installation and records what it
// finds.
//
// Queue discovery skips installations with recent webhooks. Known unfinished
// jobs are checked separately in bounded pages so a missing completion cannot
// be hidden by unrelated deliveries, including jobs hosted elsewhere.
func (c *Controller) pollOnce(ctx context.Context) {
	c.reconcileKnownJobs(ctx, c.Now())
	c.discoverJobs(ctx)
}

func (c *Controller) discoverJobs(ctx context.Context) {
	now := c.Now()

	// Accepted deliveries only: one that was rejected recorded a job for
	// nobody, and a run of them is the mistyped-secret case this poller is
	// the safety net for.
	//
	// The fleet-wide answer is only used to say whether a webhook has ever
	// arrived, which the Overview reports about the deployment rather than
	// about any one installation. What to poll is decided per installation
	// below.
	last, err := c.st.LastAcceptedDeliveryAt(ctx)
	if err != nil {
		c.log.Error("could not tell when the last webhook arrived", "error", err)
		return
	}
	c.pollingOnly.Store(last.IsZero())

	fresh, err := c.st.InstallationsFreshSince(ctx, now.Add(-2*c.pollInterval()))
	if err != nil {
		c.log.Error("could not tell which installations webhooks are arriving for", "error", err)
		return
	}

	// Fresh deliveries say webhooks arrive, not that all of them do. When one
	// was lost in the last few minutes (a delivery GitHub gave up on is
	// recorded as refused or failed), the job it announced is known to nobody
	// here, and a queued job nobody knows gets no runner until webhooks go
	// quiet. So while deliveries are being lost the queue is listed for the
	// fresh installations too, at most once every lossyDiscoveryEvery.
	lossy := false
	if lost, lostErr := c.st.LastLostDeliveryAt(ctx); lostErr == nil && !lost.IsZero() && now.Sub(lost) < lossyDiscoveryWindow {
		if last := c.lossyDiscoveryAt.Load(); last == 0 || now.Sub(time.Unix(0, last)) >= lossyDiscoveryEvery {
			lossy = true
			c.lossyDiscoveryAt.Store(now.UnixNano())
		}
	}

	insts, err := c.st.ListInstallations(ctx)
	if err != nil {
		c.log.Error("could not list installations to poll", "error", err)
		return
	}

	found, changed := 0, 0
	for _, inst := range insts {
		if ctx.Err() != nil {
			return
		}
		if fresh[inst.ID] {
			c.unannounced.Delete(inst.ID)
		}
		if IsDemoID(inst.ID) {
			// The demo fixtures are already in the database; there is nothing
			// to poll for, and trying would log a credential failure on every
			// tick of a demo instance.
			continue
		}
		if c.githubHeld(inst.ID, now) {
			continue
		}
		// Skip discovery for this installation when its deliveries are fresh.
		// Known job reconciliation above remains independent of that signal.
		if fresh[inst.ID] && !lossy {
			continue
		}
		client, err := c.clients.get(ctx, inst)
		if err != nil {
			c.log.Warn("skipping an installation while polling", "installation", inst.ID, "error", err)
			continue
		}
		jobs, err := client.ListQueuedJobs(ctx)
		c.observeGitHub(inst.ID, err)
		if err != nil {
			if errors.Is(err, github.ErrRateLimited) {
				// Hold this installation only. Its quota is its own, and the
				// sweep abandoning the rest would let one organisation out of
				// quota stop every other one from scaling.
				c.holdRateLimited(inst.ID, err, c.Now(), "polling for queued jobs")
			} else {
				c.log.Warn("could not poll for queued jobs", "installation", inst.ID, "error", err)
			}
			if len(jobs) == 0 {
				continue
			}
		}
		// Waiting and running both: "found" is what the listing held, and
		// "changed" the part of it still waiting for a runner.
		found += len(jobs)
		n, err := c.ingestQueuedJobs(ctx, inst, jobs)
		if err != nil {
			c.log.Error("could not record polled jobs", "installation", inst.ID, "error", err)
			continue
		}
		changed += n
	}

	if found > 0 {
		c.log.Debug("polled GitHub for unfinished jobs", "found", found, "new_or_changed", changed)
	}
	if lossy {
		c.log.Info("listed GitHub's queue while deliveries are being lost", "found", found, "new_or_changed", changed)
	}
	if changed > 0 {
		c.Nudge()
	}

	// Stamped here, at the end, rather than in the loop that calls this: what
	// an operator wants to know is when the poller last got all the way round,
	// and a sweep that returned early because it could not read its own
	// database did not. The early returns above deliberately leave the stamp
	// where it was, so the interval keeps growing and poller.stale fires.
	c.lastPollAt.Store(c.Now().UnixNano())
}

// ingestQueuedJobs folds polled jobs into the same rows the webhook path
// writes, so both paths feed one scheduler and one history.
//
// A job is attributed to the installation covering its repository, resolved
// the same way the webhook path resolves it, rather than to the installation
// this poll happened to come from. The two are usually the same and are not
// always: an organisation installation and a repository one can both cover a
// repository, and if each path picked its own answer the job's installation
// would flip with every delivery. The polled installation is the fallback,
// because it did report the job.
//
// The count returned is of jobs left waiting, which is what the caller wakes
// the scheduler for. A job found already running is handed to
// ingestStartedJob, which wakes it itself.
func (c *Controller) ingestQueuedJobs(ctx context.Context, polled *store.Installation, jobs []github.QueuedJob) (int, error) {
	return c.ingestQueuedJobsWith(ctx, polled, jobs, newRepoOwners(func(ctx context.Context, repo string) (string, bool) {
		return c.owningInstallation(ctx, repo, polled)
	}))
}

// ingestQueuedJobsWith is ingestQueuedJobs with the answers to which
// installation covers a repository in the caller's hands: they are asked for
// once for each repository a sweep meets, not once for each of its jobs.
func (c *Controller) ingestQueuedJobsWith(ctx context.Context, polled *store.Installation, jobs []github.QueuedJob, owners *repoOwners) (int, error) {
	if len(jobs) == 0 {
		return 0, nil
	}
	// Only what a claim reads of each pool is read, and the pools are used for
	// nothing else here but naming a job's pool in the frame published for it:
	// see ListPoolsForClaim.
	claimable, err := c.st.ListPoolsForClaim(ctx)
	if err != nil {
		return 0, fmt.Errorf("listing pools to match polled jobs: %w", err)
	}

	changed := 0
	for _, q := range jobs {
		if store.JobState(q.Status) == store.JobInProgress {
			c.ingestStartedJob(ctx, q)
			continue
		}
		job := &store.Job{
			GitHubJobID:    q.ID,
			GitHubRunID:    q.RunID,
			RunNumber:      q.RunNumber,
			Repo:           q.Repo,
			Workflow:       q.WorkflowName,
			JobName:        q.JobName,
			Labels:         store.NormalizeLabels(q.Labels),
			State:          store.JobQueued,
			InstallationID: owners.of(ctx, q.Repo),
			RunnerName:     q.RunnerName,
			HTMLURL:        q.HTMLURL,
			QueuedAt:       q.QueuedAt,
		}
		if job.QueuedAt.IsZero() {
			job.QueuedAt = c.Now()
		}
		classing := c.sizeOnArrival(ctx, job, claimable)
		if p := c.bestPool(claimable, job); p != nil {
			job.PoolID = p.ID
			job.Matched = true
		}
		saved, change, err := c.st.ApplyJob(ctx, job)
		if err != nil {
			c.log.Warn("could not record a polled job", "github_job_id", q.ID, "error", err)
			continue
		}
		saved = c.stampSize(ctx, saved, classing)
		c.recordJobChange(ctx, saved, change, sourcePoller, nil)
		if change.Created {
			c.noteUnannounced(ctx, saved)
		}
		if saved.State == store.JobQueued {
			changed++
		}
		c.publishJobIn(ctx, saved, claimable)
	}
	return changed, nil
}

// ingestStartedJob records a job a sweep found running on one of this fleet's
// runners before anything here had recorded it as started.
//
// Without webhooks that is the ordinary case, not a rare one: an idle runner
// takes a job within a second or two of GitHub queuing it, far inside the
// sweep interval, so the job is never seen queued at all. Nothing else moves a
// runner to busy, and reconcileKnownJobs only rechecks rows that exist, so the
// runner stayed idle on paper for the whole build and stood in for the next
// queued job, which then waited for a runner the pool had room to start.
//
// It goes through applyWorkflowJob because that is what a delivered
// in_progress would have gone through: one owner for the job row, the runner
// link and the busy transition, with the store refusing to move either
// backwards. Two cases are left where they were. A job this controller already
// has as started or finished belongs to reconcileKnownJobs, and applying it
// again on every sweep would cost a write and a scheduling pass per running
// job for nothing. A job running somewhere else occupies nothing here, and a
// row for it would never be reconciled to a completion.
func (c *Controller) ingestStartedJob(ctx context.Context, q github.QueuedJob) {
	if q.RunnerName == "" {
		return
	}
	known, err := c.st.GetJobByGitHubID(ctx, q.ID)
	switch {
	case err == nil:
		if known.State == store.JobInProgress || known.State == store.JobCompleted {
			return
		}
	case !errors.Is(err, store.ErrNotFound):
		c.log.Warn("could not look up a polled running job", "github_job_id", q.ID, "error", err)
		return
	}
	if _, err := c.st.GetRunnerByName(ctx, q.RunnerName); err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			c.log.Warn("could not look up the runner of a polled running job",
				"github_job_id", q.ID, "runner", q.RunnerName, "error", err)
		}
		return
	}
	started := &github.WorkflowJobEvent{
		Action:       string(store.JobInProgress),
		JobID:        q.ID,
		RunID:        q.RunID,
		Repo:         q.Repo,
		WorkflowName: q.WorkflowName,
		JobName:      q.JobName,
		Labels:       q.Labels,
		RunnerName:   q.RunnerName,
		Status:       q.Status,
		QueuedAt:     q.QueuedAt,
		HTMLURL:      q.HTMLURL,
	}
	if q.StartedAt != nil {
		started.StartedAt = *q.StartedAt
	}
	if err := c.applyWorkflowJob(ctx, started, sourcePoller, nil); err != nil {
		c.log.Warn("could not record a polled running job", "github_job_id", q.ID, "error", err)
		return
	}
	if known == nil {
		if saved, err := c.st.GetJobByGitHubID(ctx, q.ID); err == nil {
			c.noteUnannounced(ctx, saved)
		}
	}
}

// webhookGrace is how long after the poller finds a job its delivery may still
// arrive. The two race for every job, and the job's next event is a second chance.
const webhookGrace = 5 * time.Minute

// noteUnannounced remembers that a job reached this controller by polling alone,
// which is the one sign there is that webhooks have stopped: silence is not, since
// a fleet with nothing to build is silent too. The next delivery for the
// installation forgets it.
//
// Only a job GitHub queued while this controller was up, for an installation it
// already had, can say anything. A delivery sent while it was down is not sent
// again, and an upgrade is not a broken webhook.
func (c *Controller) noteUnannounced(ctx context.Context, j *store.Job) {
	if j.InstallationID == "" || j.QueuedAt.Before(c.startedAt) {
		return
	}
	inst, err := c.st.GetInstallation(ctx, j.InstallationID)
	if err != nil || j.QueuedAt.Before(inst.CreatedAt) {
		return
	}
	c.unannounced.LoadOrStore(j.InstallationID, c.Now())
}

// noteDelivered forgets a mark noteUnannounced left, now that a delivery for the
// repository has been accepted. A sweep forgets it too, for a mark left just after
// the delivery was recorded, but a sweep sees only the last two intervals and can be
// longer than that in coming.
//
// The installation is the one covering the repository, as it is for the mark, and
// not the one whose secret verified the delivery, which may be another.
func (c *Controller) noteDelivered(ctx context.Context, repo string) {
	marked := false
	c.unannounced.Range(func(any, any) bool { marked = true; return false })
	if !marked {
		// The ordinary case, on the busiest path there is.
		return
	}
	if owner, err := c.st.FindInstallationByTarget(ctx, repo); err == nil {
		c.unannounced.Delete(owner.ID)
	}
}

// WebhooksStopped reports whether an installation's jobs are reaching this
// controller by polling alone, having had time to arrive the other way.
func (c *Controller) WebhooksStopped(installationID string) bool {
	found, ok := c.unannounced.Load(installationID)
	return ok && c.Now().Sub(found.(time.Time)) >= webhookGrace
}

// StoppedWebhooks names the organisations and accounts WebhooksStopped is true of.
func (c *Controller) StoppedWebhooks(ctx context.Context) ([]string, error) {
	installations, err := c.st.ListInstallations(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, inst := range installations {
		if c.WebhooksStopped(inst.ID) {
			out = append(out, inst.Target)
		}
	}
	return out, nil
}

// holdRateLimited stands every background sweep down from one installation for
// as long as GitHub asked, and says so once.
func (c *Controller) holdRateLimited(id string, err error, now time.Time, doing string) {
	until := rateLimitHold(err, now)
	c.holdGitHub(id, until)
	c.log.Warn("GitHub rate-limited this installation; standing down from it",
		"installation", id, "while", doing, "until", until.UTC().Format(time.RFC3339), "error", err)
}

// githubHeld reports whether an installation is inside its rate-limit backoff,
// clearing the hold once it has expired so the map does not grow with the
// installations that have long since recovered.
func (c *Controller) githubHeld(id string, now time.Time) bool {
	c.githubMu.Lock()
	defer c.githubMu.Unlock()
	until, ok := c.githubPaused[id]
	if !ok {
		return false
	}
	if !now.Before(until) {
		delete(c.githubPaused, id)
		return false
	}
	return true
}

// heldInstallations lists the installations currently inside a rate-limit
// backoff, with the moment each may be used again.
//
// Expired holds are dropped here as they are in githubHeld, so a caller that
// only reads never leaves the map growing with installations that recovered
// hours ago.
func (c *Controller) heldInstallations(now time.Time) map[string]time.Time {
	c.githubMu.Lock()
	defer c.githubMu.Unlock()
	held := make(map[string]time.Time, len(c.githubPaused))
	for id, until := range c.githubPaused {
		if !now.Before(until) {
			delete(c.githubPaused, id)
			continue
		}
		held[id] = until
	}
	return held
}

// holdGitHub stands the poller down for one installation until a moment.
func (c *Controller) holdGitHub(id string, until time.Time) {
	c.githubMu.Lock()
	defer c.githubMu.Unlock()
	if c.githubPaused == nil {
		c.githubPaused = map[string]time.Time{}
	}
	c.githubPaused[id] = until
}

// owningInstallation is the installation covering a repository, with a
// fallback for the caller that already knows one. A lookup failure is not
// worth abandoning an ingest over: the poller's own installation is a worse
// answer than the repository's and a much better one than none. The answer is
// settled unless the lookup failed: a repository nothing covers is settled, as
// the fallback, and a failed read is not.
func (c *Controller) owningInstallation(ctx context.Context, repo string, fallback *store.Installation) (id string, settled bool) {
	owner, err := c.st.FindInstallationByTarget(ctx, repo)
	switch {
	case err == nil:
		return owner.ID, true
	case errors.Is(err, store.ErrNotFound):
		return installationID(fallback), true
	}
	c.log.Warn("could not resolve the installation covering a polled repository",
		"repo", repo, "error", err)
	return installationID(fallback), false
}

// repoOwners remembers which installation covers each repository for the length
// of one sweep. A sweep meets many jobs and few repositories, and asking the
// store for every job was a query parsed afresh each time: 13% of a sweep over a
// hundred known jobs in a profile. Which installation covers a repository does not
// change in the milliseconds a sweep takes, and the next sweep builds its own, so
// an installation added in between is the next one's answer.
//
// Only an answer is kept. A lookup that failed for a reason other than there
// being no installation says nothing about the repository, so the repository's
// next job asks again, as it did before. Repositories are told apart as they are
// written; the store folds their case, and the cost of not folding it here is one
// more question. It is for one goroutine, which is how a sweep runs.
type repoOwners struct {
	resolve func(ctx context.Context, repo string) (id string, settled bool)
	byRepo  map[string]string
}

func newRepoOwners(resolve func(ctx context.Context, repo string) (id string, settled bool)) *repoOwners {
	return &repoOwners{resolve: resolve, byRepo: map[string]string{}}
}

// of is the installation covering repo, asking resolve only the first time it
// gives an answer worth keeping.
func (o *repoOwners) of(ctx context.Context, repo string) string {
	if id, ok := o.byRepo[repo]; ok {
		return id
	}
	id, settled := o.resolve(ctx, repo)
	if settled {
		o.byRepo[repo] = id
	}
	return id
}

// A healthy stream of unrelated webhooks does not prove every completion was
// delivered. Check a rotating, bounded page of older unfinished jobs even when
// queue discovery stands down. Include work hosted elsewhere: the Jobs page
// still reports it, so restricting recovery to managed jobs leaves those rows
// running for ever when their completion delivery is missed.
// A 404 or API failure is not a cancellation.
func (c *Controller) reconcileKnownJobs(ctx context.Context, now time.Time) {
	const batch = 10
	cutoff := now.Add(-2 * time.Minute)
	offset := int(c.jobPollOffset.Load())
	jobs, total, err := c.st.ListJobs(ctx, store.JobFilter{
		States: []store.JobState{store.JobQueued, store.JobInProgress}, Until: &cutoff,
	}, store.Page{Limit: batch, Offset: offset})
	if err != nil {
		c.log.Warn("could not list jobs to reconcile", "error", err)
		return
	}
	next := offset + len(jobs)
	if next >= total {
		next = 0
	}
	c.jobPollOffset.Store(int64(next))
	// The rotation reaches a job after total/batch ticks, hours with a deep
	// queue, and a job in progress whose completion was missed keeps its
	// runner busy for all that time. Those jobs get a page of their own, ahead
	// of the rotation's.
	seen := make(map[string]bool, len(jobs))
	for _, j := range jobs {
		seen[j.ID] = true
	}
	for _, j := range c.runningJobs(ctx, now) {
		if !seen[j.ID] {
			jobs = append([]*store.Job{j}, jobs...)
			seen[j.ID] = true
		}
	}
	// A queued job whose completion was missed keeps the idle runners of its
	// pool waiting on it for as long, so the queued jobs of a pool with a
	// runner idle for a while have a page of their own too.
	for _, j := range c.idleQueuedJobs(ctx, now) {
		if !seen[j.ID] {
			jobs = append([]*store.Job{j}, jobs...)
			seen[j.ID] = true
		}
	}
	for _, j := range jobs {
		if ctx.Err() != nil {
			return
		}
		if j.InstallationID == "" || IsDemoID(j.InstallationID) || c.githubHeld(j.InstallationID, now) {
			continue
		}
		inst, err := c.st.GetInstallation(ctx, j.InstallationID)
		if err != nil {
			continue
		}
		client, err := c.clients.get(ctx, inst)
		if err != nil {
			continue
		}
		checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		remote, err := client.GetWorkflowJob(checkCtx, j.Repo, j.GitHubJobID)
		cancel()
		c.observeGitHub(inst.ID, err)
		if err != nil {
			if errors.Is(err, github.ErrRateLimited) {
				c.holdRateLimited(inst.ID, err, now, "reconciling jobs")
			}
			c.log.Warn("could not reconcile workflow job", "job", j.ID, "error", err)
			continue
		}
		if remote.State() != store.JobCompleted && remote.State() != store.JobInProgress {
			continue
		}
		if err := c.applyWorkflowJob(ctx, remote, sourcePoller, nil); err != nil {
			c.log.Warn("could not update reconciled workflow job", "job", j.ID, "error", err)
		}
	}
}

// runningJobs is a rotating page of the jobs in progress. A job whose
// completion was missed keeps its runner busy here: a reusable runner is then
// never drained, for its idle timeout or its maximum lifetime, and its slot
// counts as taken. There are never more jobs in progress than runners, so a
// small page of their own reaches each within minutes, however deep the queue
// the main rotation has to cross.
func (c *Controller) runningJobs(ctx context.Context, now time.Time) []*store.Job {
	const batch = 5
	cutoff := now.Add(-2 * time.Minute)
	offset := int(c.runningOffset.Load())
	jobs, total, err := c.st.ListJobs(ctx, store.JobFilter{
		States: []store.JobState{store.JobInProgress}, Until: &cutoff,
	}, store.Page{Limit: batch, Offset: offset})
	if err != nil {
		c.log.Warn("could not list jobs in progress to reconcile", "error", err)
		return nil
	}
	next := offset + len(jobs)
	if next >= total {
		next = 0
	}
	c.runningOffset.Store(int64(next))
	return jobs
}

// idleQueuedAfter is how long a runner may sit idle before the queued jobs of
// its pool are checked against GitHub ahead of the rotation. A runner idle
// beside queued work it could take is the sign that some of that work has
// already finished on GitHub, and that its completion was missed here.
const idleQueuedAfter = 10 * time.Minute

// idleQueuedJobs is a rotating page of the queued jobs of every pool with a
// runner idle for longer than idleQueuedAfter, oldest first, so the job that
// has waited longest, and is the likeliest to be over, goes first.
func (c *Controller) idleQueuedJobs(ctx context.Context, now time.Time) []*store.Job {
	const batch = 10
	runners, _, err := c.st.ListRunners(ctx, store.RunnerFilter{States: []store.RunnerState{store.RunnerIdle}}, store.Page{Limit: 1000})
	if err != nil {
		c.log.Warn("could not list idle runners to reconcile their pools' queue", "error", err)
		return nil
	}
	pools := map[string]bool{}
	for _, r := range runners {
		if r.PoolID != "" && r.LastIdleAt != nil && now.Sub(*r.LastIdleAt) >= idleQueuedAfter {
			pools[r.PoolID] = true
		}
	}
	if len(pools) == 0 {
		c.idleQueuedOffset.Store(0)
		return nil
	}
	ids := make([]string, 0, len(pools))
	for id := range pools {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	cutoff := now.Add(-2 * time.Minute)
	offset := int(c.idleQueuedOffset.Load())
	jobs, total, err := c.st.ListJobs(ctx, store.JobFilter{
		States: []store.JobState{store.JobQueued}, PoolIDs: ids, Until: &cutoff,
	}, store.Page{Limit: batch, Offset: offset, Sort: "queued_at"})
	if err != nil {
		c.log.Warn("could not list the queued jobs of idle pools to reconcile", "error", err)
		return nil
	}
	next := offset + len(jobs)
	if next >= total {
		next = 0
	}
	c.idleQueuedOffset.Store(int64(next))
	return jobs
}

// jobRecoveryLoop is the single owner of checking known unfinished jobs against
// GitHub, and it runs whether or not the fallback poller is on.
//
// That check is not about discovering queued work; it is the only thing that
// notices a completion whose webhook never arrived, and an in-progress job
// nothing ever completes counts against its repository's scale-up limit for
// ever and keeps its runner's host from being cleaned up. Nothing else may
// call it on a timer: a second caller doubles every GitHub call and races on
// the rotation offset. A fleet that has lost its lease is left alone for the
// same reason the poller leaves it, since it cannot act on what it would learn.
func (c *Controller) jobRecoveryLoop(ctx context.Context) {
	interval := c.pollInterval()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if c.mayAct() {
			c.reconcileKnownJobs(ctx, c.Now())
			c.releaseRunnersOfCompletedJobs(ctx)
			c.finishDrainsAfterJobs(ctx)
			c.recoveries.Add(1)
		}
		if !c.awaitRecoveryTick(ctx, ticker, &interval) {
			return
		}
	}
}

// releaseRunnersOfCompletedJobs releases the runners still held by a job that
// has completed, which is the release a completion recorded and then lost.
//
// reconcileKnownJobs cannot find them: it checks the jobs that have not
// completed, and these have. It reads only the store and asks GitHub nothing,
// so it costs no quota; the job's row is the authority, as the completion that
// wrote it was. A completion still being applied is harmless, because the
// release is guarded by the job it names and the second caller changes nothing.
func (c *Controller) releaseRunnersOfCompletedJobs(ctx context.Context) {
	const batch = 50
	runners, err := c.st.RunnersHeldByCompletedJobs(ctx, batch)
	if err != nil {
		c.log.Warn("could not list runners held by completed jobs", "error", err)
		return
	}
	for _, r := range runners {
		if ctx.Err() != nil {
			return
		}
		j, err := c.st.GetJob(ctx, r.CurrentJobID)
		if err != nil {
			continue
		}
		c.log.Info("releasing a runner still held by a job that has completed",
			"runner", r.ID, "job", j.ID, "state", r.State)
		c.releaseRunner(ctx, r.ID, j)
	}
}

// awaitRecoveryTick blocks until the next sweep is due and reports false when
// the context ended first.
//
// A settings change wakes it too, since this loop spends the most installation
// quota of any and an operator who raises github.poll_interval to relieve a
// rate limit needs it retuned now, not at the next restart. Any setting wakes
// it, so it retunes and keeps waiting rather than sweeping: a change to
// something unrelated must not cost a sweep's GitHub calls, which are up to
// twenty-five, one for each job checked: ten from the rotation, five for jobs
// in progress and ten for the queue of a pool with a runner idle.
func (c *Controller) awaitRecoveryTick(ctx context.Context, ticker *time.Ticker, interval *time.Duration) bool {
	for {
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
			return true
		case <-c.recoverySettingsChanged:
			if d := c.pollInterval(); d != *interval {
				*interval = d
				ticker.Reset(d)
			}
		}
	}
}
