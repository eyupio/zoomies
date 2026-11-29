package controller

import (
	"context"
	"fmt"
	"maps"
	"math"

	"github.com/eyupio/zoomies/internal/agent"
	"github.com/eyupio/zoomies/internal/config"
	"github.com/eyupio/zoomies/internal/naming"
)

// noteDiskPause records that a host's agent says its disk reserve is holding new
// runners back, or forgets the host when it says nothing. An agent that says
// nothing has recovered, or was rolled back to a release that does not know the
// reserve, and holding the old report would go on telling an operator about a
// pause that is over.
func (c *Controller) noteDiskPause(hostID string, p *agent.DiskPause) {
	c.diskMu.Lock()
	defer c.diskMu.Unlock()
	if p == nil {
		delete(c.diskPauses, hostID)
		return
	}
	if c.diskPauses == nil {
		c.diskPauses = map[string]agent.DiskPause{}
	}
	c.diskPauses[hostID] = *p
}

// diskPausesFor is the latest pause of each host in live, forgetting every other
// host: a deleted host would otherwise stand in the map for the life of the
// process.
func (c *Controller) diskPausesFor(live map[string]bool) map[string]agent.DiskPause {
	c.diskMu.Lock()
	defer c.diskMu.Unlock()
	for id := range c.diskPauses {
		if !live[id] {
			delete(c.diskPauses, id)
		}
	}
	return maps.Clone(c.diskPauses)
}

// diskReserveProblems is host.disk_reserve: a host that is heartbeating, and whose
// agent says the disk reserve (agent.disk.stop_free_gib) is holding its new
// runners back. Without it the pause shows only as every backend being
// unavailable, which reads as a broken runtime on a healthy host.
func (c *Controller) diskReserveProblems(ctx context.Context, out *[]Problem) error {
	hosts, err := c.fleetHosts(ctx)
	if err != nil {
		return fmt.Errorf("listing hosts: %w", err)
	}
	live := make(map[string]bool, len(hosts))
	for _, h := range hosts {
		live[h.ID] = true
	}
	pauses := c.diskPausesFor(live)
	if len(pauses) == 0 {
		return nil
	}
	now := c.Now()
	for _, h := range hosts {
		p, ok := pauses[h.ID]
		// A host that has stopped heartbeating is host.unhealthy's to say, and what
		// it last reported about its disk is not known to still be true.
		if !ok || h.Retired || !h.Healthy(now) {
			continue
		}
		*out = append(*out, diskReserveProblem(h.ID, h.Name, p))
	}
	return nil
}

// diskReserveProblem is the entry for one host. Every figure in it is a number
// the agent sent, formatted here: what an agent sends is not trusted to be
// rendered as it arrives, so nothing it says in words reaches the operator.
func diskReserveProblem(hostID, hostName string, p agent.DiskPause) Problem {
	var detail string
	switch {
	case p.Unmeasured:
		detail = fmt.Sprintf("Its agent could not measure the free space on the work directory's filesystem, and a reserve of %s that waved work through when it could not see the disk would fail exactly when it is needed.", diskFigure(p.ReserveGiB))
	default:
		detail = fmt.Sprintf("The work directory's filesystem has %s free, below the reserve of %s.", diskFigure(p.FreeGiB), diskFigure(p.ReserveGiB))
	}
	return Problem{
		Code:     "host.disk_reserve",
		Severity: config.SeverityWarning,
		Title:    naming.ForSentence(hostName) + " is taking no new runners because its disk is short",
		Detail: detail + " Runners already there carry on and finish. The host is healthy and its container runtime is " +
			"not at fault; the backends show as unavailable only so that an older controller stops placing work there.",
		Fix: "free space on the host's work directory (old runner folders, build caches and images are the usual cause), or lower agent.disk.stop_free_gib on it. " +
			"The reserve measures the filesystem holding agent.work_dir only, so it suits a host running the process backend.",
		Setting:    "agent.disk.stop_free_gib",
		TargetKind: "host",
		TargetID:   hostID,
	}
}

// diskFigure is a figure an agent sent, as GiB to one decimal place, or "an unknown
// amount" if it is not a usable number, so a bad figure cannot put nonsense in
// front of an operator.
func diskFigure(v float64) string {
	// The ceiling is far past any disk and keeps a figure like 1e308, which
	// is valid JSON, from printing three hundred digits into the drawer.
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1<<30 {
		return "an unknown amount"
	}
	return fmt.Sprintf("%.1f GiB", v)
}
