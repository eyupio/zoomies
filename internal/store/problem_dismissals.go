package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ErrTooManyDismissals is what ApplyProblemDismissals returns when the change
// would leave an account holding more than the limit it was given. Nothing of
// the change is applied.
var ErrTooManyDismissals = errors.New("too many dismissed problems")

// ProblemDismissal is one problem, or one kind of problem, an account has put
// away. The store treats Key as opaque: what makes two reports "the same
// problem" is the controller's definition, and a second one here would only drift.
type ProblemDismissal struct {
	Key      string
	Severity string
	// Title is what the problem was called when it was put away.
	Title       string
	DismissedAt time.Time
	// Until is when a snooze ends. Nil is a dismissal that lasts until the
	// client sees the problem resolved.
	Until *time.Time
	// RaisedAt says which time round it was: the stamp the problem carried. Nil on
	// a snooze, and on a dismissal nothing has stamped yet.
	RaisedAt *time.Time
}

// ProblemDismissals returns what the account has put away and that still
// stands. A snooze whose time has passed is spent, so it is deleted here rather
// than returned: reading is the one moment every client passes through, which
// keeps the table from collecting rows nobody will ever look at again.
func (s *Store) ProblemDismissals(ctx context.Context, userID string) ([]ProblemDismissal, error) {
	if !s.readOnly {
		if _, err := s.exec(ctx,
			`DELETE FROM problem_dismissals WHERE user_id = ? AND until IS NOT NULL AND until <= ?`,
			userID, ms(s.Now())); err != nil {
			return nil, err
		}
	}
	rows, err := s.read.QueryContext(ctx,
		`SELECT key, severity, title, dismissed_at, until, raised_at FROM problem_dismissals
		 WHERE user_id = ? ORDER BY dismissed_at, key`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProblemDismissal{}
	for rows.Next() {
		var (
			d     ProblemDismissal
			dAt   int64
			until sql.NullInt64
			since sql.NullInt64
		)
		if err := rows.Scan(&d.Key, &d.Severity, &d.Title, &dAt, &until, &since); err != nil {
			return nil, err
		}
		d.DismissedAt = at(dAt)
		d.Until = atp(until)
		d.RaisedAt = atp(since)
		out = append(out, d)
	}
	return out, rows.Err()
}

// ApplyProblemDismissals adds, replaces and removes an account's dismissals as
// one change. A set for a key already held replaces it, so snoozing a problem
// again with a different length is the same call as the first time. The batch
// is atomic because "dismiss all" is one gesture: half of it applying would
// leave the drawer showing a state nobody chose.
//
// limit bounds what the account holds afterwards, and is checked on the rows
// the transaction actually leaves rather than on arithmetic over the request: a
// removal of a key never held frees nothing, and two requests that each looked
// small beside the count they read would otherwise both fit. The single writer
// is what makes the count inside the transaction the count that is kept.
func (s *Store) ApplyProblemDismissals(ctx context.Context, userID string, set []ProblemDismissal, remove []string, limit int) error {
	return wrapWrite(s.tx(ctx, func(t *sql.Tx) error {
		for _, key := range remove {
			if _, err := t.ExecContext(ctx,
				`DELETE FROM problem_dismissals WHERE user_id = ? AND key = ?`, userID, key); err != nil {
				return err
			}
		}
		for _, d := range set {
			if _, err := t.ExecContext(ctx,
				`INSERT INTO problem_dismissals (user_id, key, severity, title, dismissed_at, until, raised_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(user_id, key) DO UPDATE SET
				 severity=excluded.severity, title=excluded.title, dismissed_at=excluded.dismissed_at,
				 until=excluded.until, raised_at=excluded.raised_at`,
				userID, d.Key, d.Severity, d.Title, ms(d.DismissedAt), msp(d.Until), msp(d.RaisedAt)); err != nil {
				return err
			}
		}
		var held int
		if err := t.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM problem_dismissals WHERE user_id = ?`, userID).Scan(&held); err != nil {
			return err
		}
		if limit > 0 && held > limit {
			return ErrTooManyDismissals
		}
		return nil
	}))
}

// CountProblemDismissals is how many an account holds, for the API to bound
// what one account can keep.
func (s *Store) CountProblemDismissals(ctx context.Context, userID string) (int, error) {
	var n int
	err := s.read.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM problem_dismissals WHERE user_id = ?`, userID).Scan(&n)
	return n, err
}

// ProblemSpells is when each problem the controller is reporting began.
func (s *Store) ProblemSpells(ctx context.Context) (map[string]time.Time, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT key, began_at FROM problem_spells`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var key string
		var began int64
		if err := rows.Scan(&key, &began); err != nil {
			return nil, err
		}
		out[key] = at(began)
	}
	return out, rows.Err()
}

// RecordProblemSpells writes down the problems that began and forgets the ones
// that are over.
func (s *Store) RecordProblemSpells(ctx context.Context, began map[string]time.Time, over []string) error {
	return wrapWrite(s.tx(ctx, func(t *sql.Tx) error {
		for key, when := range began {
			if _, err := t.ExecContext(ctx,
				`INSERT INTO problem_spells (key, began_at) VALUES (?, ?)
				 ON CONFLICT(key) DO UPDATE SET began_at=excluded.began_at`, key, ms(when)); err != nil {
				return err
			}
		}
		for _, key := range over {
			if _, err := t.ExecContext(ctx, `DELETE FROM problem_spells WHERE key = ?`, key); err != nil {
				return err
			}
		}
		return nil
	}))
}

// SettleProblemDismissals brings every account's dismissals into line with the
// problems standing now, given when each began.
//
// One made before problems were stamped is given its problem's stamp, and one kept
// under a name in renamed is moved to the name the problem has now, so that an
// upgrade brings nothing back. With forget, a dismissal whose problem is over, or
// has begun again since, is dropped; a snooze never is, because the person chose
// how long. forget is the caller's to withhold while it cannot tell a problem that
// has cleared from one it has not looked for yet.
//
// kinds holds the names under which every problem of one kind is dismissed, for the
// kinds that have a problem standing. Such a dismissal is of no one problem, so it is
// never stamped, and it is over when its whole kind is.
//
// It reads first and takes the writer only when there is something to do, which
// after the first time is seldom.
func (s *Store) SettleProblemDismissals(ctx context.Context, spells map[string]time.Time, kinds map[string]bool, renamed map[string]string, forget bool) error {
	type change struct {
		user, key, to string
		began         *time.Time
		// raised is the stamp the row was judged by.
		raised sql.NullInt64
		drop   bool
	}
	rows, err := s.read.QueryContext(ctx, `SELECT user_id, key, until, raised_at FROM problem_dismissals`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var changes []change
	for rows.Next() {
		var c change
		var until sql.NullInt64
		if err := rows.Scan(&c.user, &c.key, &until, &c.raised); err != nil {
			return err
		}
		c.to = c.key
		if to, ok := renamed[c.key]; ok {
			c.to = to
		}
		began, standing := spells[c.to]
		switch {
		case until.Valid || kinds[c.key]:
		case standing && !c.raised.Valid:
			c.began = &began
		case forget && (!standing || c.raised.Int64 != ms(began)):
			c.drop = true
		}
		if c.drop || c.began != nil || c.to != c.key {
			changes = append(changes, c)
		}
	}
	if err := rows.Err(); err != nil || len(changes) == 0 {
		return err
	}
	return wrapWrite(s.tx(ctx, func(t *sql.Tx) error {
		for _, c := range changes {
			var err error
			if c.drop {
				// Only the row that was judged: the person may have dismissed the
				// problem again since it was read.
				_, err = t.ExecContext(ctx, `DELETE FROM problem_dismissals
					WHERE user_id = ? AND key = ? AND until IS NULL AND raised_at IS ?`, c.user, c.key, c.raised)
			} else {
				// Where both names are held the later decision wins, as it does
				// when the same name is dismissed twice.
				if c.to != c.key {
					if _, err := t.ExecContext(ctx, `DELETE FROM problem_dismissals WHERE user_id = ? AND key = ? AND dismissed_at <
						(SELECT dismissed_at FROM problem_dismissals WHERE user_id = ? AND key = ?)`, c.user, c.to, c.user, c.key); err != nil {
						return err
					}
				}
				_, err = t.ExecContext(ctx, `UPDATE OR IGNORE problem_dismissals SET key = ?, raised_at = COALESCE(?, raised_at)
					WHERE user_id = ? AND key = ?`, c.to, msp(c.began), c.user, c.key)
				if err == nil && c.to != c.key {
					_, err = t.ExecContext(ctx, `DELETE FROM problem_dismissals WHERE user_id = ? AND key = ?`, c.user, c.key)
				}
			}
			if err != nil {
				return err
			}
		}
		return nil
	}))
}
