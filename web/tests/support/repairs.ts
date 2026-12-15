/**
 * A stand-in for the controller's API, as far as the Eli repair pages reach it.
 *
 * The repair specs drive the real UI against stubbed answers, so each test says
 * exactly what the controller said (the run's failed jobs, what readiness found,
 * what a job's log held) and then checks what the page did with it, including
 * the writes that must never happen on a read. The helper answers every other
 * request with an empty list, so the shell around the page stays quiet.
 *
 * State is returned, not hidden: a test that needs the controller to change its
 * mind between two reads (the checks passed while the page was open) changes
 * `state` and presses the button again.
 */
import type { Page } from '@playwright/test';
import type { Job, Schemas } from '../../src/lib/api/types';

export type Readiness = Schemas['EliReadiness'];
export type ReadinessJob = NonNullable<Readiness['failed_jobs']>[number];
export type Check = Schemas['EliReadinessCheck'];
export type Repair = Schemas['EliRepair'];

export interface RepairApiState {
  role: 'viewer' | 'operator' | 'admin';
  /** The failed jobs of the run, as `GET /jobs` lists them. */
  jobs: Job[];
  /** What readiness answers; a function sees the query it was asked with. */
  readiness: Readiness | ((query: URLSearchParams) => Readiness);
  /** Error output by GitHub's job id. A status says the controller refused. */
  errorOutput: Record<
    string,
    { lines: string[]; note?: string } | { status: number; message: string }
  >;
  /**
   * The history `GET /assistant/repairs` lists, which is where an active repair is
   * found. The stub answers `group`, `limit` and `offset` as the controller does.
   */
  repairs: Repair[];
  /** What `GET /assistant/repairs/settings` answers: who is linked and the repository policies. */
  settings: Schemas['EliRepairSettings'];
  /** Repair offers. */
  offers: Schemas['EliOpportunity'][];
  /** What starting a repair answers: a status and a body. */
  start: { status: number; body: unknown } | (() => { status: number; body: unknown });
  /**
   * What `GET /assistant/repairs/{id}` answers, by id: the repair, or the status
   * the controller answers with. An id named nowhere here is a 404, which is what
   * a repair that does not exist and one that is not yours both get. A test moves
   * a repair on by replacing its entry and letting the page ask again.
   */
  attempts: Record<string, Repair | { status: number; message: string }>;
  /**
   * What `GET /assistant/repairs/automatic` answers: the repositories that repair
   * themselves, or the status the controller refuses with.
   */
  automatic: Schemas['EliAutomaticRepository'][] | { status: number; message: string };
  /**
   * What `GET /assistant/repairs/watches/repositories` answers: the repository
   * decisions, which is what says what Eli is following and what behaviour each
   * repository is on.
   */
  watchRepositories: Schemas['EliRepairWatchRepository'][];
  /** What `GET /assistant/repairs/watches` answers: one row per watched pull request. */
  watches: Schemas['EliRepairWatch'][];
  /**
   * What a repository admission answers, when it should not do what the
   * controller does. Left null, the stub admits the repository and every pull
   * request the decisions name as open.
   */
  admit:
    ((body: { repo: string; capabilities: string[] }) => { status: number; body: unknown }) | null;
  /**
   * What `POST /assistant/repairs/automatic/stop` answers. Left null, the stub does
   * what the controller does: each repository that is automatic stops being, and
   * leaves the overview and the policies' automatic count; one that is not is
   * `changed: false`.
   */
  stop: ((body: { repos: string[]; then: string }) => { status: number; body: unknown }) | null;
}

export interface RepairApiCalls {
  jobs: URLSearchParams[];
  readiness: URLSearchParams[];
  errorOutput: URLSearchParams[];
  /** The bodies of every `POST /assistant/repairs`. */
  starts: unknown[];
  /** The offer ids and bodies of every accept or dismiss. */
  offerActions: { id: string; body: unknown }[];
  /** The id of every `GET /assistant/repairs/{id}`, in the order they were asked. */
  attempts: string[];
  /** The query of every `GET /assistant/repairs`, which is the history and the running list. */
  lists: URLSearchParams[];
  /** How many times the offers were read. */
  offerReads: number;
  /** How many times the automatic repairs overview was read. */
  automaticReads: number;
  /** The body of every stop. */
  stops: { repos: string[]; then: string }[];
  /** How many times the watched pull requests were read. */
  watchReads: number;
  /** How many times the repository decisions were read. */
  watchRepositoryReads: number;
  /** The bodies of every repository admission. */
  admissions: { repo: string; capabilities: string[] }[];
  /** Every pause, resume or stop of one watch, in the order they were asked. */
  watchChanges: { id: string; action: 'pause' | 'resume' | 'stop'; body: unknown }[];
  /** Every pause or resume of one repository's decision. */
  repositoryChanges: { id: string; action: 'pause' | 'resume' }[];
}

const ACTIVE = ['queued', 'working', 'checking'];

export const SHA = 'a41c9e2f0b7d5c3e8a1f6d4b2c9e7a5f3d1b8c6e';

/** A moment before now, as the ISO timestamp the API answers with. */
const ago = (ms: number): string => new Date(Date.now() - ms).toISOString();

/**
 * A watched pull request as `GET /assistant/repairs/watches` lists it: following
 * both checks and conflicts, with the check evidence of a repository whose lint
 * job failed on the head it is on.
 */
export function watchRow(over: Partial<Schemas['EliRepairWatch']> = {}): Schemas['EliRepairWatch'] {
  return {
    id: 'watch-1',
    installation_id: 'ins_1',
    repo: 'acme/widgets',
    pull_number: 17,
    owner_id: 'user-1',
    checks: true,
    conflicts: true,
    enabled: true,
    head_sha: SHA,
    base_ref: 'main',
    check_state: 'failed',
    check_evidence: JSON.stringify({
      state: 'failed',
      total: 2,
      truncated: false,
      checks: [
        { name: 'test', status: 'completed', conclusion: 'success', app: 'github-actions' },
        { name: 'lint', status: 'completed', conclusion: 'failure', app: 'github-actions' },
      ],
    }),
    conflict_evidence: JSON.stringify({
      number: 17,
      head_sha: SHA,
      base_ref: 'main',
      base_sha: 'b2c3d4',
      mergeable: true,
      mergeable_known: true,
      merge_state: 'clean',
    }),
    last_observed_at: ago(2 * 60_000),
    next_check_at: new Date(Date.now() + 60_000).toISOString(),
    chain_attempts: 1,
    created_at: ago(3 * 3_600_000),
    updated_at: ago(2 * 60_000),
    ...over,
  };
}

/** One repository's watching decision, as `GET /assistant/repairs/watches/repositories` lists it. */
export function watchRepositoryRow(
  over: Partial<Schemas['EliRepairWatchRepository']> = {},
): Schemas['EliRepairWatchRepository'] {
  return {
    id: 'decrepo-1',
    installation_id: 'ins_1',
    repo: 'acme/widgets',
    owner_id: 'user-1',
    checks: true,
    conflicts: true,
    enabled: true,
    last_discovered_at: ago(5 * 60_000),
    created_at: ago(3 * 3_600_000),
    updated_at: ago(5 * 60_000),
    ...over,
  };
}

/**
 * The commit a repair in the world is working on. It is not the head readiness
 * reports (`SHA`): a repair on the very commit a page is about is the one that page
 * follows, so a world whose running repair sat on `SHA` would move the repair page to
 * the attempt before anything could be audited on it.
 */
export const EARLIER_HEAD = '3f9c1d7a5b2e4c8d6a0f1e9b7d5c3a2e4f6b8d0c';

const CHECK_ORDER: Check['code'][] = [
  'identity',
  'provider',
  'installation',
  'access',
  'policy',
  'pull',
  'checks',
  'permissions',
];

export const allOk = (): Check[] =>
  CHECK_ORDER.map((code): Check => ({ code, status: 'ok', message: `${code} is fine.` }));

/**
 * The checks as the controller answers when `code` stops it: the rest are never reached.
 * `blocker` is the code of the blocker that stopped it, which says why, not only where.
 */
export function stoppedAt(code: Check['code'], message: string, blocker?: string): Check[] {
  const at = CHECK_ORDER.indexOf(code);
  return CHECK_ORDER.map((c, i): Check =>
    i < at
      ? { code: c, status: 'ok', message: `${c} is fine.` }
      : i === at
        ? { code: c, status: 'blocked', message, ...(blocker ? { blocker } : {}) }
        : { code: c, status: 'unchecked', message: 'Not checked yet.' },
  );
}

export function readiness(over: Partial<Readiness> = {}): Readiness {
  return {
    ready: true,
    repo: 'acme/widgets',
    pull_number: 17,
    head_sha: SHA,
    pull: {
      number: 17,
      title: 'Retry transient 502s',
      author: 'dana',
      branch: 'fix/registry-retry',
      base: 'main',
      url: 'https://github.com/acme/widgets/pull/17',
      open: true,
    },
    provider: 'My provider',
    model: 'my-model',
    allow_workflows: false,
    blockers: [],
    checks: allOk(),
    ...over,
  };
}

/**
 * A readiness that stopped at one check, as the controller answers it. A check
 * before the pull request is looked up leaves the pull request, its number and
 * its head unknown, because the controller does not look them up for someone it
 * has not shown may see the repository.
 */
export function blockedAt(
  code: Check['code'],
  message: string,
  over: Partial<Readiness> = {},
): Readiness {
  const unknown: Partial<Readiness> =
    CHECK_ORDER.indexOf(code) < CHECK_ORDER.indexOf('pull')
      ? { pull: undefined, pull_number: 0, head_sha: '' }
      : {};
  return readiness({
    ready: false,
    blockers: [{ code, message }],
    checks: stoppedAt(code, message),
    ...unknown,
    ...over,
  });
}

/** A failed job of run 482, as Zoomies lists it. */
export function failedJob(over: Job = {}): Job {
  return {
    id: 'job_unit',
    github_job_id: 9001,
    run_event: 'pull_request',
    github_run_id: 482,
    repo: 'acme/widgets',
    workflow: 'CI',
    job_name: 'Go (api-2)',
    state: 'completed',
    conclusion: 'failure',
    fault_domain: 'workflow',
    html_url: 'https://github.com/acme/widgets/actions/runs/482/job/9001',
    head_branch: 'fix/registry-retry',
    head_sha: SHA,
    run_number: 482,
    run_attempt: 1,
    completed_at: new Date(Date.now() - 14 * 60_000).toISOString(),
    pool_id: 'pool_linux',
    pool_name: 'linux-xl',
    runner_id: 'run_xl3',
    runner_name: 'zoomies-linux-xl-3',
    duration_ms: 192_000,
    failed_step: {
      number: 7,
      name: 'Run go test -race ./internal/...',
      status: 'completed',
      conclusion: 'failure',
    },
    steps: [
      { number: 1, name: 'Set up job', status: 'completed', conclusion: 'success' },
      {
        number: 7,
        name: 'Run go test -race ./internal/...',
        status: 'completed',
        conclusion: 'failure',
      },
      { number: 8, name: 'Upload coverage', status: 'completed', conclusion: 'skipped' },
    ],
    ...over,
  };
}

export const lintJob = (): Job =>
  failedJob({
    id: 'job_lint',
    github_job_id: 9002,
    job_name: 'Lint',
    html_url: 'https://github.com/acme/widgets/actions/runs/482/job/9002',
    failed_step: {
      number: 5,
      name: 'Run staticcheck ./...',
      status: 'completed',
      conclusion: 'failure',
    },
    steps: undefined,
    duration_ms: 41_000,
  });

export async function mockRepairApi(
  page: Page,
  options: Partial<RepairApiState> = {},
): Promise<{ state: RepairApiState; calls: RepairApiCalls }> {
  page.on('pageerror', (error) => {
    throw error;
  });
  const state: RepairApiState = {
    role: 'admin',
    jobs: [],
    readiness: readiness(),
    errorOutput: {},
    repairs: [],
    offers: [],
    start: { status: 202, body: { id: 'rep-1' } },
    attempts: {},
    settings: { identities: [], policies: [] },
    automatic: [],
    stop: null,
    watchRepositories: [],
    watches: [],
    admit: null,
    ...options,
  };
  const calls: RepairApiCalls = {
    jobs: [],
    readiness: [],
    errorOutput: [],
    starts: [],
    offerActions: [],
    attempts: [],
    lists: [],
    offerReads: 0,
    automaticReads: 0,
    stops: [],
    watchReads: 0,
    watchRepositoryReads: 0,
    admissions: [],
    watchChanges: [],
    repositoryChanges: [],
  };

  await page.route('**/api/v1/**', async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const path = url.pathname.replace(/^\/api\/v1/, '');
    const method = request.method();
    // These fixtures own the reads; live frames must not replace their state.
    if (path === '/events') return route.abort('connectionfailed');
    const json = (body: unknown, status = 200) => route.fulfill({ status, json: body });

    if (path === '/meta') {
      return json({ auth_disabled: false, bootstrap_required: false, version: 'dev' });
    }
    if (path === '/auth/session') {
      return json({ kind: 'session', id: 'user-1', name: 'Operator', role: state.role });
    }
    if (path === '/jobs' && method === 'GET') {
      calls.jobs.push(url.searchParams);
      return json({ items: state.jobs, total: state.jobs.length });
    }
    if (path === '/assistant/repairs/readiness') {
      calls.readiness.push(url.searchParams);
      const answer =
        typeof state.readiness === 'function' ? state.readiness(url.searchParams) : state.readiness;
      return json(answer);
    }
    if (path === '/assistant/repairs/error-output') {
      calls.errorOutput.push(url.searchParams);
      const answer = state.errorOutput[url.searchParams.get('job_id') ?? ''];
      if (!answer)
        return json({
          lines: [],
          note: 'GitHub no longer has this log, or the job printed no error lines.',
        });
      if ('status' in answer) {
        return json({ error: { code: 'conflict', message: answer.message } }, answer.status);
      }
      return json(answer);
    }
    if (path === '/assistant/repairs' && method === 'POST') {
      calls.starts.push(request.postDataJSON());
      const answer = typeof state.start === 'function' ? state.start() : state.start;
      return json(answer.body, answer.status);
    }
    if (path === '/assistant/repairs' && method === 'GET') {
      calls.lists.push(url.searchParams);
      const group = url.searchParams.get('group');
      const rows = state.repairs.filter((row) =>
        group === 'active'
          ? ACTIVE.includes(row.state)
          : group === 'needs_action'
            ? ['failed', 'blocked', 'checks_failed', 'interrupted', 'unverified'].includes(
                row.state,
              ) &&
              !state.repairs.some(
                (newer) =>
                  newer.repo.toLowerCase() === row.repo.toLowerCase() &&
                  newer.pull_number === row.pull_number &&
                  (Date.parse(newer.created_at) > Date.parse(row.created_at) ||
                    (newer.created_at === row.created_at && newer.id > row.id)),
              )
            : group === 'attention'
              ? !ACTIVE.includes(row.state) && row.state !== 'succeeded'
              : group === 'passed'
                ? row.state === 'succeeded'
                : true,
      );
      const limit = Number(url.searchParams.get('limit') ?? 50);
      const offset = Number(url.searchParams.get('offset') ?? 0);
      return json({ items: rows.slice(offset, offset + limit), total: rows.length });
    }
    if (path === '/assistant/repairs/opportunities' && method === 'GET') {
      calls.offerReads += 1;
      return json({ items: state.offers });
    }
    if (path.startsWith('/assistant/repairs/opportunities/') && method === 'POST') {
      const id = path.slice('/assistant/repairs/opportunities/'.length);
      const body = request.postDataJSON();
      calls.offerActions.push({ id, body });
      // An offer that has been acted on is no longer offered, as the controller has it.
      if (body?.action === 'dismiss')
        state.offers = state.offers.filter((offer) => offer.id !== id);
      return json({ repair: { id: 'rep-offer' } });
    }
    if (path === '/assistant/repairs/automatic' && method === 'GET') {
      calls.automaticReads += 1;
      if (!Array.isArray(state.automatic)) {
        return json(
          { error: { code: 'internal', message: state.automatic.message } },
          state.automatic.status,
        );
      }
      return json({ repositories: state.automatic });
    }
    if (path === '/assistant/repairs/automatic/stop' && method === 'POST') {
      const body = request.postDataJSON() as { repos: string[]; then: string };
      calls.stops.push(body);
      if (state.stop) {
        const answer = state.stop(body);
        return json(answer.body, answer.status);
      }
      const before = Array.isArray(state.automatic) ? state.automatic : [];
      const results = body.repos.map((repo) => ({
        repo,
        changed: before.some((row) => row.repo === repo),
      }));
      state.automatic = before.filter((row) => !body.repos.includes(row.repo));
      state.settings = {
        ...state.settings,
        policies: state.settings.policies.map((policy) =>
          !body.repos.includes(policy.repo) || !policy.automatic
            ? policy
            : body.then === 'off'
              ? { ...policy, enabled: false }
              : { ...policy, automatic: false, ask_first: true },
        ),
      };
      return json({ results });
    }
    if (path === '/assistant/repairs/watches/repositories' && method === 'GET') {
      calls.watchRepositoryReads += 1;
      const repo = url.searchParams.get('repo');
      const wanted = url.searchParams.get('state');
      const rows = state.watchRepositories.filter(
        (row) =>
          (!repo || row.repo.toLowerCase() === repo.toLowerCase()) &&
          (!wanted || (wanted === 'enabled' ? row.enabled : !row.enabled)),
      );
      return json({ items: rows });
    }
    if (path === '/assistant/repairs/watches/repositories' && method === 'POST') {
      const body = request.postDataJSON() as { repo: string; capabilities: string[] };
      calls.admissions.push(body);
      if (state.admit) {
        const answer = state.admit(body);
        return json(answer.body, answer.status);
      }
      const checks = body.capabilities.includes('checks');
      const conflicts = body.capabilities.includes('conflicts');
      const decision: Schemas['EliRepairWatchRepository'] = {
        id: `decrepo-${state.watchRepositories.length + 1}`,
        installation_id: 'ins_1',
        repo: body.repo,
        owner_id: 'user-1',
        checks,
        conflicts,
        enabled: true,
        created_at: ago(60_000),
        updated_at: ago(1000),
      };
      state.watchRepositories = [
        ...state.watchRepositories.filter((row) => row.repo !== body.repo),
        decision,
      ];
      // One open pull request, as a backfill of a repository with one would find.
      state.watches = [
        ...state.watches.filter((row) => row.repo !== body.repo),
        watchRow({ repo: body.repo, checks, conflicts, pull_number: 41 }),
      ];
      return json(
        {
          decision,
          report: {
            admitted: state.watches.filter((row) => row.repo === body.repo),
            excluded: [],
            existing: 0,
            capped: false,
          },
        },
        201,
      );
    }
    const repositoryChange =
      /^\/assistant\/repairs\/watches\/repositories\/([^/]+)\/(pause|resume)$/.exec(path);
    if (repositoryChange && method === 'POST') {
      const id = decodeURIComponent(repositoryChange[1]!);
      const action = repositoryChange[2] as 'pause' | 'resume';
      calls.repositoryChanges.push({ id, action });
      const decision = state.watchRepositories.find((row) => row.id === id);
      if (!decision) {
        return json({ error: { code: 'not_found', message: 'no such repository watch' } }, 404);
      }
      state.watchRepositories = state.watchRepositories.map((row) =>
        row.id === id ? { ...row, enabled: action === 'resume' } : row,
      );
      const updated = state.watchRepositories.find((row) => row.id === id)!;
      return action === 'pause'
        ? json(updated)
        : json({
            decision: updated,
            report: { admitted: [], excluded: [], existing: 0, capped: false },
          });
    }
    if (path === '/assistant/repairs/watches' && method === 'GET') {
      calls.watchReads += 1;
      const repo = url.searchParams.get('repo');
      const rows = state.watches.filter(
        (row) => !repo || row.repo.toLowerCase() === repo.toLowerCase(),
      );
      return json({ items: rows, total: rows.length });
    }
    if (path === '/assistant/repairs/watches' && method === 'POST') {
      const body = request.postDataJSON() as {
        repo: string;
        pull_number: number;
        installation_id: string;
        capabilities: string[];
      };
      const row = watchRow({
        repo: body.repo,
        pull_number: body.pull_number,
        checks: body.capabilities.includes('checks'),
        conflicts: body.capabilities.includes('conflicts'),
      });
      state.watches = [...state.watches, row];
      return json(row, 201);
    }
    const watchChange = /^\/assistant\/repairs\/watches\/([^/]+)\/(pause|resume|stop)$/.exec(path);
    if (watchChange && method === 'POST') {
      const id = decodeURIComponent(watchChange[1]!);
      const action = watchChange[2] as 'pause' | 'resume' | 'stop';
      calls.watchChanges.push({ id, action, body: request.postDataJSON() });
      const row = state.watches.find((item) => item.id === id);
      if (!row) return json({ error: { code: 'not_found', message: 'no such watch' } }, 404);
      const next: Schemas['EliRepairWatch'] =
        action === 'resume'
          ? { ...row, enabled: true, paused_reason: undefined, stop_reason: undefined }
          : action === 'pause'
            ? {
                ...row,
                enabled: false,
                paused_reason: (request.postDataJSON() as { reason?: string })?.reason,
                stop_reason: undefined,
              }
            : {
                ...row,
                enabled: false,
                paused_reason: undefined,
                stop_reason: (request.postDataJSON() as { reason?: string })?.reason,
              };
      state.watches = state.watches.map((item) => (item.id === id ? next : item));
      return json(next);
    }
    if (path === '/assistant/repairs/settings') {
      return json(state.settings);
    }
    const attempt = /^\/assistant\/repairs\/([^/]+)$/.exec(path);
    if (attempt && method === 'GET') {
      const id = decodeURIComponent(attempt[1]!);
      calls.attempts.push(id);
      const answer = state.attempts[id];
      if (!answer) {
        return json(
          { error: { code: 'not_found', message: 'there is no repair with that id' } },
          404,
        );
      }
      if ('status' in answer) {
        return json({ error: { code: 'internal', message: answer.message } }, answer.status);
      }
      return json(answer);
    }
    return json({ items: [] });
  });

  return { state, calls };
}

/** A repair as `GET /assistant/repairs/{id}` answers: a person's request, still failing. */
export function repairRow(over: Partial<Repair> = {}): Repair {
  return {
    id: 'rep-1',
    installation_id: 'ins_1',
    repo: 'acme/widgets',
    head_sha: SHA,
    commit_sha: '',
    user_id: 'user-1',
    github_login: 'dana',
    provider_id: 'prv_1',
    trigger: 'mention',
    state: 'failed',
    message: '',
    pull_number: 17,
    job_id: 0,
    run_id: 482,
    github_user_id: 42,
    comment_id: 0,
    created_at: '2026-10-18T09:20:00Z',
    updated_at: '2026-10-18T09:21:08Z',
    ...over,
  };
}

/** What a repair kept of the failure it was asked about: the pull request, the run and two jobs. */
export function keptCase(over: Partial<NonNullable<NonNullable<Repair['details']>['case']>> = {}) {
  return {
    pull_title: 'Retry transient 502s',
    pull_url: 'https://github.com/acme/widgets/pull/17',
    author: 'dana',
    branch: 'fix/registry-retry',
    run_url: 'https://github.com/acme/widgets/actions/runs/482',
    workflow: 'CI',
    run_number: 482,
    jobs: [
      {
        name: 'Go (api-2)',
        step: 'Run go test -race ./internal/...',
        url: 'https://github.com/acme/widgets/actions/runs/482/job/9001',
        duration_ms: 192_000,
      },
      {
        name: 'Lint',
        step: 'Run staticcheck ./...',
        url: 'https://github.com/acme/widgets/actions/runs/482/job/9002',
        duration_ms: 41_000,
      },
    ],
    ...over,
  };
}

/** A repair offer, as `GET /assistant/repairs/opportunities` lists it. */
export function offerRow(over: Partial<Schemas['EliOpportunity']> = {}): Schemas['EliOpportunity'] {
  return {
    id: 'opp-1',
    repo: 'acme/widgets',
    installation_id: 'ins_1',
    pull_number: 17,
    head_sha: SHA,
    run_id: 482,
    title: 'Retry transient 502s',
    state: 'open',
    created_at: new Date(Date.now() - 6 * 60_000).toISOString(),
    updated_at: new Date(Date.now() - 6 * 60_000).toISOString(),
    ...over,
  };
}

/** Who is linked: the signed-in person (`user-1` in the stub) with their GitHub account. */
export function linkedAs(login: string, confirmed = true): Schemas['EliRepairSettings'] {
  return {
    identities: [{ user_id: 'user-1', github_user_id: 42, github_login: login, confirmed }],
    policies: [],
  };
}

/** A repository that repairs itself, as `GET /assistant/repairs/automatic` lists it. */
export function automaticRow(
  over: Partial<Schemas['EliAutomaticRepository']> = {},
): Schemas['EliAutomaticRepository'] {
  return {
    repo: 'acme/widgets',
    installation_id: 'ins_1',
    provider_id: 'prv_1',
    provider_name: 'Team provider',
    model: 'team-model',
    allow_workflows: false,
    running: 0,
    ...over,
  };
}

/** The policy behind such a row, as `GET /assistant/repairs/settings` lists it for an administrator. */
export function automaticPolicy(
  repo: string,
  over: Partial<Schemas['EliRepairPolicy']> = {},
): Schemas['EliRepairPolicy'] {
  return {
    repo,
    installation_id: 'ins_1',
    provider_id: 'prv_1',
    enabled: true,
    automatic: true,
    ask_first: false,
    allow_workflows: false,
    ...over,
  };
}

/** Settings for an administrator who is linked and has these repositories on Automatic. */
export function settingsWithAutomatic(...repos: string[]): Schemas['EliRepairSettings'] {
  return { ...linkedAs('dana'), policies: repos.map((repo) => automaticPolicy(repo)) };
}

/**
 * A controller with something on every Eli repair page: an offer, a repair that
 * is running and one that has finished, the failed jobs of a run and a log for
 * one of them. The accessibility, phone and hostile-input specs audit the pages
 * against it, so what they audit is each page with its content on and not its
 * empty state.
 */
export async function mockRepairWorld(page: Page, over: Partial<RepairApiState> = {}) {
  const case_ = keptCase();
  const running = repairRow({
    id: 'rep-run',
    state: 'working',
    head_sha: EARLIER_HEAD,
    created_at: new Date(Date.now() - 63_000).toISOString(),
    updated_at: new Date(Date.now() - 2000).toISOString(),
    details: { stage: 'prepare_fix', model: 'my-model', source_bytes: 38_912, case: case_ },
  });
  const done = repairRow({
    id: 'rep-done',
    state: 'failed',
    head_sha: EARLIER_HEAD,
    message: 'Eli could not produce a supported fix.',
    details: {
      stage: 'prepare_fix',
      failure_code: 'unsupported_fix',
      model: 'my-model',
      source_bytes: 38_912,
      case: case_,
      steps: [
        {
          input_tokens: 21_400,
          output_tokens: 1800,
          usage_reported: true,
          request_bytes: 80_312,
          elapsed_ms: 41_000,
        },
        {
          input_tokens: 0,
          output_tokens: 0,
          usage_reported: false,
          request_bytes: 91_234,
          elapsed_ms: 9000,
        },
      ],
    },
  });
  // A repair the repository's own policy started, which has since failed its checks.
  const automatic = repairRow({
    id: 'rep-auto',
    trigger: 'automatic',
    github_login: '',
    user_id: '',
    state: 'checks_failed',
    head_sha: EARLIER_HEAD,
    commit_sha: 'b7d3e9150c2a4f8e6d1b0a93c5e7f2a4d6b8c0e1',
    message: 'Checks failed on Eli’s commit b7d3e91.',
    details: { stage: 'watch_ci', model: 'my-model', source_bytes: 21_000, case: case_ },
  });
  return mockRepairApi(page, {
    role: 'admin',
    settings: {
      ...linkedAs('dana'),
      policies: [
        automaticPolicy('acme/widgets'),
        automaticPolicy('acme/site'),
        automaticPolicy('acme/docs'),
      ],
    },
    jobs: [failedJob(), lintJob()],
    offers: [offerRow()],
    repairs: [running, done, automatic],
    attempts: { 'rep-run': running, 'rep-done': done, 'rep-auto': automatic },
    readiness: readiness({ policy_mode: 'automatic' }),
    // One of each thing the panel can say: a repository that cannot run, one with
    // a repair behind it, and one that is working and has a repair going.
    automatic: [
      automaticRow({
        repo: 'acme/site',
        provider_id: '',
        provider_name: '',
        model: '',
        problem:
          'No installation provider is set for this repository, so automatic repairs cannot start. Choose one in setup.',
      }),
      automaticRow({
        repo: 'acme/docs',
        last: {
          id: 'rep-auto',
          state: 'checks_failed',
          pull_number: 88,
          updated_at: new Date(Date.now() - 50 * 60_000).toISOString(),
        },
      }),
      automaticRow({
        repo: 'acme/widgets',
        running: 1,
        last: {
          id: 'rep-auto',
          state: 'checks_failed',
          pull_number: 17,
          updated_at: new Date(Date.now() - 2 * 3_600_000).toISOString(),
        },
      }),
    ],
    // One repository following two pull requests, one of each kind of work, and
    // one that stopped, so the Watching section has every shape on it.
    watchRepositories: [
      watchRepositoryRow(),
      watchRepositoryRow({ id: 'decrepo-2', repo: 'acme/site', conflicts: false }),
      watchRepositoryRow({ id: 'decrepo-3', repo: 'acme/docs', enabled: false }),
    ],
    watches: [
      watchRow({ last_observed_at: new Date(Date.now() - 2 * 60_000).toISOString() }),
      watchRow({
        id: 'watch-2',
        pull_number: 18,
        check_state: 'passed',
        check_evidence: JSON.stringify({
          state: 'passed',
          total: 1,
          truncated: false,
          checks: [{ name: 'test', status: 'completed', conclusion: 'success' }],
        }),
        chain_attempts: 0,
      }),
      watchRow({
        id: 'watch-3',
        repo: 'acme/site',
        pull_number: 21,
        checks: true,
        conflicts: false,
        check_state: 'failed',
        chain_attempts: 3,
        chain_stopped_reason:
          'Eli has made three repair attempts for this watched pull request. A person needs to look at the remaining failure.',
      }),
      watchRow({
        id: 'watch-4',
        repo: 'acme/docs',
        pull_number: 5,
        enabled: false,
        stop_reason: 'The pull request was closed or merged, so watching stopped.',
      }),
    ],
    errorOutput: {
      '9001': {
        lines: ['--- FAIL: TestRegistryRetries (0.31s)', 'client_test.go:88: got 1, want 3'],
      },
    },
    ...over,
  });
}

/**
 * The pages of the Eli repairs experience, for the specs that audit every one.
 * `ready` is what proves a page has its content and is not still reading it, and
 * `stubbed` says whether the page is audited against `mockRepairWorld` or
 * against the real controller the other pages are audited against.
 */
export const REPAIR_PAGES = [
  {
    path: '/repairs',
    heading: 'Eli repairs',
    stubbed: true,
    ready: (page: Page) => page.getByRole('region', { name: 'Needs you' }),
  },
  {
    // A run nothing is repairing: arriving on one that is moves the page to that repair.
    path: '/repairs/new?repo=acme%2Fsite&run=9',
    heading: 'CI failed on PR #17',
    stubbed: true,
    // Only this page has the decision card; the attempt has a "What failed" of its own.
    ready: (page: Page) => page.getByRole('complementary', { name: 'Next step' }),
  },
  {
    path: '/repairs/rep-run',
    heading: 'Retry transient 502s',
    stubbed: true,
    ready: (page: Page) => page.getByRole('region', { name: 'Progress' }),
  },
  {
    path: '/repairs/rep-done',
    heading: 'Retry transient 502s',
    stubbed: true,
    ready: (page: Page) => page.getByRole('region', { name: 'What to try next' }),
  },
  {
    // A repair the repository's policy started, with the card that says where that stands.
    path: '/repairs/rep-auto',
    heading: 'Retry transient 502s',
    stubbed: true,
    ready: (page: Page) => page.getByRole('region', { name: 'Automatic repairs on acme/widgets' }),
  },
  {
    path: '/repairs/setup',
    heading: 'Repair settings',
    stubbed: false,
    // Setup now leads with the repositories an administrator came to choose;
    // the optional personal account card is folded below it.
    ready: (page: Page) => page.getByRole('heading', { name: 'Choose repositories' }),
  },
] as const;
