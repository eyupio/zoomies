-- Whether a docker-in-docker runner was created with its pool's typed size as the
-- pair's (pool resources.pair_size), divided between the runner and its daemon by
-- an agent that does so. The charge of a runner is the size it was given, and a
-- pool whose setting is changed while reusable runners live would otherwise have
-- them charged by the setting it has now: once where they hold the figure twice,
-- or twice where they hold it once. Zero is a runner whose typed size went to
-- each container in full, which every runner before this column was.
ALTER TABLE runners ADD COLUMN pair_sized INTEGER NOT NULL DEFAULT 0;
