-- A busy reusable runner that is drained is taken off GitHub's assignment and left to
-- finish its job; only then is its registration withdrawn and its container stopped.
-- The controller has to know which draining runners are waiting like that across a
-- restart, because the stop it owes them is issued when their job ends, not when the
-- drain began. Zero for every runner drained the way drains always were.
ALTER TABLE runners ADD COLUMN drain_after_job INTEGER NOT NULL DEFAULT 0;
