package controller

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/eyupio/zoomies/internal/config"
	"github.com/eyupio/zoomies/internal/store"
)

// Two things an operator looking at the numbers sees that nothing in the controller
// said: a workflow that fails at the same step every time it runs, and a job that
// has got much slower than it was. Neither is the fleet's fault by itself, and
// neither has a change the controller can make -- so both are information, with no
// remedy, and both say whose to fix and what to look at. They exist because the
// person who owns the workflow is not always the person watching the fleet, and the
// fleet is the one place both the failures and the timings are already recorded.

const (
	// failingWindow is how far back a failure counts; failingRuns is how many at
	// the same step make it a pattern rather than a bad commit.
	failingWindow = 6 * time.Hour
	failingRuns   = 3

	// slowerRecent is the window a job's typical time is read over, and slowerBase
	// the week before it that it is compared with. A day against a week, so one
	// busy morning on a shared host is not a regression.
	slowerRecent = 24 * time.Hour
	slowerBase   = 7 * 24 * time.Hour
	// slowerMinJobs is how many measured runs each side needs: a median of three is
	// not evidence. slowerRatio and slowerMinGain are both required, so a one-second
	// job that doubled and a long job that crept up a few percent are both left alone.
	slowerMinJobs = 10
	slowerRatio   = 1.5
	slowerMinGain = 60 * time.Second
)

// slowerFor is how long what the slower-job check found is reused. It reads eight
// days of jobs, which is the dearest thing a pass that someone is watching does
// (about two thirds of one over 10,000 jobs, and more of it the more jobs there
// are), and it sets a day of runs against the week before, which a minute moves
// very little. The rest of the problems list is worked out afresh for every
// request (see problems_flight.go); this check is up to a minute old.
const slowerFor = time.Minute

// slowerMemo is what the slower-job check last found, and when it read the jobs.
type slowerMemo struct {
	mu    sync.Mutex
	read  time.Time
	found []Problem
}

// workflowFailingProblems is jobs.workflow_failing: a job that failed at the same
// step failingRuns times or more in the window and did not succeed once.
func (c *Controller) workflowFailingProblems(ctx context.Context, out *[]Problem) error {
	since := c.Now().Add(-failingWindow)
	base := store.JobFilter{Since: &since, States: []store.JobState{store.JobCompleted}}

	failed := base
	failed.Conclusions = []string{"failure"}
	bad, _, err := c.st.ListJobs(ctx, failed, store.Page{Limit: 500, Sort: "completed_at", Desc: true})
	if err != nil {
		return fmt.Errorf("listing failed jobs: %w", err)
	}
	if len(bad) < failingRuns {
		return nil
	}

	type pattern struct {
		jobs []*store.Job
		step string
	}
	byStep := map[string]*pattern{}
	for _, j := range bad {
		step := "(no step recorded)"
		if st := j.FailedStep(); st != nil {
			step = st.Name
		}
		k := jobKey(j) + "\x00" + step
		if byStep[k] == nil {
			byStep[k] = &pattern{step: step}
		}
		byStep[k].jobs = append(byStep[k].jobs, j)
	}
	var patterns []*pattern
	for _, p := range byStep {
		if len(p.jobs) < failingRuns {
			continue
		}
		// Asked of the store for this job alone: a page of every pass is cut at
		// 500, and the one that matters can be behind them.
		passed := base
		passed.Conclusions = []string{"success"}
		passed.Repos, passed.Workflows, passed.JobNames = []string{p.jobs[0].Repo}, []string{p.jobs[0].Workflow}, []string{p.jobs[0].JobName}
		good, _, err := c.st.ListJobs(ctx, passed, store.Page{Limit: 1})
		if err != nil {
			return fmt.Errorf("listing a failing job's passes: %w", err)
		}
		if len(good) == 0 {
			patterns = append(patterns, p)
		}
	}
	// Most failures first, then by name, so the list does not reorder between passes.
	sort.Slice(patterns, func(i, j int) bool {
		if len(patterns[i].jobs) != len(patterns[j].jobs) {
			return len(patterns[i].jobs) > len(patterns[j].jobs)
		}
		return jobKey(patterns[i].jobs[0]) < jobKey(patterns[j].jobs[0])
	})
	for _, p := range patterns {
		latest := p.jobs[0]
		where := "on this fleet's runners"
		fix := "open the failing step's log in the run, which is the workflow's own: the fleet did nothing wrong here."
		if hostedJob(latest.Labels) {
			where = "on GitHub's hosted runners, not this fleet's"
			fix = "open the failing step's log in the run: this fleet only saw the job, because GitHub runs it. If its output is a missing file or an expired token the fix is in the workflow or the repository's settings."
		}
		*out = append(*out, Problem{
			Code:     "jobs.workflow_failing",
			Severity: config.SeverityInfo,
			Title: fmt.Sprintf("%s in %s has failed at %s %d times in a row",
				workflowText(latest.JobName), workflowText(latest.Repo), workflowText(p.step), len(p.jobs)),
			Detail: fmt.Sprintf("%d runs in the last %s failed at that step and none of the job's runs passed, %s. Workflow %s.",
				len(p.jobs), failingWindow, where, workflowText(latest.Workflow)),
			Fix:        fix,
			TargetKind: "job", TargetID: latest.ID, Since: latest.CompletedAt,
			about: "step " + digest(jobKey(latest), p.step),
		})
	}
	return nil
}

func jobKey(j *store.Job) string { return j.Repo + "\x00" + j.Workflow + "\x00" + j.JobName }

// jobsSlowerProblems is jobs.duration_regressed: a job whose typical run over the
// last day took at least half as long again, and a minute more, than over the week
// before, on the jobs this fleet ran. It reads the jobs at most once in slowerFor.
func (c *Controller) jobsSlowerProblems(ctx context.Context, out *[]Problem) error {
	m := &c.slower
	// Held while the jobs are read, so a request that arrives meanwhile waits for
	// the answer and does not read them a second time.
	m.mu.Lock()
	defer m.mu.Unlock()
	now := c.Now()
	// A clock that has gone back is no reason to trust what was found before it.
	if !m.read.IsZero() && !now.Before(m.read) && now.Sub(m.read) < slowerFor {
		*out = append(*out, m.found...)
		return nil
	}
	var found []Problem
	if err := c.readSlowerJobs(ctx, &found); err != nil {
		// Not kept: the next request reads the jobs again.
		return err
	}
	m.read, m.found = now, found
	*out = append(*out, found...)
	return nil
}

// readSlowerJobs reads the last day of jobs and the week before it, and says which
// jobs got slower.
func (c *Controller) readSlowerJobs(ctx context.Context, out *[]Problem) error {
	now := c.Now()
	recentFrom, baseFrom := now.Add(-slowerRecent), now.Add(-slowerRecent-slowerBase)
	read := func(from, until time.Time) (map[string]store.JobStatsGroup, error) {
		res, err := c.st.JobStatsOf(ctx, store.JobFilter{Since: &from, Until: &until, ManagedOnly: true}, []string{store.GroupByJobName}, store.MeasureDuration)
		if err != nil {
			return nil, fmt.Errorf("reading how long jobs took: %w", err)
		}
		byName := map[string]store.JobStatsGroup{}
		for _, g := range res.Groups {
			byName[g.Keys[store.GroupByJobName]] = g
		}
		return byName, nil
	}
	recent, err := read(recentFrom, now.Add(time.Minute))
	if err != nil {
		return err
	}
	baseline, err := read(baseFrom, recentFrom)
	if err != nil {
		return err
	}
	var names []string
	for name := range recent {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		r, b := recent[name], baseline[name]
		if name == "" || r.Duration.Samples < slowerMinJobs || b.Duration.Samples < slowerMinJobs || r.Duration.P50MS == nil || b.Duration.P50MS == nil {
			continue
		}
		now, was := time.Duration(*r.Duration.P50MS)*time.Millisecond, time.Duration(*b.Duration.P50MS)*time.Millisecond
		if was <= 0 || float64(now) < slowerRatio*float64(was) || now-was < slowerMinGain {
			continue
		}
		*out = append(*out, Problem{
			Code:     "jobs.duration_regressed",
			Severity: config.SeverityInfo,
			// There is one of these per slower job, so each needs an identity of
			// its own: without one the UI cannot tell them apart, and a keyed
			// list of them is a repeated key: a rendering error rather than a
			// cosmetic one, while dismissing one would dismiss them all. The
			// job's name is what the trend was grouped by and is stable from
			// one pass to the next, unlike the durations in the title.
			TargetKind: "job",
			TargetID:   name,
			Title: fmt.Sprintf("%s now takes %s, up from %s",
				workflowText(name), now.Round(time.Second), was.Round(time.Second)),
			Detail: fmt.Sprintf("the typical run of this job over the last %s took %s across %d runs, against %s across %d runs in the %s before. "+
				"The fleet's own failures and memory use are on the Jobs page; this is the job taking longer, whatever the cause.",
				slowerRecent, now.Round(time.Second), r.Duration.Samples, was.Round(time.Second), b.Duration.Samples, slowerBase),
			Fix: "compare a recent run with an older one on the Jobs page: a step that grew points at the workflow or its dependencies, and every step slower together points at the host, " +
				"so group the job's runs by host and by controller version (job_stats, or the Jobs page's filters) to tell which.",
		})
	}
	return nil
}
