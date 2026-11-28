# 0021: Zoomies does not take an external slot admission file yet

**Status**: accepted, on 27 November 2026, by the maintainers in their reply on
[pull request 1501](https://github.com/eyupio/zoomies/pull/1501); recorded on
28 November 2026 so that the suggestion outlives the pull request, which was
closed when the next release was prepared.

**Date**: 2026-11-28.

## Context

[Pull request 1501](https://github.com/eyupio/zoomies/pull/1501), from jai, came
out of a fleet of Apple silicon Macs that run GitHub Actions jobs natively
through the `process` backend, on hosts another scheduler also puts work on. It
carried two things.

The first was a shutdown fix: a runner's directory and capacity must not be
freed while the workers its listener started are still alive. Main already
killed a finished runner's process group once the agent reaped it. What was
left, a runner adopted after an agent restart whose worker outlives its
listener, went in with the release that followed, credited to that pull request.
Its change of the macOS stop signal from INT to TERM did not: nothing here has
run on a Mac, and it is the author's to bring back with the reason.

The second was an admission file. `agent.process_admission_file` named a JSON
policy (a slot directory, a capacity of 0 to 64, an expiry, and environment to
give each job). Before a runner registered, the backend took a lock on the slot
directory, counted the numbered slot directories in it, refused the create as
busy when the capacity was taken, and otherwise made a slot directory holding
the runner's path and its owner's pid. A cooperating scheduler on the same host
used the same lock and directory, so the two shared one count, and lowering the
capacity drained work without killing it. A slot was released when the runner's
directory was removed, and kept when the process that owned it could not be
verified as gone.

## Decision

Not taken as written. Zoomies has one source of truth for what a host can run:
the capacity the agent reports and the scheduler places against. A second one,
read from a file another program writes, is a new external protocol, and it
would be carried for every operator to serve the one arrangement it was built
for.

What would reopen it:

* an issue that describes the problem, which as understood is a host shared
  with another scheduler, so that a fit with the existing capacity model can be
  looked for first (a host's slots lowered live, or a cordon another program can
  set, may already be enough);
* if a file is still the answer, the parts that belonged to one fleet have to
  come from the policy and not the code: the `CI_SLOT` variable, and the `tmp`
  directory made in every runner;
* it is Unix only (it rests on `flock`), and would need to say so in the
  setting and refuse on Windows, as the pull request did.

## Consequences

An operator who shares a Mac between Zoomies and another scheduler has no way to
make the two agree on a count, and has to size `agent.slots` for the worst case
or keep the admission file in a fork, which is what the pull request's author
was told is fine.
