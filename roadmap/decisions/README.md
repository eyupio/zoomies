# Decision records

One file per decision, numbered in the order they were taken, never renumbered
and never deleted. A decision that is reversed gets a new record that says so
and links back; the old one is marked superseded.

Each record has five parts and no more:

* **Status**: proposed, accepted, superseded by NNNN.
* **Date**, and who took it. A decision the owner has to ratify says so in the
  status line until they have.
* **Context**: the facts that made the decision necessary, with links to the
  code or the evidence. Short.
* **Decision**: one paragraph, in the imperative.
* **Consequences**: what it costs, what it rules out, and what has to change
  because of it.

The decisions the roadmap asks the owner to ratify are listed in
[ROADMAP.md](../../ROADMAP.md) section 4. Records here are numbered in the
order they were written, which is not the roadmap's numbering, and not every
roadmap decision has one: a decision gets a record here when it is ratified or
changed, so that the roadmap's numbered list stays the index and this
directory stays the history.

Decisions 13 to 17 were acted on before their records were written. Assignment
A built them, and most of what they settled is now in shipped migrations,
which decision 7 forbids editing or renaming: `0012` for the installation a
job is attributed to (13); `0013` and `0014` for the controller lease, the
task-issue stamp and the duplicated-agent fence (14); `0017` for the host's
reported resources and the operator's reserve (15); `0015` for the cleanup
record and `0016` for the drain timeout (17). Decision 16 shipped in code
alone and left no schema behind. Of the five, only 15 is still cheap to decide
differently, ZF-103's reporting half landed and its admission half did not,
so how a reservation is fitted, and what a blocked job is told about it, are
still open. Changing any of the other four now means a new record here and a
new migration, never an edit to an old one. All five still lack records, and
until those are written the roadmap's numbered list is the only account of
what was decided.

| Record | Decision | Status |
| --- | --- | --- |
| [0001](0001-planning-documents-live-beside-the-code.md) | Planning documents live in `ROADMAP.md` and `roadmap/`, outside the published site | proposed |
| [0002](0002-choose-the-model-by-what-the-stage-risks.md) | Choose the Claude model and effort by what a stage risks, and record both per package | proposed |
| [0003](0003-windows-runners-are-processes-on-a-host.md) | Windows runners are actions/runner processes on a Windows host, not Windows containers | accepted, at the owner's instruction; shape not separately confirmed |
| [0004](0004-the-fleet-may-re-run-a-job-it-broke.md) | The fleet may re-run a job it broke, if the operator turns it on | accepted, at the owner's instruction |
| [0005](0005-a-stable-automation-contract.md) | Name the routes unattended automation may rely on, and promise their stability | proposed |
| [0006](0006-kennel-club-tracks-repositories-one-at-a-time.md) | Kennel Club tracks repositories one at a time: each is tracked by default, and an administrator can stop tracking one | accepted, at the owner's instruction; the role split not yet ratified |
| [0007](0007-the-repository-page-hosts-ai-context-and-adds-no-switch.md) | The repository page hosts the AI Context card and adds no switch or pause to AI Context | accepted, at the owner's instruction |
| [0008](0008-the-repository-page-leads-with-what-the-fleet-knows.md) | The repository page leads with an Overview of what the fleet knows, built from existing routes | accepted, at the owner's instruction |
| [0009](0009-the-problems-list-says-one-thing-for-kennel-club.md) | The problems list carries one entry for Kennel Club, not one for each exposed repository | accepted, at the owner's instruction |
| [0010](0010-kennel-club-has-a-side-menu-and-the-switch-is-in-it.md) | Kennel Club has a side menu like Settings', and its on/off switch is in it | accepted, at the owner's instruction |
| [0011](0011-an-operator-may-let-zoomies-update-itself.md) | An operator may opt in to updating Zoomies from the web UI, through a consented root-owned helper on each host; narrows decision 25 | accepted, at the owner's instruction; the narrowing of decision 25 not yet put to the owner separately |
| [0012](0012-a-shared-eli-app-is-a-relay-for-mentions-and-nothing-else.md) | A shared Eli GitHub App is a relay for mentions, and nothing else | proposed, for the owner to ratify |
| [0014](0014-test-sharding-is-offered-for-one-native-shard-flag-and-preserves-the-whole-suite.md) | Test sharding is offered for a native shard flag and preserves the whole suite | accepted, at the owner's instruction; Playwright only in the first slice |
| [0015](0015-a-band-draws-its-sentence-in-one-blue.md) | A band draws its sentence beside it as one picture in the brand blue, with a Picture switch in Appearance | accepted, at the owner's instruction |
| [0016](0016-eli-conflict-repair-runs-in-a-separate-git-worker.md) | Eli conflict repair runs in a separate, bounded Git worker image, not in the controller | accepted, at the owner's instruction |
| [0017](0017-the-controller-builds-the-workers-repository.md) | The controller builds the Git worker's repository from each pinned commit's archive, and verifies every tree id it hashes | accepted, on 5 November 2026, by the same instruction that took 0016 |
| [0018](0018-an-agent-runs-the-git-worker.md) | An agent host runs the Git worker image, and pulls that attempt's repository from the controller | accepted, on 5 November 2026, by the same instruction that took 0016 |
| [0019](0019-the-agent-removes-the-runner-images-its-own-pulls-superseded.md) | The agent removes the untagged runner images its own pulls superseded, automatically; narrows ZF-105 and decision 25 | accepted, at the owner's instruction; the new wording on the security page not yet shown to the owner |
| [0020](0020-macos-runners-are-processes-on-a-mac.md) | macOS runners are actions/runner processes on an Apple silicon Mac, not macOS virtual machines or an image catalogue | accepted, on 17 November 2026, on the instruction of the person running the session; ROADMAP.md decision 33 and ZF-247; shape not separately confirmed by the owner |
| [0021](0021-no-external-slot-admission-file-yet.md) | Zoomies does not take an external slot admission file for the process backend yet | accepted, on 27 November 2026, by the maintainers on pull request 1501; recorded when that pull request was closed |
| [0022](0022-a-host-is-not-trusted-with-what-its-merge-says.md) | A host is not trusted with what its merge says, and only sees source it serves | proposed, for the owner to ratify by merging the change that carries it |
