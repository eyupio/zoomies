package controller

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/eyupio/zoomies/internal/agent"
	"github.com/eyupio/zoomies/internal/backend"
	"github.com/eyupio/zoomies/internal/github"
	"github.com/eyupio/zoomies/internal/scheduler"
	"github.com/eyupio/zoomies/internal/store"
	"github.com/eyupio/zoomies/internal/toolscan"
)

// A finished scan also knows every action the workflows pin to a commit. Each
// host that could run a pool asking for the action archive cache is sent the
// list, and its agent downloads the archives it does not hold, so the runners
// read them from the host instead of from GitHub at the start of every job.
//
// The list is the whole fleet's, not a pool's. Which pool runs a job is often
// an expression only a run can answer, an archive is the same whoever uses it,
// and no job can write to the folder, so there is nothing to keep apart; see
// backend/actioncache.go.

// maxActionFillRequests caps what one host is sent. A fleet's workflows name a
// few dozen actions between them, at a few commits each while a change rolls
// out; a list past this is one repository's long tail, and its jobs download
// those as they always did.
const maxActionFillRequests = 256

// maxActionNameLookups caps the requests one scan spends asking GitHub what
// the repositories its workflows name are called. A name is asked about once
// and remembered, so only a scan that meets this many new names at once is
// ever cut short, and the names past it are kept as they were written.
const maxActionNameLookups = 512

// actionNameKeep is how long a repository's name is remembered before GitHub
// is asked again: a repository is renamed rarely, and a job that misses the
// archive for a day downloads its action as it did before.
const actionNameKeep = 24 * time.Hour

// actionName is what GitHub called a repository the last time it was asked.
type actionName struct {
	name string
	at   time.Time
}

// actionPins is what one scan gathers about the actions pinned to a commit:
// each with the repositories that use it, and how many names the scan has
// asked GitHub about so far.
type actionPins struct {
	pinned  map[toolscan.PinnedAction]map[string]bool
	lookups int
}

func newActionPins() *actionPins {
	return &actionPins{pinned: map[toolscan.PinnedAction]map[string]bool{}}
}

// add records that repo's workflows use pin.
func (a *actionPins) add(pin toolscan.PinnedAction, repo string) {
	if a.pinned[pin] == nil {
		a.pinned[pin] = map[string]bool{}
	}
	a.pinned[pin][repo] = true
}

// actionRepository is the name GitHub gives the repository a workflow wrote
// as written. The runner looks an archive up under that name, not under the
// one in the workflow, so `Actions/Checkout`, and a name the repository was
// renamed from, both have to be kept as what they resolve to or no job would
// ever find them.
//
// A name GitHub would not resolve is kept as written. For a private
// repository that is an archive the agent cannot download either, and the
// fill says so; for a request that failed it is a miss until the next scan.
func (c *Controller) actionRepository(ctx context.Context, client actionNameReader, pins *actionPins, written string) string {
	key := strings.ToLower(written)
	now := c.Now()
	c.toolchains.mu.Lock()
	known, ok := c.toolchains.actionNames[key]
	c.toolchains.mu.Unlock()
	if ok && now.Sub(known.at) < actionNameKeep {
		return known.name
	}
	if pins.lookups >= maxActionNameLookups || ctx.Err() != nil {
		return written
	}
	pins.lookups++
	repo, err := client.GetRepository(ctx, written)
	if err != nil || repo.FullName == "" {
		if err != nil && !errors.Is(err, github.ErrNotFound) {
			c.log.Debug("could not ask GitHub what an action's repository is called; keeping the name as written",
				"repository", written, "error", err)
		}
		return written
	}
	c.toolchains.mu.Lock()
	if c.toolchains.actionNames == nil {
		c.toolchains.actionNames = map[string]actionName{}
	}
	c.toolchains.actionNames[key] = actionName{name: repo.FullName, at: now}
	c.toolchains.mu.Unlock()
	return repo.FullName
}

// actionNameReader is the one question actionRepository asks of GitHub.
type actionNameReader interface {
	GetRepository(ctx context.Context, repo string) (github.Repository, error)
}

// ActionDemand is one action at one commit, and the repositories whose
// workflows use it.
type ActionDemand struct {
	Repository   string   `json:"repository"`
	SHA          string   `json:"sha"`
	Repositories []string `json:"repositories"`
}

// ActionCacheFill is one host's fill of its action archive cache.
type ActionCacheFill struct {
	HostID   string `json:"host_id"`
	HostName string `json:"host_name"`
	// State is pending while the agent works, then succeeded or failed. A
	// fill that succeeded may still have archives it could not fetch; Actions
	// says which.
	State      string               `json:"state"`
	Requested  int                  `json:"requested"`
	Actions    []backend.ActionFill `json:"actions"`
	Error      string               `json:"error,omitempty"`
	QueuedAt   time.Time            `json:"queued_at"`
	FinishedAt *time.Time           `json:"finished_at,omitempty"`
}

// actionDemand lists what a scan found pinned: the actions the most
// repositories use first, then by name and commit, so the order is the same
// from one scan to the next.
func actionDemand(pinned map[toolscan.PinnedAction]map[string]bool) []ActionDemand {
	out := make([]ActionDemand, 0, len(pinned))
	for pin, repos := range pinned {
		d := ActionDemand{Repository: pin.Repository, SHA: pin.SHA, Repositories: make([]string, 0, len(repos))}
		for r := range repos {
			d.Repositories = append(d.Repositories, r)
		}
		sort.Strings(d.Repositories)
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i].Repositories) != len(out[j].Repositories) {
			return len(out[i].Repositories) > len(out[j].Repositories)
		}
		if out[i].Repository != out[j].Repository {
			return out[i].Repository < out[j].Repository
		}
		return out[i].SHA < out[j].SHA
	})
	return out
}

// actionRequests is what a host is sent: the most used actions, up to the cap.
func actionRequests(demand []ActionDemand) []backend.ActionRequest {
	if len(demand) > maxActionFillRequests {
		demand = demand[:maxActionFillRequests]
	}
	out := make([]backend.ActionRequest, 0, len(demand))
	for _, d := range demand {
		out = append(out, backend.ActionRequest{Repository: d.Repository, SHA: d.SHA})
	}
	return out
}

// fillActionCaches sends the actions scan found pinned to every host that
// could run a pool asking for the action archive cache, and returns how many
// fills it queued.
func (c *Controller) fillActionCaches(ctx context.Context, scan ToolchainScan) int {
	hosts, ok := c.actionFillHosts(ctx, scan)
	if !ok {
		return 0
	}
	return c.fillActionCachesOn(ctx, scan, hosts)
}

// fillActionCachesOnConnect gives a host that has just connected the archives
// the last scan found. A scan is the only other thing that fills a folder, and
// on most fleets none runs unless someone starts one, so a host that joins
// afterwards, or whose folder was emptied while it was away, would otherwise
// mount an empty folder in every runner. That is every machine a provider
// starts. Nothing is sent when no scan has run since the controller started.
func (c *Controller) fillActionCachesOnConnect(ctx context.Context, h *store.Host) {
	c.toolchains.mu.Lock()
	scan := c.toolchains.latest
	c.toolchains.mu.Unlock()
	if len(scan.Actions) == 0 || !h.Supports(agent.FeatureActionCacheFill) {
		return
	}
	c.fillActionCachesOn(ctx, scan, []*store.Host{h})
}

// actionFillHosts is the fleet's hosts, when the scan found any actions and a
// pool asks for them.
func (c *Controller) actionFillHosts(ctx context.Context, scan ToolchainScan) ([]*store.Host, bool) {
	if len(scan.Actions) == 0 {
		return nil, false
	}
	hosts, err := c.st.ListHosts(ctx)
	if err != nil {
		c.log.Warn("could not list hosts to fill action archive caches on", "error", err)
		return nil, false
	}
	return hosts, true
}

// fillActionCachesOn is the part a scan and a connecting host share: queue the
// scan's actions on each of hosts that could run a pool asking for them.
func (c *Controller) fillActionCachesOn(ctx context.Context, scan ToolchainScan, hosts []*store.Host) int {
	actions := actionRequests(scan.Actions)
	if len(actions) == 0 {
		return 0
	}
	pools, err := c.st.ListPools(ctx)
	if err != nil {
		c.log.Warn("could not list pools to fill the action archive caches", "error", err)
		return 0
	}
	var asking []*store.Pool
	for _, p := range pools {
		if p.Enabled && p.Cache.Actions && p.Backend != store.BackendProcess {
			asking = append(asking, p)
		}
	}
	if len(asking) == 0 {
		return 0
	}
	now := c.Now()
	queued := 0
	for _, h := range hosts {
		// An older agent refuses the task outright, and mounts nothing in
		// the runners it creates either.
		if !h.Supports(agent.FeatureActionCacheFill) {
			continue
		}
		var kind store.BackendKind
		for _, p := range asking {
			if scheduler.HostCanRun(h, p, now) {
				kind = p.Backend
				break
			}
		}
		if kind == "" {
			continue
		}
		if !c.enqueue(h.ID, agent.Task{Kind: agent.TaskFillActionCache, Backend: kind, Actions: actions, IssuedAt: now}) {
			continue
		}
		queued++
		c.noteActionFill(ActionCacheFill{HostID: h.ID, HostName: h.Name, State: "pending",
			Requested: len(actions), Actions: []backend.ActionFill{}, QueuedAt: now})
	}
	if queued > 0 {
		c.log.Info("asked hosts to fill their action archive caches", "fills", queued, "actions", len(actions))
	}
	return queued
}

// noteActionFill records a host's latest fill.
func (c *Controller) noteActionFill(f ActionCacheFill) {
	c.toolchains.mu.Lock()
	defer c.toolchains.mu.Unlock()
	if c.toolchains.actionFills == nil {
		c.toolchains.actionFills = map[string]ActionCacheFill{}
	}
	c.toolchains.actionFills[f.HostID] = f
}

// recordActionFill is an agent's answer to a fill.
func (c *Controller) recordActionFill(hostID string, task agent.Task, res agent.TaskResult) {
	c.toolchains.mu.Lock()
	f, ok := c.toolchains.actionFills[hostID]
	c.toolchains.mu.Unlock()
	if !ok {
		f = ActionCacheFill{HostID: hostID, Requested: len(task.Actions), QueuedAt: task.IssuedAt}
		if h, err := c.st.GetHost(context.Background(), hostID); err == nil {
			f.HostName = h.Name
		}
	}
	f.State = "succeeded"
	if !res.OK {
		f.State = "failed"
	}
	f.Error = res.Error
	f.Actions = res.ActionFills
	if f.Actions == nil {
		f.Actions = []backend.ActionFill{}
	}
	done := res.CompletedAt
	if done.IsZero() {
		done = c.Now()
	}
	f.FinishedAt = &done
	c.noteActionFill(f)
	if !res.OK {
		c.log.Warn("a host could not fill its action archive cache", "host", hostID, "error", res.Error)
	}
}

// actionFillsByHost is the fills as the API shows them, by host name. The
// caller holds c.toolchains.mu.
func (c *Controller) actionFillsByHost() []ActionCacheFill {
	out := make([]ActionCacheFill, 0, len(c.toolchains.actionFills))
	for _, f := range c.toolchains.actionFills {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].HostName != out[j].HostName {
			return out[i].HostName < out[j].HostName
		}
		return out[i].HostID < out[j].HostID
	})
	return out
}
