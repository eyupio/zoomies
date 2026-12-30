package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"
)

// maxProblemKey is what the API and an account's dismissals hold of a key.
const maxProblemKey = 300

// keyedByTitle is the codes whose title is the only thing that tells two of them
// apart. Some are raised once for each weakened setting of one pool or each
// container backend of one host, and the rest once for each entry of a list that
// is one setting: a backup destination, a trusted proxy, an allowed origin, a pool
// the fleet could not make. Every one of those titles is a fixed sentence naming
// what it is about, never one built from a count that changes between passes. A
// code raised several times with a count in its title is given a target or an
// about instead, as controller.loop_panicked and jobs.duration_regressed are.
var keyedByTitle = map[string]bool{
	"pool.dangerous":                 true,
	"host.limits_unenforceable":      true,
	"host.shared_folder_unmounted":   true,
	"pool.auto_blocked":              true,
	"proxy.trust_everyone":           true,
	"origins.insecure":               true,
	"egress.private_target":          true,
	"backup.remote_insecure":         true,
	"backup.remote_plaintext":        true,
	"backup.remote_passphrase_short": true,
	"backup.remote_shadowed":         true,
	"backup.remote_unreadable":       true,
	"backup.remote_failed":           true,
}

// problemKey is what makes two reports of a problem the same problem.
//
// It is built from what the problem is about and not from its prose: "5 webhook
// deliveries were rejected" becoming "6 webhook deliveries were rejected" is the
// same fault, and asking about it again every minute is the nagging a dismissal
// exists to stop.
func problemKey(p Problem) string {
	kind, id := p.TargetKind, p.TargetID
	if p.about != "" {
		kind, id = "about", p.about
	}
	return joinProblemKey(p, kind, id)
}

// exampleKey is the key a problem had while it was filed under its newest example,
// which is what a dismissal made before then was kept under.
func exampleKey(p Problem) string { return joinProblemKey(p, p.TargetKind, p.TargetID) }

func joinProblemKey(p Problem, kind, id string) string {
	title := ""
	if keyedByTitle[p.Code] {
		title = p.Title
	}
	key := strings.Join([]string{p.Code, kind, id, p.Setting, title}, "|")
	if len(key) > maxProblemKey {
		key = p.Code + "|" + digest(key)
	}
	return key
}

// kindKey is the name a dismissal of every problem of one kind is kept under.
func kindKey(code string) string { return "type:" + code }

// DismissalKeys is every name a dismissal covering one of these problems goes by:
// each problem's own, and its kind's.
func DismissalKeys(items []Problem) map[string]bool {
	out := make(map[string]bool, 2*len(items))
	for _, p := range items {
		out[p.Key], out[kindKey(p.Code)] = true, true
	}
	return out
}

// digest stands in for text that is too long for a key, or that whoever wrote the
// workflow chose.
func digest(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:16])
}

const (
	// problemLookEvery is how often the list is worked out when nobody has asked
	// for it, so that a fault clearing is noticed with every browser closed.
	problemLookEvery = 2 * time.Minute
	// problemOverAfter is how long a problem has to be gone before the next one is
	// a new one. A host that misses one heartbeat, or a queue that drains and
	// refills, has not been fixed.
	problemOverAfter = 5 * time.Minute
	// problemSettleIn is how long after it starts a controller goes without calling
	// anything over. Much of the list is worked out from what the loops have seen
	// since the start, so in the first minutes a problem may only be unread.
	problemSettleIn = 15 * time.Minute
)

// problemSpells remembers when each problem began, this time round. See the
// migration that added the table for why it is the controller's to say.
type problemSpells struct {
	mu sync.Mutex
	// began is nil until it has been read from the database.
	began map[string]time.Time
	// gone is when each problem in began was first missing from a whole list.
	gone map[string]time.Time
	// since is when this controller first looked, looked is when it last saw the
	// whole list, and settled when it last put the accounts' dismissals right.
	since, looked, settled time.Time
}

// stampProblems gives every problem its key and the moment it was raised, and
// notices the ones that are over. whole is false for a list with a section
// missing, from which nothing can be told to have cleared.
//
// When the database cannot say or keep when a problem began, the list goes out
// without stamps: a stamp nobody can repeat would make every problem new on every
// pass, and a dismissal treats a problem with none as the one it was made on.
func (c *Controller) stampProblems(ctx context.Context, items []Problem, whole bool) {
	for i := range items {
		items[i].Key = problemKey(items[i])
	}
	if c.leaseLost.Load() != nil {
		// Another controller is keeping these now.
		return
	}
	s := &c.spells
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := c.stampLocked(ctx, s, items, whole); err != nil {
		c.log.Warn("could not keep when the current problems began, so dismissing one may not last", "error", err)
	}
}

func (c *Controller) stampLocked(ctx context.Context, s *problemSpells, items []Problem, whole bool) error {
	// The precision the database keeps, so that a stamp reads the same after a
	// restart.
	now := c.Now().UTC().Truncate(time.Millisecond)
	if s.began == nil {
		began, err := c.st.ProblemSpells(ctx)
		if err != nil {
			return fmt.Errorf("reading when problems began: %w", err)
		}
		s.began, s.gone, s.since = began, map[string]time.Time{}, now
	}
	// A clock put back leaves these ahead of it, and nothing would be called over
	// until it had caught up.
	if s.since.After(now) {
		s.since = now
	}
	for key, first := range s.gone {
		if first.After(now) {
			s.gone[key] = now
		}
	}

	present, fresh := make(map[string]bool, len(items)), map[string]time.Time{}
	for _, p := range items {
		present[p.Key] = true
		delete(s.gone, p.Key)
		if _, ok := s.began[p.Key]; !ok {
			fresh[p.Key] = now
		}
	}
	var over []string
	if whole {
		for key := range s.began {
			if present[key] {
				continue
			}
			first, ok := s.gone[key]
			switch {
			case !ok:
				s.gone[key] = now
			case now.Sub(first) >= problemOverAfter && now.Sub(s.since) >= problemSettleIn:
				over = append(over, key)
			}
		}
	}
	if len(fresh)+len(over) > 0 {
		if err := c.st.RecordProblemSpells(ctx, fresh, over); err != nil {
			return fmt.Errorf("saving when problems began: %w", err)
		}
	}
	for key, when := range fresh {
		s.began[key] = when
	}
	for _, key := range over {
		delete(s.began, key)
		delete(s.gone, key)
	}
	for i := range items {
		began := s.began[items[i].Key]
		items[i].RaisedAt = &began
	}

	if !whole {
		return nil
	}
	s.looked = now
	if !s.settled.IsZero() && now.Sub(s.settled).Abs() < problemLookEvery {
		return nil
	}
	renamed := map[string]string{}
	for _, p := range items {
		if old := exampleKey(p); old != p.Key {
			renamed[old] = p.Key
		}
	}
	kinds := map[string]bool{}
	for key := range s.began {
		code, _, _ := strings.Cut(key, "|")
		kinds[kindKey(code)] = true
	}
	if err := c.st.SettleProblemDismissals(ctx, s.began, kinds, renamed, now.Sub(s.since) >= problemSettleIn); err != nil {
		return fmt.Errorf("bringing dismissed problems up to date: %w", err)
	}
	s.settled = now
	return nil
}

// lookForProblems works the list out when nobody has lately, for what
// stampProblems learns from it.
func (c *Controller) lookForProblems(ctx context.Context, now time.Time) {
	c.spells.mu.Lock()
	looked := c.spells.looked
	c.spells.mu.Unlock()
	if !looked.IsZero() && now.Sub(looked).Abs() < problemLookEvery {
		return
	}
	if _, err := c.SharedProblems(ctx); err != nil {
		c.log.Warn("could not look for problems that have cleared", "error", err)
	}
}
