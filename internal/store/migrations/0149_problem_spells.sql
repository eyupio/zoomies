-- When each problem on the list began, this time round.
--
-- A dismissal covers the fault somebody read, and not the same fault coming back
-- next week. Only a browser could tell the two apart, by watching the fault clear,
-- so with every tab closed the second one stayed hidden. The controller is always
-- looking. began_at is the stamp it puts on a problem, and a dismissal keeps the
-- stamp of the problem it was made on: a different one is a different time. It is
-- a table and not memory because a restart must not make every standing problem new.
CREATE TABLE problem_spells (
    key      TEXT    PRIMARY KEY,
    began_at INTEGER NOT NULL
);

-- raised_at is NULL for a snooze, which covers its problem however often it comes
-- and goes, and for a dismissal from before this, which the controller stamps.
-- title is what the problem was called, for the drawer to name a snooze whose
-- problem has cleared.
ALTER TABLE problem_dismissals ADD COLUMN raised_at INTEGER;
ALTER TABLE problem_dismissals ADD COLUMN title TEXT NOT NULL DEFAULT '';
