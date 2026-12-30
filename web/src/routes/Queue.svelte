<script lang="ts">
  import { tick } from 'svelte';
  import PageBand from '$lib/bands/PageBand.svelte';
  import type { BandStat } from '$lib/bands/stats';
  import { revealHash } from '$lib/bands/jump';
  import BandQueueTrend from '$lib/bands/BandQueueTrend.svelte';
  import { openSlots } from '$lib/hosts/slots';
  import { queueLine } from '$lib/bands/lines';
  import { readableJobName, readableJobText } from '$lib/jobs/name';
  import ChartPanel from '$lib/components/ChartPanel.svelte';
  import Tooltip from '$lib/components/Tooltip.svelte';
  import StateBreakdown from '$lib/insights/StateBreakdown.svelte';

  import { ListOrdered, Bookmark, X } from '@lucide/svelte';
  import {
    controlProvisioning,
    getJobFacets,
    listProvisioning,
    selectProvisioning,
    toQuery,
  } from '$lib/api/client';
  import type { Job, ProvisioningStatus, Query } from '$lib/api/types';
  import { events } from '$lib/api/sse';
  import { NO_VALUE, formatDuration, joinWords } from '$lib/format';
  import { router } from '$lib/router';
  import { fleet } from '$lib/state/fleet.svelte';
  import { QUEUE_STATUS_LABELS } from '$lib/status';
  import { session } from '$lib/state/session.svelte';
  import { toasts } from '$lib/state/toasts.svelte';
  import ActivityStatus from '$lib/jobs/ActivityStatus.svelte';
  import { queuedActivity } from '$lib/jobs/activity-status';
  import { blockSummary, isBlocked, poolBlock } from '$lib/pools/block';
  import { QUEUE_DEFAULT_QUERY } from '$lib/queue/default-query';
  import { prefs } from '$lib/state/prefs.svelte';
  import { viewport } from '$lib/state/viewport.svelte';
  import Button from '$lib/components/Button.svelte';
  import PageHeader from '$lib/components/PageHeader.svelte';
  import DataGrid from '$lib/components/DataGrid.svelte';
  import type { BulkAction, GridColumn, GridQuery } from '$lib/components/DataGrid.svelte';
  import RowActions from '$lib/components/RowActions.svelte';
  import type { RowAction } from '$lib/components/RowActions.svelte';
  import ConfirmDialog from '$lib/components/ConfirmDialog.svelte';
  import Dialog from '$lib/components/Dialog.svelte';
  import Field from '$lib/components/Field.svelte';
  import Input from '$lib/components/Input.svelte';
  import Select from '$lib/components/Select.svelte';
  import Duration from '$lib/components/Duration.svelte';
  import JobFilters, { EMPTY_JOB_FILTERS } from '$lib/jobs/JobFilters.svelte';
  import type { JobFilterState } from '$lib/jobs/JobFilters.svelte';
  import FilterChips from '$lib/components/FilterChips.svelte';
  import Panel from '$lib/components/Panel.svelte';
  import {
    queueChipSelection,
    queueEyebrow,
    queueStatusChips,
    queueTotal,
  } from '$lib/queue/status-chips';
  import JobDrawer from '$lib/jobs/JobDrawer.svelte';
  import JobLabels from '$lib/jobs/JobLabels.svelte';
  import GitHubLink from '$lib/jobs/GitHubLink.svelte';
  import { startOfMoment, endOfMoment } from '$lib/jobs/DateRange.svelte';
  import {
    jobProvisioningActions,
    PROVISIONING_ACTIONS,
    provisioningActionLabel,
    provisioningDescription,
  } from '$lib/jobs/provisioning';
  import type { ProvisioningAction as Action } from '$lib/jobs/provisioning';

  type Status = ProvisioningStatus;
  // The search stays in view and the rest of the filters fold behind a summary,
  // as on Jobs: on a phone the controls otherwise filled the screen and the
  // queue itself was entirely below the fold.
  // Classic has the same small screen: the viewport decides, not the style.
  const compact = $derived(viewport.phone);
  // The labels come from the shared map so the button here, the Jobs page's
  // filter chip and the badge on a job row all call the same state the same
  // thing.
  const statuses: { value: Status; label: string; hint: string }[] = [
    {
      value: 'ready',
      label: QUEUE_STATUS_LABELS.ready,
      hint: 'Waiting for a runner in the normal order',
    },
    {
      value: 'expedited',
      label: QUEUE_STATUS_LABELS.expedited,
      hint: 'Prioritised within pool priority',
    },
    {
      value: 'paused',
      label: QUEUE_STATUS_LABELS.paused,
      hint: 'Demand paused until you resume it',
    },
    {
      value: 'deleted',
      label: QUEUE_STATUS_LABELS.deleted,
      hint: 'Removed demand · can be restored',
    },
  ];
  // The verbs, icons and refusals are the ones the Workflows page uses on a
  // run and on the jobs inside it, from the module both read.
  const actions = PROVISIONING_ACTIONS;
  /** How many of several chosen items a confirmation names before it counts. */
  const NAMED = 3;
  const canOperate = $derived(session.can('operator'));
  const filters = $derived<JobFilterState>({
    ...EMPTY_JOB_FILTERS,
    q: router.param('q'),
    repo: router.paramList('repo'),
    workflow: router.paramList('workflow'),
    pool_id: router.paramList('pool_id'),
    label: router.paramList('label'),
    since: router.param('since'),
    until: router.param('until'),
    unmatched: router.param('unmatched') === 'true',
  });
  const provisioning = $derived(
    router.paramList('provisioning').length
      ? router
          .paramList('provisioning')
          .filter((s): s is Status => statuses.some((v) => v.value === s))
      : [...QUEUE_DEFAULT_QUERY.provisioning],
  );
  const branch = $derived(router.param('branch'));
  // Whether an empty list may be the filters' doing. Every default status being
  // shown is the whole queue, with Removed beside them or without it.
  const narrowed = $derived(
    Boolean(filters.q || filters.since || filters.until || filters.unmatched || branch) ||
      [filters.repo, filters.workflow, filters.pool_id, filters.label].some((v) => v.length > 0) ||
      QUEUE_DEFAULT_QUERY.provisioning.some((status) => !provisioning.includes(status)),
  );
  const query = $derived<Query<'listProvisioning'>>({
    q: filters.q,
    repo: filters.repo,
    workflow: filters.workflow,
    pool_id: filters.pool_id,
    label: filters.label,
    branch: branch ? [branch] : [],
    provisioning,
    since: startOfMoment(filters.since),
    until: endOfMoment(filters.until),
    unmatched: filters.unmatched || undefined,
  });
  let liveKey = $state(0);
  let counts = $state<Record<string, number>>({});
  let total = $state(0);
  let pageRows = $state<Job[]>([]);
  let facets = $state<{ repos?: string[]; workflows?: string[] }>({});
  let snapshot = $state<string[]>([]);
  let selecting = $state(false);
  let selectionSaid = $state<HTMLElement>();
  let selectionAbort: AbortController | undefined;
  let selectedJob = $state<Job | null>(null);
  let drawerOpen = $state(false);
  let pending = $state<{ action: Action; ids: string[]; name: string; which: string } | null>(null);
  let confirmOpen = $state(false);
  let settle: ((ok: boolean) => void) | undefined;
  let report = $state<{ changed: number; failed: { id: string; error?: string }[] } | null>(null);

  $effect(() => {
    const abort = new AbortController();
    getJobFacets(abort.signal)
      .then((v) => (facets = v))
      .catch(() => {});
    return () => {
      abort.abort();
      selectionAbort?.abort();
      settle?.(false);
    };
  });
  $effect(() =>
    events.subscribe('job.updated', (job) => {
      liveKey += 1;
      if (selectedJob?.id === job.id) selectedJob = job;
    }),
  );
  $effect(() => events.subscribe('resync', () => (liveKey += 1)));
  $effect(() => {
    toQuery(query);
    snapshot = [];
    selectionAbort?.abort();
    selecting = false;
  });
  const labelOptions = $derived(
    [
      ...new Set([
        ...fleet.pools.flatMap((p) => p.labels ?? []),
        ...pageRows.flatMap((j) => j.labels ?? []),
        ...filters.label,
      ]),
    ].sort(),
  );

  function patch(next: Partial<JobFilterState>): void {
    const out: Record<string, string | readonly string[] | null> = { offset: null };
    for (const [key, value] of Object.entries(next))
      out[key] = typeof value === 'boolean' ? (value ? 'true' : null) : value || null;
    router.setQuery(out);
  }
  function clear(): void {
    router.navigate('/queue');
  }
  // The status chips are in the card's head, which a focus view hides: there
  // the statuses in force are said in the filters-in-effect row instead.
  const statusSaid = $derived.by(() => {
    const pressed = queueChipSelection(provisioning);
    if (pressed.length === 0) return [];
    return [
      {
        id: 'provisioning',
        label: 'Status',
        value: pressed.map((status) => QUEUE_STATUS_LABELS[status]).join(', '),
        onremove: () => setStatus([]),
      },
    ];
  });
  function setStatus(values: string[]): void {
    router.setQuery({
      provisioning: values.length ? values : statuses.map((s) => s.value),
      offset: null,
    });
  }
  async function fetchRows(page: GridQuery, signal: AbortSignal) {
    const result = await listProvisioning({ ...query, ...page }, signal);
    if (!signal.aborted) {
      counts = result.counts ?? {};
      total = result.total ?? 0;
    }
    return { items: result.items ?? [], total: result.total ?? 0 };
  }
  function takeRows(rows: Job[]): void {
    pageRows = rows;
  }
  function rowId(job: Job): string {
    return job.id ?? '';
  }
  /** What an action acts on. Names the row's toolbar, and every button in it. */
  function subjectOf(job: Job): string {
    return `${job.repo ?? 'this repository'} / ${readableJobText(job.job_name) || 'this job'}`;
  }
  /**
   * The four actions, on the row.
   *
   * They were behind a menu, which cost a press before any of them could be
   * reached -- and pausing a repository's worth of demand is the job an
   * operator opens this page to do, one row after another. An action already
   * in force is disabled and says why: a control that refuses without a reason
   * is a control that gets reported as broken.
   */
  function rowActions(job: Job): RowAction[] {
    return jobProvisioningActions(job, (action) => {
      void ask(action, [rowId(job)]);
    });
  }
  function openJob(job: Job): void {
    selectedJob = job;
    drawerOpen = true;
  }
  async function selectAll(): Promise<void> {
    selectionAbort?.abort();
    const abort = new AbortController();
    selectionAbort = abort;
    selecting = true;
    try {
      const result = await selectProvisioning(query, abort.signal);
      if (abort.signal.aborted) return;
      snapshot = result.ids;
      // The pressed button gives way to the bar, so the keyboard goes there too,
      // which is also what has a screen reader say how many were selected.
      await tick();
      selectionSaid?.focus();
    } catch (e) {
      if (!abort.signal.aborted) toasts.fromError(e, 'Could not select matching items');
    } finally {
      if (!abort.signal.aborted) selecting = false;
    }
  }
  function ask(action: Action, ids: string[]): Promise<boolean> {
    if (pending) return Promise.resolve(false);
    const names = pageRows
      .filter((j) => ids.includes(j.id ?? ''))
      .map(
        (j) =>
          `${j.repo} / ${readableJobText(j.job_name)}${j.run_number ? ` #${j.run_number}` : ''}`,
      );
    const shown = names.slice(0, NAMED);
    const more = ids.length - shown.length;
    pending = {
      action,
      ids: [...ids],
      name: ids.length === 1 && shown[0] ? shown[0] : `${ids.length} queued jobs`,
      // A count cannot be checked against what somebody meant to tick, and the
      // rows are behind the dialog by the time it is read.
      which:
        ids.length > 1 && shown.length > 0
          ? `${joinWords(more > 0 ? [...shown, `${more} more`] : shown)}.`
          : '',
    };
    confirmOpen = true;
    return new Promise((resolve) => (settle = resolve));
  }
  function cancel(): void {
    pending = null;
    settle?.(false);
    settle = undefined;
  }
  async function confirm(): Promise<boolean> {
    if (!pending) return false;
    const result = await controlProvisioning({ action: pending.action, ids: pending.ids });
    const failed = result.results.filter((r) => !r.ok);
    report = { changed: result.results.length - failed.length, failed };
    snapshot = [];
    liveKey += 1;
    pending = null;
    settle?.(true);
    settle = undefined;
    return true;
  }
  const bulkActions: BulkAction[] = actions.map((a) => ({ ...a, run: (ids) => ask(a.id, ids) }));
  const description = $derived(provisioningDescription(pending?.action));
  const columns = $derived<GridColumn<Job>[]>([
    {
      id: 'provisioning',
      header: 'Queue status',
      width: '9rem',
      hideable: false,
      cell: statusCell,
    },
    {
      id: 'job_name',
      header: 'Job / workflow',
      hideable: false,
      cell: jobCell,
      value: (j) => readableJobText(j.job_name),
    },
    {
      id: 'repo',
      header: 'Repository',
      sortable: true,
      sorts: 'text',
      cell: repoCell,
      value: (j) => j.repo ?? '',
    },
    {
      id: 'run',
      header: 'Run',
      priority: 'wide',
      width: '5.5rem',
      align: 'end',
      cell: runCell,
    },
    {
      id: 'pool',
      header: 'Pool / priority',
      priority: 'wide',
      cell: poolCell,
      value: (j) => j.pool_name ?? '',
    },
    // The mock's table has no labels column, and a row's labels are a press
    // away in its drawer; Columns brings the column back.
    { id: 'labels', header: 'Labels', priority: 'wide', hiddenByDefault: true, cell: labelsCell },
    {
      id: 'queued_at',
      header: 'Waiting',
      sortable: true,
      sorts: 'elapsed',
      cell: waitCell,
      width: '7rem',
    },
    ...(canOperate
      ? [
          {
            id: 'actions',
            header: 'Actions',
            fixed: true,
            hideable: false,
            // Four buttons and the gaps between them, plus the cell's padding.
            width: compact ? '13rem' : '9rem',
            align: 'end' as const,
            cell: actionCell,
          },
        ]
      : []),
  ]);

  let saved = $state<{ name: string; url: string }[]>([]);
  let saveOpen = $state(false);
  let viewName = $state('');
  $effect(() => {
    try {
      const v: unknown = JSON.parse(localStorage.getItem('zoomies.queue.views') ?? '[]');
      if (Array.isArray(v))
        saved = v
          .filter(
            (x) =>
              typeof x?.name === 'string' &&
              typeof x?.url === 'string' &&
              x.url.startsWith('/queue?'),
          )
          .slice(0, 20);
    } catch {
      /* Browser storage is optional. */
    }
  });
  function saveView(): void {
    const name = viewName.trim();
    if (!name) return;
    const next = [
      ...saved.filter((v) => v.name !== name),
      { name, url: '/queue' + toQuery({ ...query, since: filters.since, until: filters.until }) },
    ].slice(-20);
    try {
      localStorage.setItem('zoomies.queue.views', JSON.stringify(next));
      saved = next;
      saveOpen = false;
      viewName = '';
    } catch (e) {
      toasts.fromError(e, 'Could not save this view');
    }
  }

  // The band's figures are this fleet's, as the Overview's are.
  const bandStats = $derived(fleet.stats?.fleet ?? fleet.stats);
  // The queue status filters, carried by the band (and by a plain panel when it is
  // off). Pressing one filters the list below, as the cards they replace did.
  const statusFigures = $derived<BandStat[]>(
    statuses.map((item) => ({
      label: item.label,
      value: counts[item.value]?.toLocaleString(),
      hint: `${item.hint}. Show only these.`,
      active: provisioning.length === 1 && provisioning[0] === item.value,
      section: 'queue-list',
      onselect: () => setStatus([item.value]),
    })),
  );
  const bandLine = $derived(
    bandStats
      ? queueLine({
          queued: bandStats.queued_jobs ?? 0,
          running: bandStats.running_jobs ?? 0,
          medianWait: bandStats.median_wait_ms ? formatDuration(bandStats.median_wait_ms) : null,
        })
      : null,
  );
</script>

{#snippet statusCell(job: Job)}
  <ActivityStatus
    activity={queuedActivity(
      job,
      prefs.quirkyStatus,
      poolBlock(job.pool_id, fleet.problems, fleet.runners),
    )}
    seed={job.id ?? `${job.repo}/${job.job_name}`}
  />
{/snippet}
{#snippet jobCell(job: Job)}<div class="cell">
    <strong>{readableJobName(job.job_name)}</strong><span>{job.workflow || 'Workflow'}</span>
  </div>{/snippet}
{#snippet repoCell(job: Job)}<div class="cell">
    <span class="repo">{job.repo}</span><span>{job.head_branch || NO_VALUE}</span>
  </div>{/snippet}
{#snippet runCell(job: Job)}
  <GitHubLink
    href={job.html_url}
    runNumber={job.run_number}
    label="Open {readableJobText(job.job_name) || 'this job'} on GitHub, in a new tab"
    onclick={(event) => event.stopPropagation()}
  />
{/snippet}
{#snippet poolCell(job: Job)}
  {@const block = poolBlock(job.pool_id, fleet.problems, fleet.runners)}
  <div class="cell">
    <span>{job.pool_name || 'Unclaimed'}</span>
    <!-- A pool that is starting nothing has no order to say a place in. -->
    <span class:danger={isBlocked(block)}
      >{block
        ? blockSummary(block)
        : job.pool_id
          ? `Priority ${fleet.pools.find((p) => p.id === job.pool_id)?.priority ?? 0}`
          : 'Open for matching details'}</span
    >
  </div>
{/snippet}
{#snippet labelsCell(job: Job)}<JobLabels labels={job.labels} max={compact ? 0 : 1} />{/snippet}
{#snippet waitCell(job: Job)}<Duration from={job.queued_at} live />{/snippet}
{#snippet actionCell(job: Job)}
  <RowActions actions={rowActions(job)} subject={subjectOf(job)} />
{/snippet}

<PageHeader
  title="Queue"
  subtitle="Shape runner demand. Keep the right work moving."
  onrefresh={async () => {
    liveKey += 1;
  }}
>
  <Button variant="secondary" icon={Bookmark} onclick={() => (saveOpen = true)}>Save view</Button>
  <Button variant="ghost" href="/runners">View runners</Button>
</PageHeader>
<PageBand page="queue" line={bandLine} stats={statusFigures}>
  <!-- The figures say how many are waiting; the hour beside them says which
       way that is going. -->
  {#snippet aside()}
    {#if fleet.loaded}<BandQueueTrend
        slots={fleet.stats?.hosts?.capacity}
        open={fleet.hosts.reduce((sum, host) => sum + openSlots(host), 0)}
      />{/if}
  {/snippet}
</PageBand>

<div class="queue-content">
  <!-- The filters, the result of a bulk change and the selection across pages
       belong to the list, so a focus view keeps them (`data-focus-keep`). -->
  <div class="filters-panel" data-focus-keep>
    <JobFilters
      queue
      {compact}
      said={statusSaid}
      value={filters}
      {facets}
      pools={fleet.pools}
      {labelOptions}
      onchange={patch}
      onclear={clear}
    />
  </div>
  {#if report}
    <div class="result" role="status" data-focus-keep>
      <div>
        <strong
          >{report.changed} updated{report.failed.length
            ? ` · ${report.failed.length} skipped`
            : ''}</strong
        >
        {#if report.failed.length}<details>
            <summary>Review skipped items</summary>
            <ul>
              {#each report.failed.slice(0, 50) as item (item.id)}<li>
                  {item.id}: {item.error}
                </li>{/each}
            </ul>
            {#if report.failed.length > 50}<p>
                Showing the first 50 of {report.failed.length} skipped items.
              </p>{/if}
          </details>{/if}
      </div>
      <Button
        variant="ghost"
        size="sm"
        icon={X}
        ariaLabel="Dismiss results"
        onclick={() => (report = null)}>Dismiss</Button
      >
    </div>
  {/if}
  {#if canOperate && snapshot.length}
    <div class="selection-bar" data-focus-keep>
      <strong bind:this={selectionSaid} tabindex="-1"
        >{snapshot.length.toLocaleString()} matching items selected</strong
      >
      <span>Snapshot across all pages</span>
      <div class="selection-actions">
        {#each actions as action (action.id)}<Button
            size="sm"
            variant="secondary"
            icon={action.icon}
            onclick={() => {
              void ask(action.id, snapshot);
            }}>{action.label}</Button
          >{/each}
        <Button size="sm" variant="ghost" onclick={() => (snapshot = [])}>Clear selection</Button>
      </div>
    </div>
  {/if}
  <!--
    The list card: the queue's own tile, the demand over the title, the
    controls that are this page's alone opposite it (the shared job filters
    stay in their bar above, where Jobs has them too), and the four statuses
    as chips where the menu of checkboxes was. The grid is bare inside, so the
    page shows one frame.
  -->
  <div id="queue-list" class="jump-target" tabindex="-1" use:revealHash>
    <Panel
      title="Queued jobs"
      icon={ListOrdered}
      eyebrow={queueEyebrow(counts)}
      flush
      class="list-card"
    >
      {#snippet actions()}
        <div class="branch">
          <Input
            size="sm"
            value={branch}
            ariaLabel="Filter by branch"
            placeholder="Exact branch name"
            oninput={(e) =>
              router.setQuery({
                branch: (e.currentTarget as HTMLInputElement).value || null,
                offset: null,
              })}
          />
        </div>
        {#if saved.length}<div class="views">
            <Select
              size="sm"
              ariaLabel="Saved queue views"
              value=""
              options={[
                { value: '', label: 'Saved views' },
                ...saved.map((v) => ({ value: v.url, label: v.name })),
              ]}
              onchange={(url) => {
                if (url) router.navigate(url);
              }}
            />
          </div>{/if}
        {#if canOperate && !snapshot.length}<Button
            size="sm"
            variant="secondary"
            loading={selecting}
            disabled={total === 0}
            onclick={() => {
              void selectAll();
            }}>Select all matching</Button
          >{/if}
        <Button variant="ghost" size="sm" onclick={clear}>Reset filters</Button>
        <!--
          The sentence about how filters combine used to stand in a box of its own
          between the controls and the rows, on a page an operator reloads all
          day. It is one hover, or one focus, and nothing on screen at rest. It
          sits on the card rather than in the shared filter bar above because the
          bar is the Jobs page's too, and the question it answers (how the
          menus, the branch field and the chips narrow one list) is this page's.
        -->
        <Tooltip
          bare
          text="Values within a filter match any; filters combine. Labels must all match."
          placement="top"
        >
          <button type="button" class="filter-hint-button" aria-label="How filters combine"
            >?</button
          >
        </Tooltip>
      {/snippet}
      {#snippet toolbar()}
        <FilterChips
          label="Filter by queue status"
          total={queueTotal(counts)}
          options={queueStatusChips(counts)}
          selected={queueChipSelection(provisioning)}
          onchange={setStatus}
        />
      {/snippet}
      {#key snapshot.length > 0}
        <DataGrid
          gridId="provisioning-queue"
          label="Queued jobs"
          {columns}
          fetcher={fetchRows}
          {rowId}
          rowName={subjectOf}
          filters={query}
          defaultSort="queued_at"
          defaultOrder="asc"
          noun="items"
          bare
          {liveKey}
          selectable={canOperate && !snapshot.length}
          {bulkActions}
          onopen={openJob}
          onrows={takeRows}
          emptyTitle={narrowed
            ? 'No queued jobs match these filters'
            : 'Nothing is waiting for a runner'}
          emptyDescription={narrowed
            ? 'Clear them to see the whole queue. Jobs somebody removed are under Removed.'
            : 'A job appears here when GitHub queues work for this fleet.'}
        >
          {#snippet emptyAction()}{#if narrowed}<Button variant="secondary" onclick={clear}
                >Clear filters</Button
              >{/if}{/snippet}
        </DataGrid>
      {/key}
    </Panel>
  </div>
  <!-- The table is the page. How demand is split and how the queue is ordered are one
       fold under it. -->
  <details class="how">
    <summary>How the queue is ordered, and how demand splits</summary>
    {#if Object.keys(counts).length}
      <ChartPanel
        title="Queued demand"
        description="Counts match your repository, workflow, pool and other filters across all pages. Status filters do not narrow this breakdown. Ready and Run now remain subject to scheduling limits."
      >
        <div class="demand-heading">
          <strong
            >{((counts.ready ?? 0) + (counts.expedited ?? 0)).toLocaleString()} active demand</strong
          ><span
            >{(counts.paused ?? 0).toLocaleString()} paused · {(
              counts.deleted ?? 0
            ).toLocaleString()} removed</span
          >
        </div>
        <StateBreakdown
          label="Queue statuses"
          segments={[
            { label: QUEUE_STATUS_LABELS.ready, value: counts.ready ?? 0, tone: 'idle' },
            { label: QUEUE_STATUS_LABELS.expedited, value: counts.expedited ?? 0, tone: 'accent' },
            { label: QUEUE_STATUS_LABELS.paused, value: counts.paused ?? 0, tone: 'draining' },
            { label: QUEUE_STATUS_LABELS.deleted, value: counts.deleted ?? 0, tone: 'neutral' },
          ]}
        />
      </ChartPanel>
    {/if}
    <div class="policy">
      <ListOrdered size={20} />
      <div>
        <strong>A predictable order, within your limits</strong>
        <p>
          Higher pool priority first. Run now takes precedence within a priority tier; other pools
          take turns, least recently provisioned first. Within a pool, demand is oldest first with a
          stable ID tie-break.
        </p>
        <details>
          <summary>What these controls affect</summary>
          <p>
            Controls change new runner demand. Existing runners, tasks already issued and minimum
            warm capacity remain available. Run now respects pool and host limits, repository quotas
            and failure backoff. GitHub still assigns jobs to available runners.
          </p>
        </details>
      </div>
    </div>
  </details>
</div>

<ConfirmDialog
  bind:open={confirmOpen}
  title={provisioningActionLabel(pending?.action)}
  name={pending?.name}
  description={`${pending?.name ?? ''}. ${description}`}
  consequences={[
    ...(pending?.which ? [pending.which] : []),
    'Only the selected queued demand changes. Existing runners and GitHub jobs are unaffected.',
    'Items that start or finish before this action reaches the server are skipped and reported.',
  ]}
  confirmLabel={provisioningActionLabel(pending?.action)}
  tone="default"
  onconfirm={confirm}
  oncancel={cancel}
/>
<JobDrawer bind:open={drawerOpen} bind:job={selectedJob} onclose={() => (selectedJob = null)} />
<Dialog bind:open={saveOpen} title="Save queue view" size="sm">
  <form
    id="queue-view-form"
    onsubmit={(e) => {
      e.preventDefault();
      saveView();
    }}
  >
    <Field
      label="View name"
      hint="Saves these filters in this browser. The address bar also provides a shareable link."
    >
      {#snippet children({ id, describedBy, invalid })}
        <Input
          bind:value={viewName}
          {id}
          {describedBy}
          {invalid}
          placeholder="Release builds on Linux"
        />
      {/snippet}
    </Field>
  </form>

  {#snippet footer()}
    <Button variant="ghost" onclick={() => (saveOpen = false)}>Cancel</Button>
    <Button type="submit" form="queue-view-form" variant="primary" disabled={!viewName.trim()}>
      Save view
    </Button>
  {/snippet}
</Dialog>

<style>
  .jump-target {
    scroll-margin-top: calc(var(--z-topbar-height) + var(--z-space-4));
  }
  .demand-heading {
    display: flex;
    align-items: baseline;
    flex-wrap: wrap;
    justify-content: space-between;
    gap: var(--z-space-3);
    margin-bottom: var(--z-space-4);
  }
  .demand-heading strong {
    font-size: var(--z-text-lg);
    font-variant-numeric: tabular-nums;
  }
  .demand-heading span {
    font-size: var(--z-text-xs);
    color: var(--z-text-muted);
  }

  .queue-content {
    display: flex;
    flex-direction: column;
    gap: var(--z-space-4);
    min-width: 0;
  }
  .policy {
    display: flex;
    align-items: flex-start;
    gap: var(--z-space-3);
    padding: var(--z-space-4);
    background: var(--z-surface);
    border: 1px solid var(--z-border);
    border-radius: var(--z-radius-xl);
    font-size: var(--z-text-sm);
  }
  .policy :global(svg) {
    flex-shrink: 0;
    color: var(--z-accent);
  }
  .policy p {
    color: var(--z-text-muted);
    margin-top: var(--z-space-2);
    max-width: 100ch;
  }
  details {
    margin-top: var(--z-space-2);
  }
  summary {
    cursor: pointer;
    color: var(--z-accent);
  }
  .filters-panel {
    display: flex;
    flex-direction: column;
    gap: var(--z-space-3);
  }
  /* In a focus view the filter controls go and only the filters in effect
     stay; with none in effect this is an empty box that still takes a gap. */
  :global(:root[data-table-focus]) .filters-panel:not(:has(:global(.chip))) {
    display: none;
  }
  .branch {
    width: 14rem;
    max-width: 100%;
  }
  .views {
    width: 11rem;
    max-width: 100%;
  }
  .selection-bar,
  .result {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: var(--z-space-3);
    padding: var(--z-space-3) var(--z-space-4);
    background: var(--z-surface);
    border: 1px solid var(--z-border);
    border-radius: var(--z-radius-xl);
    font-size: var(--z-text-sm);
  }
  /*
    Under the top bar, which is sticky too: pinned at the top of the page the
    bar slid up behind it, and its actions could be neither seen nor pressed
    until the operator scrolled back up a long queue.
  */
  .filter-hint-button {
    display: inline-grid;
    place-items: center;
    flex: none;
    width: var(--z-control-touch);
    height: var(--z-control-touch);
    padding: 0;
    border: var(--z-border-width) solid var(--z-border-strong);
    border-radius: var(--z-radius-md);
    background: var(--z-surface);
    color: var(--z-text-muted);
    font: inherit;
    font-size: var(--z-text-sm);
    cursor: help;
  }
  .filter-hint-button:hover {
    color: var(--z-text);
    background: var(--z-surface-hover);
  }
  .selection-bar {
    position: sticky;
    top: calc(var(--z-topbar-height) + var(--z-space-2));
    z-index: var(--z-layer-sticky);
  }
  .selection-actions {
    display: flex;
    flex-wrap: wrap;
    gap: var(--z-space-2);
  }
  .selection-bar > span {
    color: var(--z-text-muted);
  }
  .cell {
    display: flex;
    flex-direction: column;
    gap: var(--z-space-1);
  }
  .cell > * {
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .cell strong {
    font-weight: var(--z-weight-medium);
  }
  .cell > span:last-child {
    color: var(--z-text-muted);
    font-size: var(--z-text-xs);
  }
  .cell .repo {
    color: var(--z-text);
  }
  .cell > .danger:last-child {
    color: var(--z-danger);
  }
  form {
    display: flex;
    flex-direction: column;
    gap: var(--z-space-3);
  }
  ul {
    padding-left: var(--z-space-5);
    overflow-wrap: anywhere;
  }
  @media (max-width: 768px) {
    .selection-bar {
      position: static;
    }
    .branch,
    .views {
      width: 100%;
    }
  }
  .how {
    margin-block: var(--z-space-4);
  }
  .how > summary {
    padding: var(--z-space-3);
    color: var(--z-accent);
    font-size: var(--z-text-sm);
    cursor: pointer;
    border: var(--z-border-width) solid var(--z-border);
    border-radius: var(--z-radius-xl);
    background: var(--z-surface);
  }
  .how[open] > summary {
    margin-bottom: var(--z-space-3);
  }
</style>
