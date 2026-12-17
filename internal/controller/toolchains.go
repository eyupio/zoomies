package controller

import (
	"context"
	"errors"
	"log/slog"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/eyupio/zoomies/internal/github"
	"github.com/eyupio/zoomies/internal/scheduler"
	"github.com/eyupio/zoomies/internal/store"
	"github.com/eyupio/zoomies/internal/toolscan"
)

// A toolchain scan reads every workflow every installation can see and says,
// per pool, which setup-python, setup-node, setup-go, setup-java and
// setup-dotnet versions its jobs will ask for. It is what lets a pool's cache
// be filled with those versions before the jobs arrive, rather than each
// ephemeral runner downloading them again.
//
// The result lives in memory. It is a reading of GitHub that the next scan
// replaces, not fleet state: nothing schedules from it, and a controller that
// restarts without it has lost a cache hint, not a record. Keeping it out of
// the store also keeps a scan -- the most GitHub-expensive thing the
// controller does on its own initiative -- from contending with the one
// writer.

// ToolchainDemand is one toolchain version a pool's jobs ask for.
type ToolchainDemand struct {
	Tool         string `json:"tool"`
	Version      string `json:"version,omitempty"`
	Distribution string `json:"distribution,omitempty"`
	// Unresolved says why the version is not known from the workflows; see
	// toolscan.Requirement.
	Unresolved string `json:"unresolved,omitempty"`
	// Jobs is how many workflow jobs ask for it, counting each matrix
	// combination once, and Repositories which repositories they are in.
	Jobs         int      `json:"jobs"`
	Repositories []string `json:"repositories"`
}

// ToolchainScanInstallation is how the scan went for one installation.
type ToolchainScanInstallation struct {
	InstallationID string `json:"installation_id"`
	Target         string `json:"target"`
	Repositories   int    `json:"repositories"`
	Workflows      int    `json:"workflows"`
	// Error is why this installation was not read, or only partly: GitHub
	// refusing it, a rate-limit hold, or an App without the Contents
	// permission, whose every repository would otherwise look empty.
	Error string `json:"error,omitempty"`
	// Unreadable lists repositories GitHub would not give up workflows for,
	// with the reason.
	Unreadable map[string]string `json:"unreadable,omitempty"`
}

// ToolchainScan is the latest scan.
type ToolchainScan struct {
	Running    bool       `json:"running"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	// Pools maps a pool ID to what its jobs ask for.
	Pools map[string][]ToolchainDemand `json:"pools"`
	// Unmatched is what jobs ask for that no pool would run: jobs on
	// GitHub-hosted labels, on labels no pool carries, or on labels an
	// expression chooses.
	Unmatched     []ToolchainDemand           `json:"unmatched"`
	Installations []ToolchainScanInstallation `json:"installations"`
	// Fills maps a pool ID to its tool cache's latest fill on each host,
	// for the pools that keep one; see toolfill.go.
	Fills map[string][]ToolCacheFill `json:"fills"`
	// Actions is every action the workflows pin to a commit, the ones the
	// most repositories use first; see actionfill.go.
	Actions []ActionDemand `json:"actions"`
	// ActionFills is each host's latest fill of its action archive cache.
	ActionFills []ActionCacheFill `json:"action_fills"`
}

// scannedRequirement is one requirement and the repository it was found in.
type scannedRequirement struct {
	installationID string
	repo           string
	req            toolscan.Requirement
}

// toolchainScans holds the latest scan and whether one is running.
type toolchainScans struct {
	mu      sync.Mutex
	running bool
	latest  ToolchainScan
	// fills is pool ID to host ID to that host's latest fill.
	fills map[string]map[string]ToolCacheFill
	// actionFills is host ID to that host's latest fill of its action
	// archive cache.
	actionFills map[string]ActionCacheFill
	// actionNames is a repository's name as a workflow wrote it, in lower
	// case, to what GitHub called that repository when last asked.
	actionNames map[string]actionName
	// agentStarts is host ID to when its agent process last said it started,
	// so a restart inside the heartbeat window can be told from a beat.
	agentStarts map[string]time.Time
}

// ErrToolchainScanRunning is returned when a scan is asked for while one is
// already under way; the running one's result is the answer.
var ErrToolchainScanRunning = errors.New("a toolchain scan is already running")

// ToolchainScanResult returns the latest scan, and whether one is running.
func (c *Controller) ToolchainScanResult() ToolchainScan {
	c.toolchains.mu.Lock()
	defer c.toolchains.mu.Unlock()
	out := c.toolchains.latest
	out.Running = c.toolchains.running
	if out.Pools == nil {
		out.Pools = map[string][]ToolchainDemand{}
	}
	if out.Unmatched == nil {
		out.Unmatched = []ToolchainDemand{}
	}
	if out.Installations == nil {
		out.Installations = []ToolchainScanInstallation{}
	}
	out.Fills = c.toolFillsByPool()
	if out.Actions == nil {
		out.Actions = []ActionDemand{}
	}
	out.ActionFills = c.actionFillsByHost()
	return out
}

// StartToolchainScan begins a scan in the background and returns at once. A
// scan reads every workflow file in every repository, which on a large
// organisation is minutes of GitHub calls: far longer than a request should
// hold a connection open, so the scan is detached from the request.
func (c *Controller) StartToolchainScan(ctx context.Context) error {
	return c.startToolchainScan(ctx)
}

// startToolchainScan runs a scan in the background. It outlives the request or
// pass that asked for it and ends with the controller; see goTracked.
func (c *Controller) startToolchainScan(ctx context.Context) error {
	c.toolchains.mu.Lock()
	if c.toolchains.running {
		c.toolchains.mu.Unlock()
		return ErrToolchainScanRunning
	}
	c.toolchains.running = true
	c.toolchains.mu.Unlock()

	c.goTracked(ctx, "toolchain-scan", func(ctx context.Context) {
		// A scan that panics must not leave the next one refused as already
		// running for the rest of the process's life.
		finished := false
		defer func() {
			if !finished {
				c.toolchains.mu.Lock()
				c.toolchains.running = false
				c.toolchains.mu.Unlock()
			}
		}()
		scan := c.scanToolchains(ctx)
		c.toolchains.mu.Lock()
		c.toolchains.latest = scan
		c.toolchains.running = false
		c.toolchains.mu.Unlock()
		finished = true
		// What the scan found is what the pools' caches are filled with, so
		// every scan, scheduled or asked for, is followed by a fill.
		c.fillToolCaches(ctx, scan)
		c.fillActionCaches(ctx, scan)
	})
	return nil
}

// scanToolchains is one scan, start to finish.
func (c *Controller) scanToolchains(ctx context.Context) ToolchainScan {
	started := c.Now()
	scan := ToolchainScan{StartedAt: &started}

	var found []scannedRequirement
	pins := newActionPins()
	insts, err := c.st.ListInstallations(ctx)
	if err != nil {
		c.log.Warn("could not list installations to scan their workflows", "error", err)
	}
	for _, inst := range insts {
		if ctx.Err() != nil {
			break
		}
		if IsDemoID(inst.ID) {
			continue
		}
		report, reqs := c.scanInstallation(ctx, inst, pins)
		scan.Installations = append(scan.Installations, report)
		found = append(found, reqs...)
	}

	pools, err := c.st.ListPools(ctx)
	if err != nil {
		c.log.Warn("could not list pools to match scanned workflows against", "error", err)
	}
	scan.Pools, scan.Unmatched = aggregateToolchains(pools, found)
	scan.Actions = actionDemand(pins.pinned)
	finished := c.Now()
	scan.FinishedAt = &finished
	c.log.Info("scanned workflows for the toolchains they install",
		"installations", len(scan.Installations), "pools", len(scan.Pools),
		"took", finished.Sub(started).Round(time.Second))
	return scan
}

// scanInstallation reads one installation's workflows. The actions they pin to
// a commit are added to pins, each under the name GitHub gives its repository
// and with the repositories that use it.
func (c *Controller) scanInstallation(ctx context.Context, inst *store.Installation, pins *actionPins) (ToolchainScanInstallation, []scannedRequirement) {
	report := ToolchainScanInstallation{InstallationID: inst.ID, Target: inst.Target}
	now := c.Now()
	if c.githubHeld(inst.ID, now) {
		report.Error = "GitHub is rate-limiting this installation; it will be read on the next scan"
		return report, nil
	}
	client, err := c.clients.get(ctx, inst)
	if err != nil {
		report.Error = err.Error()
		return report, nil
	}
	// The same question the migration wizard asks first, for the same
	// reason: GitHub answers an App without Contents with a 404, exactly as
	// it answers a repository with no workflows, so without asking every
	// repository would read as needing nothing.
	if info, err := client.Probe(ctx); err == nil && !info.CanReadContents() {
		report.Error = "the GitHub App cannot read repository contents, so no workflow can be read; grant it Contents: read on the installation"
		return report, nil
	}
	repos, err := client.ListRepositories(ctx, 0)
	c.observeGitHub(inst.ID, err)
	if err != nil {
		c.holdRateLimited(inst.ID, err, now, "scanning workflows for toolchains")
		report.Error = err.Error()
		return report, nil
	}
	report.Repositories = len(repos)

	var out []scannedRequirement
	for _, src := range readWorkflows(ctx, client, repos, c.log) {
		if src.err != "" {
			if report.Unreadable == nil {
				report.Unreadable = map[string]string{}
			}
			report.Unreadable[src.repo.FullName] = src.err
			continue
		}
		// One reader for the repository, so a local action that twelve jobs
		// use is fetched once.
		local := &localActionReader{ctx: ctx, client: client, repo: src.repo.FullName, log: c.log, seen: map[string]localActionFile{}}
		for _, wf := range src.workflows {
			report.Workflows++
			reqs, err := toolscan.ScanWith(wf.Path, wf.Content, toolscan.Options{ReadLocal: local.read})
			if err != nil {
				// A workflow GitHub itself would refuse to run asks for
				// nothing; it is not worth failing the repository over.
				continue
			}
			// The file parsed a moment ago, and the local actions it names
			// are the reader's to remember, so this costs no request.
			found, _ := toolscan.PinnedActions(wf.Path, wf.Content, toolscan.Options{ReadLocal: local.read})
			for _, pin := range found {
				pin.Repository = c.actionRepository(ctx, client, pins, pin.Repository)
				pins.add(pin, src.repo.FullName)
			}
			for _, r := range reqs {
				out = append(out, scannedRequirement{installationID: inst.ID, repo: src.repo.FullName, req: r})
			}
		}
	}
	return report, out
}

// maxLocalActionReads bounds the GitHub requests a scan spends on one
// repository's local actions. A repository with more local actions than this
// is read for the first ones and the rest are left as they were before local
// actions were followed: not setup actions, and not a complaint.
const maxLocalActionReads = 16

// localActionFile is what asking for one local action found.
type localActionFile struct {
	content string
	ok      bool
}

// localActionReader reads the action.yml of the local actions one repository's
// workflows use, so a version pinned inside `./.github/actions/setup-go` is
// seen. It reads each directory once, and stops asking when a request fails for
// any reason but the file not being there: a rate limit or a permission is not
// going to improve by asking again, and the next scan is the retry.
type localActionReader struct {
	ctx    context.Context
	client github.Client
	repo   string
	log    *slog.Logger
	seen   map[string]localActionFile
	reads  int
	failed bool
}

func (r *localActionReader) read(dir string) (string, bool) {
	if f, ok := r.seen[dir]; ok {
		return f.content, f.ok
	}
	found := localActionFile{}
	for _, name := range []string{"action.yml", "action.yaml"} {
		if r.failed || r.reads >= maxLocalActionReads || r.ctx.Err() != nil {
			break
		}
		r.reads++
		content, err := r.client.ReadFile(r.ctx, r.repo, path.Join(dir, name))
		if err == nil {
			found = localActionFile{content: content, ok: true}
			break
		}
		if !errors.Is(err, github.ErrNotFound) {
			r.failed = true
			r.log.Debug("could not read a local action while scanning for toolchains; local actions are left alone for the rest of this repository",
				"repo", r.repo, "dir", dir, "error", err)
		}
	}
	r.seen[dir] = found
	return found.content, found.ok
}

// aggregateToolchains decides which pool would run each job and totals what
// each pool's jobs ask for. It is the scan without GitHub, which is what makes
// it testable.
//
// A job goes to the pool the scheduler would give it -- scheduler.BestPool, on
// the same labels and installation a queued job would carry -- so the answer
// here and the pool a real job lands on cannot disagree.
func aggregateToolchains(pools []*store.Pool, found []scannedRequirement) (map[string][]ToolchainDemand, []ToolchainDemand) {
	type key struct{ pool, tool, version, distribution, unresolved string }
	type tally struct {
		jobs  map[string]bool
		repos map[string]bool
	}
	tallies := map[key]*tally{}
	for _, f := range found {
		pool := ""
		if f.req.Labels != nil {
			job := &store.Job{Repo: f.repo, Labels: store.StringSlice(f.req.Labels), InstallationID: f.installationID}
			if p := scheduler.BestPool(pools, job); p != nil {
				pool = p.ID
			}
		}
		k := key{pool, string(f.req.Tool), f.req.Version, f.req.Distribution, f.req.Unresolved}
		t := tallies[k]
		if t == nil {
			t = &tally{jobs: map[string]bool{}, repos: map[string]bool{}}
			tallies[k] = t
		}
		// A job is its repository, file, key and labels: the same job with
		// two matrix combinations asking for one version counts once per
		// combination's labels, which is how many runners it takes.
		t.jobs[f.repo+"\x00"+f.req.Workflow+"\x00"+f.req.Job+"\x00"+strings.Join(f.req.Labels, ",")] = true
		t.repos[f.repo] = true
	}

	byPool := map[string][]ToolchainDemand{}
	var unmatched []ToolchainDemand
	for k, t := range tallies {
		repos := make([]string, 0, len(t.repos))
		for r := range t.repos {
			repos = append(repos, r)
		}
		sort.Strings(repos)
		d := ToolchainDemand{Tool: k.tool, Version: k.version, Distribution: k.distribution,
			Unresolved: k.unresolved, Jobs: len(t.jobs), Repositories: repos}
		if k.pool == "" {
			unmatched = append(unmatched, d)
		} else {
			byPool[k.pool] = append(byPool[k.pool], d)
		}
	}
	for id := range byPool {
		sortDemand(byPool[id])
	}
	sortDemand(unmatched)
	return byPool, unmatched
}

// sortDemand orders by tool, then the most-asked-for first, then version, so
// the list reads as "what matters most for each toolchain".
func sortDemand(ds []ToolchainDemand) {
	sort.Slice(ds, func(i, j int) bool {
		a, b := ds[i], ds[j]
		if a.Tool != b.Tool {
			return a.Tool < b.Tool
		}
		if a.Jobs != b.Jobs {
			return a.Jobs > b.Jobs
		}
		if a.Version != b.Version {
			return a.Version < b.Version
		}
		return a.Unresolved < b.Unresolved
	})
}

// agentRestarted records when hostID's agent process started and reports
// whether that has changed since its last beat. A host this controller has not
// heard from since it started is not a restart: it is filled by the scan the
// controller runs on starting, or by its registration. An agent too old to say
// never reads as restarted.
func (c *Controller) agentRestarted(hostID string, started *time.Time) bool {
	if started == nil {
		return false
	}
	c.toolchains.mu.Lock()
	defer c.toolchains.mu.Unlock()
	if c.toolchains.agentStarts == nil {
		c.toolchains.agentStarts = map[string]time.Time{}
	}
	prev, seen := c.toolchains.agentStarts[hostID]
	c.toolchains.agentStarts[hostID] = *started
	return seen && !prev.Equal(*started)
}

// fillCachesOnConnect is what a host that has just connected is sent from the
// last scan, held in memory so no request to GitHub is made. It queues tasks
// for the agent to pick up; the controller never dials a host.
func (c *Controller) fillCachesOnConnect(ctx context.Context, h *store.Host) {
	c.fillToolCachesOnConnect(ctx, h)
	c.fillActionCachesOnConnect(ctx, h)
}
