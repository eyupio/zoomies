package controller

import (
	"reflect"
	"testing"
	"time"

	"github.com/eyupio/zoomies/internal/agent"
	"github.com/eyupio/zoomies/internal/backend"
	"github.com/eyupio/zoomies/internal/store"
	"github.com/eyupio/zoomies/internal/toolscan"
)

const (
	checkoutCommit = "3d3c42e5aac5ba805825da76410c181273ba90b1"
	cacheCommit    = "55cc8345863c7cc4c66a329aec7e433d2d1c52a9"
)

func (h *harness) keepActionArchives(p *store.Pool) {
	h.t.Helper()
	p.Cache.Actions = true
	if err := h.st.UpdatePool(h.ctx, p); err != nil {
		h.t.Fatalf("UpdatePool: %v", err)
	}
}

// The actions a scan found pinned go to every host that could run a pool
// asking for the archives, once per host whatever the number of pools, and
// only to an agent that understands the task. The pool needs no cache of its
// own: nothing a job writes lands in the archives.
func TestAScanFillsTheActionArchivesOfHostsThatRunAPoolAskingForThem(t *testing.T) {
	h := newHarness(t)
	inst := h.installation()
	h.keepActionArchives(h.pool(inst, "one", "zoomies-one"))
	h.keepActionArchives(h.pool(inst, "two", "zoomies-two"))
	current := h.hostWith("current", agent.FeatureActionCacheFill)
	older := h.hostWith("older")

	scan := ToolchainScan{Actions: actionDemand(map[toolscan.PinnedAction]map[string]bool{
		{Repository: "actions/cache", SHA: cacheCommit}:       {"acme/web": true},
		{Repository: "actions/checkout", SHA: checkoutCommit}: {"acme/web": true, "acme/api": true},
	})}
	if n := h.c.fillActionCaches(h.ctx, scan); n != 1 {
		t.Fatalf("fillActionCaches queued %d fills, want one for the one host that understands it", n)
	}
	if h.hasTaskOfKind(older.ID, agent.TaskFillActionCache) {
		t.Error("a fill was sent to an agent that does not advertise it")
	}
	task := h.taskOfKind(current.ID, agent.TaskFillActionCache)
	want := []backend.ActionRequest{
		{Repository: "actions/checkout", SHA: checkoutCommit},
		{Repository: "actions/cache", SHA: cacheCommit},
	}
	if !reflect.DeepEqual(task.Actions, want) {
		t.Errorf("actions = %+v, want the one most repositories use first: %+v", task.Actions, want)
	}
	if task.Backend != store.BackendDocker {
		t.Errorf("backend = %q, want the pools'", task.Backend)
	}

	fills := h.c.ToolchainScanResult().ActionFills
	if len(fills) != 1 || fills[0].State != "pending" || fills[0].HostName != "current" || fills[0].Requested != 2 {
		t.Fatalf("fills = %+v, want one pending fill on current", fills)
	}
	// A second scan while that fill is still downloading leaves it be.
	if n := h.c.fillActionCaches(h.ctx, scan); n != 0 {
		t.Errorf("a second scan queued %d more fills behind the running one", n)
	}

	if _, err := h.c.PollTasks(h.ctx, current.ID, 0); err != nil {
		t.Fatalf("PollTasks: %v", err)
	}
	result := []backend.ActionFill{
		{Repository: "actions/checkout", SHA: checkoutCommit, Outcome: backend.ActionFetched, Bytes: 476083},
		{Repository: "actions/cache", SHA: cacheCommit, Outcome: backend.ActionFailed, Reason: "GitHub answered 503"},
	}
	if err := h.c.ReportResult(h.ctx, current.ID, agent.TaskResult{TaskID: task.ID, Kind: task.Kind, OK: true, ActionFills: result, CompletedAt: h.c.Now()}); err != nil {
		t.Fatalf("ReportResult: %v", err)
	}
	fills = h.c.ToolchainScanResult().ActionFills
	if len(fills) != 1 || fills[0].State != "succeeded" || fills[0].FinishedAt == nil || !reflect.DeepEqual(fills[0].Actions, result) {
		t.Fatalf("fills after the report = %+v", fills)
	}
	// A fill is not a runner, so whatever it reports fails none.
	if len(h.runners()) != 0 {
		t.Errorf("runners = %v, want none", h.runners())
	}
}

// No pool asking is no fill: a fleet that has not turned the archives on is
// sent nothing, however many actions its workflows pin.
func TestNoHostIsSentActionsWhenNoPoolAsksForTheArchives(t *testing.T) {
	h := newHarness(t)
	h.pool(h.installation(), "plain", "zoomies-plain")
	host := h.hostWith("current", agent.FeatureActionCacheFill)
	scan := ToolchainScan{Actions: []ActionDemand{{Repository: "actions/checkout", SHA: checkoutCommit, Repositories: []string{"acme/web"}}}}
	if n := h.c.fillActionCaches(h.ctx, scan); n != 0 || h.hasTaskOfKind(host.ID, agent.TaskFillActionCache) {
		t.Errorf("fillActionCaches queued %d fills for a fleet that asked for none", n)
	}
}

// A host is sent the actions most repositories use, up to the cap, and the
// order is the same from one scan to the next.
func TestActionRequestsAreTheMostUsedUpToTheCap(t *testing.T) {
	pinned := map[toolscan.PinnedAction]map[string]bool{}
	for i := 0; i < maxActionFillRequests+10; i++ {
		sha := []byte(checkoutCommit)
		sha[0], sha[1], sha[2] = "0123456789abcdef"[i%16], "0123456789abcdef"[(i/16)%16], "0123456789abcdef"[(i/256)%16]
		pinned[toolscan.PinnedAction{Repository: "acme/tail", SHA: string(sha)}] = map[string]bool{"acme/web": true}
	}
	pinned[toolscan.PinnedAction{Repository: "zeta/shared", SHA: cacheCommit}] = map[string]bool{"acme/web": true, "acme/api": true}
	got := actionRequests(actionDemand(pinned))
	if len(got) != maxActionFillRequests {
		t.Fatalf("%d requests, want the cap of %d", len(got), maxActionFillRequests)
	}
	if got[0].Repository != "zeta/shared" {
		t.Errorf("first = %+v, want the action two repositories use", got[0])
	}
	if !reflect.DeepEqual(got, actionRequests(actionDemand(pinned))) {
		t.Error("the same scan gave two different lists")
	}
}

// The runner looks an archive up under the name GitHub gives the repository,
// so a name a workflow wrote in another case is kept under that one, and two
// spellings of one action are one archive. GitHub is asked about a name once.
func TestAScanKeepsAnActionUnderTheNameGitHubGivesItsRepository(t *testing.T) {
	h := newHarness(t)
	inst := h.installation()
	h.pool(inst, "linux-x64", "zoomies-linux-x64")
	h.gh.AddRepo("actions/checkout")
	h.gh.AddWorkflow("acme/widgets", ".github/workflows/ci.yml", `
jobs:
  test:
    runs-on: zoomies-linux-x64
    steps:
      - uses: Actions/Checkout@`+checkoutCommit+`
      - uses: acme/gone@`+cacheCommit+`
`)
	h.gh.AddWorkflow("acme/gadgets", ".github/workflows/ci.yml", `
jobs:
  test:
    runs-on: zoomies-linux-x64
    steps:
      - uses: actions/checkout@`+checkoutCommit+`
`)

	scan := h.c.scanToolchains(h.ctx)

	want := []ActionDemand{
		{Repository: "actions/checkout", SHA: checkoutCommit, Repositories: []string{"acme/gadgets", "acme/widgets"}},
		// A repository GitHub does not answer for is kept as written.
		{Repository: "acme/gone", SHA: cacheCommit, Repositories: []string{"acme/widgets"}},
	}
	if !reflect.DeepEqual(scan.Actions, want) {
		t.Errorf("actions = %+v, want %+v", scan.Actions, want)
	}

	h.c.toolchains.mu.Lock()
	names := len(h.c.toolchains.actionNames)
	h.c.toolchains.mu.Unlock()
	if names != 1 {
		t.Errorf("%d names remembered, want the one GitHub answered for under both spellings", names)
	}
}

// scanned is the state a controller is in once a scan has finished, without
// running one: the actions it found are what a connecting host is sent.
func (h *harness) scanned(actions ...ActionDemand) {
	h.t.Helper()
	h.c.toolchains.mu.Lock()
	defer h.c.toolchains.mu.Unlock()
	h.c.toolchains.latest = ToolchainScan{Actions: actions}
}

var checkoutDemand = ActionDemand{Repository: "actions/checkout", SHA: checkoutCommit, Repositories: []string{"acme/web"}}

// A scan runs only when someone starts one on most fleets, so a host that
// joins after it would mount an empty folder in every runner. It is sent what
// the scan found when it connects instead, and the controller asks GitHub for
// nothing to do it.
func TestAHostThatConnectsAfterAScanIsSentTheScansActions(t *testing.T) {
	h := newHarness(t)
	h.keepActionArchives(h.pool(h.installation(), "one", "zoomies-one"))
	h.scanned(checkoutDemand)
	host := h.hostWith("late", agent.FeatureActionCacheFill)

	h.c.fillCachesOnConnect(h.ctx, host)

	task := h.taskOfKind(host.ID, agent.TaskFillActionCache)
	want := []backend.ActionRequest{{Repository: "actions/checkout", SHA: checkoutCommit}}
	if !reflect.DeepEqual(task.Actions, want) {
		t.Errorf("actions = %+v, want %+v", task.Actions, want)
	}
	if fills := h.c.ToolchainScanResult().ActionFills; len(fills) != 1 || fills[0].State != "pending" || fills[0].HostName != "late" {
		t.Errorf("fills = %+v, want one pending fill on the host that connected", fills)
	}
}

// Nothing to send is nothing sent: no scan since the controller started, no
// pool asking for the archives, a host that cannot run the pool that asks,
// and an agent too old to understand the task are all left alone.
func TestAHostThatConnectsIsSentNoActionsWhenThereIsNothingToSend(t *testing.T) {
	tests := []struct {
		name     string
		scanned  bool
		asking   bool
		features []string
	}{
		{name: "no scan has run", scanned: false, asking: true, features: []string{agent.FeatureActionCacheFill}},
		{name: "no pool asks for the archives", scanned: true, asking: false, features: []string{agent.FeatureActionCacheFill}},
		{name: "the agent does not advertise the fill", scanned: true, asking: true, features: nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			p := h.pool(h.installation(), "one", "zoomies-one")
			if tc.asking {
				h.keepActionArchives(p)
			}
			if tc.scanned {
				h.scanned(checkoutDemand)
			}
			host := h.hostWith("late", tc.features...)
			h.c.fillCachesOnConnect(h.ctx, host)
			if h.hasTaskOfKind(host.ID, agent.TaskFillActionCache) {
				t.Errorf("a host was sent a fill: %+v", h.tasksFor(host.ID))
			}
		})
	}
}

// A host that drops out and comes back while its fill is still downloading is
// left to finish it: the fill is one task per host.
func TestAHostThatReconnectsDuringAFillIsNotSentASecondOne(t *testing.T) {
	h := newHarness(t)
	h.keepActionArchives(h.pool(h.installation(), "one", "zoomies-one"))
	h.scanned(checkoutDemand)
	host := h.hostWith("flaky", agent.FeatureActionCacheFill)

	h.c.fillCachesOnConnect(h.ctx, host)
	if _, err := h.c.PollTasks(h.ctx, host.ID, 0); err != nil {
		t.Fatalf("PollTasks: %v", err)
	}
	h.c.fillCachesOnConnect(h.ctx, host)

	n := 0
	for _, task := range h.tasksFor(host.ID) {
		if task.Kind == agent.TaskFillActionCache {
			n++
		}
	}
	if n > 1 {
		t.Errorf("%d action fills queued for one host, want at most one", n)
	}
}

// The hook is the heartbeat that finds a host back after it was over its
// window, which is what a restarted agent looks like to the controller.
func TestAHostComingBackAfterBeingGoneIsSentTheScansActions(t *testing.T) {
	h := newHarness(t)
	h.keepActionArchives(h.pool(h.installation(), "one", "zoomies-one"))
	h.scanned(checkoutDemand)
	host := h.hostWith("restarted", agent.FeatureActionCacheFill)

	if _, err := h.c.Heartbeat(h.ctx, host.ID, agent.HeartbeatRequest{
		ProtocolVersion: agent.ProtocolVersion, Features: []string{agent.FeatureActionCacheFill},
	}); err != nil {
		t.Fatalf("Heartbeat: %v", err)
	}
	if h.hasTaskOfKind(host.ID, agent.TaskFillActionCache) {
		t.Fatal("a host that never went away was sent a fill by an ordinary heartbeat")
	}

	h.advance(2 * store.HeartbeatTimeout)
	if _, err := h.c.Heartbeat(h.ctx, host.ID, agent.HeartbeatRequest{
		ProtocolVersion: agent.ProtocolVersion, Features: []string{agent.FeatureActionCacheFill},
	}); err != nil {
		t.Fatalf("Heartbeat: %v", err)
	}
	if !h.hasTaskOfKind(host.ID, agent.TaskFillActionCache) {
		t.Error("a host that came back was not sent the scan's actions")
	}
}

// A process that restarts inside the heartbeat window never reads as an
// absence, and what restarted it may have emptied the host's folders, so a
// change in when the agent started is what sends the fill again. The first
// beat this controller hears is not a restart: it is filled on registering or
// by the scan the controller runs on starting.
func TestAHostWhoseAgentRestartedInsideItsWindowIsSentTheScansActions(t *testing.T) {
	h := newHarness(t)
	h.keepActionArchives(h.pool(h.installation(), "one", "zoomies-one"))
	h.scanned(checkoutDemand)
	host := h.hostWith("quick", agent.FeatureActionCacheFill)
	beat := func(started time.Time) {
		t.Helper()
		if _, err := h.c.Heartbeat(h.ctx, host.ID, agent.HeartbeatRequest{
			ProtocolVersion: agent.ProtocolVersion, Features: []string{agent.FeatureActionCacheFill},
			AgentStartedAt: &started,
		}); err != nil {
			t.Fatalf("Heartbeat: %v", err)
		}
	}

	booted := h.c.Now()
	beat(booted)
	beat(booted)
	if h.hasTaskOfKind(host.ID, agent.TaskFillActionCache) {
		t.Fatal("an agent that had not restarted was sent a fill")
	}

	h.advance(time.Second)
	beat(h.c.Now())
	if !h.hasTaskOfKind(host.ID, agent.TaskFillActionCache) {
		t.Error("an agent that restarted inside its heartbeat window was not sent the scan's actions")
	}
}
