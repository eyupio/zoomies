/**
 * What happens to a running job when its runner is drained or removed, said the
 * same way by every dialog that can cause it.
 *
 * The controller gives the job the drain grace and then stops the runner, which
 * fails it, and it stops the runner at once when it cannot first ask GitHub to
 * send that runner no more work. The Drain dialog said so and the Remove dialog
 * promised that nothing was interrupted, for the same call to the controller.
 */
const GRACE = 'the drain grace (five minutes by default) to finish';
const AT_ONCE = 'If GitHub cannot first be asked to send no more work, the job is stopped at once.';

/** For one runner, which has one job. */
export const JOB_GRACE = `The job it is running now has ${GRACE}. If it takes longer, the runner is stopped and GitHub marks that job failed. ${AT_ONCE}`;

/** For several, after a sentence that has said how many there are. */
export const EACH_JOB_GRACE = `Each job has ${GRACE}; any that takes longer is stopped, and GitHub marks it failed. ${AT_ONCE}`;

/** Once it has been asked for, when the page cannot tell which of these it will be. */
export const AFTER_GRACE =
  'It stops when its job ends, or sooner if the drain grace runs out or GitHub could not be asked to send it no more work.';

/** Under the box that skips the grace, for one runner and for a whole pool. */
export const FORCE_HELP =
  'Without this, a running job has the drain grace to finish before its runner is stopped. With it, the job is interrupted now.';
