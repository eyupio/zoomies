package controller

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/eyupio/zoomies/internal/analysis"
	"github.com/eyupio/zoomies/internal/config"
	"github.com/eyupio/zoomies/internal/naming"
	"github.com/eyupio/zoomies/internal/scheduler"
	"github.com/eyupio/zoomies/internal/store"
)

// A pool with no runner kept warm starts one for each job it gets, and a job that
// arrives into a burst waits for the runners ahead of it to be made. The median
// hides it -- most jobs find a runner free, or one made in seconds -- while the
// slowest few wait many minutes, which is the number a developer waiting on a
// build feels. poolsUnderPressure reads the median on purpose, so that a
// single slow start does not move a size; this reads the tail on purpose, because
// the cure is different: not a bigger slot, but a runner already running.
const (
	// queueTailWait is how long the slowest twentieth of a pool's jobs have to
	// have waited for it to count. Five minutes is long enough that it is not a
	// pull of a cold image, and short enough to be seen before it is a complaint.
	queueTailWait = 5 * time.Minute
	// queueTailJobs is how many jobs that is read over, so that a quiet pool's one
	// slow job is not a pattern.
	queueTailJobs = 10
	// queueWarmRunners is how many runners the remedy keeps warm: enough to take
	// the first of a burst without being a standing cost worth arguing about.
	queueWarmRunners = 2
	// queueCeilingWait is how long a job has waited behind a pool's maximum before
	// it is worth saying. A maximum is there to make jobs take turns, and a quarter
	// of an hour is longer than a turn usually is.
	queueCeilingWait = 15 * time.Minute
)

// heldByCap reports whether a pool the controller keeps has the maximum an operator
// capped it at. Any other maximum of such a pool is its hosts' slots, which nobody
// chose and nobody can raise.
func heldByCap(p *store.Pool) bool {
	return p.FromHosts() && p.AutoCap > 0 && p.MaxRunners >= p.AutoCap
}

// poolsAtMaximum is pool.at_maximum: a pool with every runner it may have, a job
// that has been waiting behind them, and a host that would take another. The
// plan calls that pool satisfied, so nothing else says why the job is waiting. It
// is not raised when no host has a slot and the room for one more runner, because
// then the fleet is busy and a higher maximum would change nothing. There is no
// remedy to apply: somebody chose the maximum, and it may be there for the bill or
// for what the jobs share. A pool the controller keeps is left out unless its cap
// is what holds it.
//
// It returns the pools it raised one for.
func (c *Controller) poolsAtMaximum(ctx context.Context, out *[]Problem, pools []*store.Pool) (map[string]bool, error) {
	plan, _ := c.getLastPlan()
	if plan == nil {
		return nil, nil
	}
	full := map[string]scheduler.PoolPlan{}
	live := 0
	for _, pp := range plan.Pools {
		live += pp.Current
		if pp.Unserved > 0 && pp.Blocked == "" && pp.Failing == "" && pp.Held == "" {
			full[pp.PoolID] = pp
		}
	}
	if limit := c.cfg().Limits.Runners; len(full) == 0 || (limit > 0 && live >= limit) {
		// At limits.runners it is the fleet that is at its maximum, and a pool's
		// would change nothing.
		return nil, nil
	}
	jobs, err := c.st.ListQueuedJobs(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing queued jobs: %w", err)
	}
	hosts, err := c.fleetHosts(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing hosts: %w", err)
	}
	now := c.Now()
	raised := map[string]bool{}
	for _, p := range pools {
		pp, ok := full[p.ID]
		capped := heldByCap(p)
		if !ok || !p.Enabled || (p.FromHosts() && !capped) || pp.Current < p.MaxRunners {
			continue
		}
		var oldest *store.Job
		for _, j := range jobs {
			if j.PoolID == p.ID && (oldest == nil || j.QueuedAt.Before(oldest.QueuedAt)) {
				oldest = j
			}
		}
		if oldest == nil || now.Sub(oldest.QueuedAt) < queueCeilingWait {
			continue
		}
		sized := sizingPool(p, c.cfg().Runners)
		at := slices.IndexFunc(hosts, func(h *store.Host) bool {
			promised, ok := c.reservedOn(h.ID)
			return ok && h.Free() > 0 && scheduler.HostCanRun(h, sized, now) && scheduler.HostHasRoom(h, sized, promised)
		})
		if at < 0 {
			continue
		}
		// The CLI and the API name a pool by its ID.
		raise := fmt.Sprintf("raise the maximum (the pool editor's Scale step, or zoomies pools edit %s --max %d)", p.ID, p.MaxRunners+1)
		if capped {
			raise = fmt.Sprintf("raise or remove the pool's cap (in the pool's own settings, or zoomies pools edit %s --cap %d, where 0 is no cap)", p.ID, p.AutoCap+1)
		}
		raised[p.ID] = true
		*out = append(*out, Problem{
			Code:     "pool.at_maximum",
			Severity: config.SeverityWarning,
			Title:    fmt.Sprintf("pool %s is at its maximum with %s waiting", p.Name, plural(pp.QueuedMatched, "job")),
			Detail: fmt.Sprintf("it has all %s its maximum allows, and the oldest job has waited %s. Host %s could take another runner of this pool now.",
				plural(p.MaxRunners, "runner"), analysis.Words(now.Sub(oldest.QueuedAt)), naming.ForSentence(hosts[at].Name)),
			Fix:        raise + ". If it is there on purpose, nothing is wrong: the jobs take turns.",
			TargetKind: "pool", TargetID: p.ID,
		})
	}
	return raised, nil
}

// heldAtMaximum reports whether a pool's jobs spent more of their waiting behind its
// maximum than on anything else. That the pool was at it is not enough: a burst that
// exactly fills the maximum is, for as long as its own runners take to start.
func (c *Controller) heldAtMaximum(ctx context.Context, p *store.Pool, since time.Time) (bool, error) {
	now := c.Now()
	// limits.job_stats_window may be shorter than the period, and is a refusal to a
	// caller that can ask again for less.
	since = later(since, now.Add(-c.cfg().Limits.JobStatsSpan()))
	f, err := c.AnalyseQueueWait(ctx, AnalysisWindow{Since: since, Until: now}, p.ID)
	if err != nil {
		return false, fmt.Errorf("working out what pool %s's jobs waited for: %w", p.Name, err)
	}
	return f.Dominant == string(analysis.CausePoolCeiling), nil
}

// poolQueueWaitProblems is pool.queue_wait_high: a pool whose tail waited for a
// runner while it keeps none warm and has room to, with the minimum that would.
func (c *Controller) poolQueueWaitProblems(ctx context.Context, out *[]Problem) error {
	pools, err := c.fleetPools(ctx)
	if err != nil {
		return fmt.Errorf("listing pools: %w", err)
	}
	atMaximum, err := c.poolsAtMaximum(ctx, out, pools)
	if err != nil {
		return err
	}
	since := c.Now().Add(-pressureWindow)
	stats, err := c.st.JobStatsOf(ctx, store.JobFilter{Since: &since}, []string{store.GroupByPool}, store.MeasureQueueWait)
	if err != nil {
		return fmt.Errorf("reading how long jobs waited: %w", err)
	}
	byPool := map[string]store.JobStatsGroup{}
	for _, g := range stats.Groups {
		byPool[g.Keys[store.GroupByPool]] = g
	}
	for _, p := range pools {
		// A pool the controller keeps works its minimum out from the hosts, so there
		// is no number here to propose; and a pool somebody has already given a
		// minimum has decided how warm it wants to be.
		if !p.Enabled || p.FromHosts() || atMaximum[p.ID] || p.MinRunners > 0 || p.MaxRunners <= 1 {
			continue
		}
		g, ok := byPool[p.ID]
		w := g.QueueWait
		if !ok || w.Samples < queueTailJobs || w.P95MS == nil || time.Duration(*w.P95MS)*time.Millisecond < queueTailWait {
			continue
		}
		tail := time.Duration(*w.P95MS) * time.Millisecond
		room, err := c.poolRoom(ctx, p)
		if err != nil {
			return fmt.Errorf("sizing pool %s's minimum: %w", p.Name, err)
		}
		warm := min(queueWarmRunners, p.MaxRunners, room.Runners)
		median := "under half a minute"
		if w.P50MS != nil {
			median = (time.Duration(*w.P50MS) * time.Millisecond).Round(time.Second).String()
		}
		problem := Problem{
			Code:     "pool.queue_wait_high",
			Severity: config.SeverityInfo,
			Title: fmt.Sprintf("pool %s: one job in twenty waited %s or more for a runner, with none kept warm",
				p.Name, tail.Round(time.Second)),
			Detail: fmt.Sprintf("over the last %s, %d jobs waited a median of %s but the slowest twentieth waited %s. The pool keeps no runner warm (minimum 0), so a job that arrives in a burst waits for the runners ahead of it to be made.",
				pressureWindow, w.Samples, median, tail.Round(time.Second)),
			TargetKind: "pool",
			TargetID:   p.ID,
		}
		if warm < 1 {
			problem.Fix = "no host that reaches this pool has room for a runner of it, so a minimum would not start: see the hosts' capacities and runner sizes."
			*out = append(*out, problem)
			continue
		}
		held, err := c.heldAtMaximum(ctx, p, since)
		if err != nil {
			return err
		}
		if held {
			// Keeping a runner warm takes one of the places the pool had run out of.
			problem.Title = fmt.Sprintf("pool %s: one job in twenty waited %s or more behind its maximum", p.Name, tail.Round(time.Second))
			problem.Detail = fmt.Sprintf("over the last %s, %d jobs waited a median of %s but the slowest twentieth waited %s. Most of that waiting was while the pool was at its maximum of %d, for other jobs to finish.",
				pressureWindow, w.Samples, median, tail.Round(time.Second), p.MaxRunners)
			problem.Fix = fmt.Sprintf("raise the pool's maximum: its hosts have room for %s.", plural(room.Runners, "runner"))
			if room.Runners <= p.MaxRunners {
				problem.Fix = fmt.Sprintf("its hosts have room for %s, so a higher maximum needs another host first, or runners that ask for less.", plural(room.Runners, "runner"))
			}
			*out = append(*out, problem)
			continue
		}
		problem.Fix = fmt.Sprintf("keep %d warm (the pool editor's Scale step, or zoomies pools edit %s --min %d). A warm runner is idle capacity held for the pool, so this trades a little of the hosts' room for the first jobs of a burst starting at once.",
			warm, p.ID, warm)
		problem.Remedy = newRemedy(RemedyPoolUpdate, p.ID, fmt.Sprintf("Keep %s warm", plural(warm, "runner")),
			fmt.Sprintf("the pool's hosts have room for %s, and the first %d jobs of a burst start without waiting", plural(room.Runners, "runner"), warm),
			map[string]any{"min_runners": warm}, nil)
		if problem.Remedy != nil {
			// The request replaces none of the pool's resources or profile, so there
			// is no object an edit since could be put back by it: it has no base, and
			// an apply compares none.
			problem.Remedy.Base = ""
		}
		*out = append(*out, problem)
	}
	return nil
}
