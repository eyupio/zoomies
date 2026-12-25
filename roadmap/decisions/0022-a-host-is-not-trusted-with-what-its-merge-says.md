# 0022: A host is not trusted with what its merge says, and only sees source it serves

**Status**: proposed, for the owner to ratify by merging the change that carries
it.

**Date**: 2026-12-25, after a security review.

## Context

[0018](0018-an-agent-runs-the-git-worker.md) has an agent's host run the Git
worker and post back the merged files, and the controller publishes them. It left
two things unsaid, and the code got both wrong.

* The controller published whatever the answer held. A host is where jobs run, and
  anybody with its token could answer for it, so either could put any file on a
  contributor's branch, workflows included, or leave the target's changes out of a
  commit that names the target as its parent.
* Any host with the feature was asked. One that served only another installation's
  pools was sent the whole source of a repository it had nothing to do with.

## Decision

Check every file of a worker's answer against the controller's own copy of the
three commits, and publish nothing that they do not account for. Where only the
target changed a file the merge has no choice, so the file must be the target's
exactly and must be there. Where both sides did, the controller merges the lines
itself and accepts the file only when the two agree; any other goes to the model,
from the controller's text and never the host's. Give a repository only to the
controller's own host, or to one an enabled pool of the same installation could
place a runner on.

## Consequences

The controller keeps the repository until it has dealt with the answer, not until
the answer arrives. It also holds a small line merge in `internal/conflictresolve`.
That is a check on Git's answer and not the pure-Go merge
[0016](0016-eli-conflict-repair-runs-in-a-separate-git-worker.md) refused: what it
cannot confirm it never decides, and a disagreement costs a question to the model
or a person's attention.

An installation with no pool on a host that can run the worker, on a controller
without a host of its own, gets no conflict repairs. The log says what to add.
