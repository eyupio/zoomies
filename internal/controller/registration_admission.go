package controller

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/eyupio/zoomies/internal/github"
	"github.com/eyupio/zoomies/internal/scheduler"
)

var errRegistrationHeld = fmt.Errorf("installation rate-limit hold: %w", github.ErrRateLimited)

var errRegistrationDeferred = errors.New("registration admission deferred until a later scheduling pass")

// Admission happens before creating a row or goroutine. The scheduler retains
// excess demand, so a slow installation cannot build an unbounded waiter queue.
func (c *Controller) admitCredentialMint(id string) bool {
	limit := max(1, min(16, c.cfg().Scheduler.RegistrationConcurrency))
	if c.githubHeld(id, c.Now()) {
		return false
	}
	c.githubMu.Lock()
	defer c.githubMu.Unlock()
	if c.Now().Before(c.githubPaused[id]) {
		return false
	}
	if c.credentialMints[id] >= limit {
		// Held at our own limit rather than GitHub's, which is the case
		// nothing else in the fleet can see. Counted so the metric and the
		// problems list can both say it is happening; the caller retains the
		// demand and a later pass takes it.
		c.noteDeferredMintLocked(id)
		return false
	}
	if c.credentialMints == nil {
		c.credentialMints = make(map[string]int)
	}
	c.credentialMints[id]++
	return true
}

func (c *Controller) releaseCredentialMint(id string) {
	c.githubMu.Lock()
	defer c.githubMu.Unlock()
	c.credentialMints[id]--
	if c.credentialMints[id] <= 0 {
		delete(c.credentialMints, id)
	}
}

// noteDeferredMintLocked records one creation held back at the minting limit.
// Called with githubMu held.
func (c *Controller) noteDeferredMintLocked(id string) {
	if c.deferredMints == nil {
		c.deferredMints = make(map[string]int)
		c.deferredSince = make(map[string]time.Time)
	}
	if c.deferredMints[id] == 0 {
		if _, ok := c.deferredSince[id]; !ok {
			c.deferredSince[id] = c.Now()
		}
	}
	c.deferredMints[id]++
	if c.metrics != nil {
		c.metrics.registrationsDeferred.WithLabelValues(id).Inc()
	}
}

// resetDeferredMints clears the last pass's count, keeping the moment the
// holding back started for as long as it is still happening. A pass that
// defers nothing forgets both, so the problem clears itself the moment the
// fleet catches up.
func (c *Controller) resetDeferredMints() {
	c.githubMu.Lock()
	defer c.githubMu.Unlock()
	for id, n := range c.deferredMints {
		if n == 0 {
			delete(c.deferredSince, id)
		}
		c.deferredMints[id] = 0
	}
}

// deferredMintsNow is what the last pass held back, and since when.
func (c *Controller) deferredMintsNow() (map[string]int, map[string]time.Time) {
	c.githubMu.Lock()
	defer c.githubMu.Unlock()
	out := make(map[string]int, len(c.deferredMints))
	since := make(map[string]time.Time, len(c.deferredSince))
	for id, n := range c.deferredMints {
		if n > 0 {
			out[id] = n
			if t, ok := c.deferredSince[id]; ok {
				since[id] = t
			}
		}
	}
	return out, since
}

// turnedAwayFirst puts the creates of pools that admission turned away on the
// last passes ahead of the other creates, the pool turned away longest first,
// and leaves everything else where the scheduler put it. Only creates move, and
// only among the places creates held, so a drain keeps its place.
//
// The scheduler plans a lower tier's fairness share ahead of the higher tier's
// creates so that admission cutting a plan short cannot cut the share out. With
// scheduler.registration_concurrency at its default of one, admission admits one
// create a pass, and while the lower tier has a backlog its share is planned
// first on every pass: it took every admission and the higher tier got none. A
// pool that was turned away is served first on the next pass, so pools take
// turns whenever admission is what limits them, and nothing changes when it is not.
func turnedAwayFirst(actions []scheduler.Action, turnedAway map[string]int) []scheduler.Action {
	if len(turnedAway) == 0 {
		return actions
	}
	var slots []int
	var turned, others []scheduler.Action
	for i, a := range actions {
		if a.Kind != scheduler.ActionCreate {
			continue
		}
		slots = append(slots, i)
		if turnedAway[a.PoolID] > 0 {
			turned = append(turned, a)
		} else {
			others = append(others, a)
		}
	}
	// Only when nothing was turned away is there nothing to order. When every
	// pool was, the ages still decide: admission can still be held by the last
	// pass's request, which turns everyone away, and keeping the scheduler's
	// order then lets the first pool take every admission once it is free.
	if len(turned) == 0 {
		return actions
	}
	// Stable, so pools turned away equally often keep the scheduler's order.
	slices.SortStableFunc(turned, func(a, b scheduler.Action) int { return turnedAway[b.PoolID] - turnedAway[a.PoolID] })
	out := slices.Clone(actions)
	for n, a := range slices.Concat(turned, others) {
		out[slots[n]] = a
	}
	return out
}
