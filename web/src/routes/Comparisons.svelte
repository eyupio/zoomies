<script lang="ts">
  import { List } from '@lucide/svelte';
  import { onDestroy, tick, untrack } from 'svelte';
  import {
    captureComparison,
    getComparison,
    getJobFacets,
    linkCheckoutVerification,
    listInstallations,
    ApiError,
  } from '$lib/api/client';
  import type { RetainedComparison, ComparisonCaptureRequest } from '$lib/api/types';
  import { parseAttempts, validateSelection } from '$lib/comparisons/input';
  import DateRange, { localMoment, startOfMoment } from '$lib/jobs/DateRange.svelte';
  import { router } from '$lib/router';
  import { session } from '$lib/state/session.svelte';
  import PageHeader from '$lib/components/PageHeader.svelte';
  import Field from '$lib/components/Field.svelte';
  import Input from '$lib/components/Input.svelte';
  import Textarea from '$lib/components/Textarea.svelte';
  import Select from '$lib/components/Select.svelte';
  import Button from '$lib/components/Button.svelte';
  import IconButton from '$lib/components/IconButton.svelte';
  import ComparisonReport from '$lib/comparisons/ComparisonReport.svelte';

  let installation = $state(''),
    repo = $state(''),
    id = $state(''),
    previewId = $state('');
  let kind = $state<ComparisonCaptureRequest['kind']>('runner');
  let hypothesis = $state(''),
    delta = $state(''),
    revision = $state('');
  let since = $state(localMoment(new Date(Date.now() - 86400000))),
    until = $state(localMoment(new Date()));
  let baseline = $state(''),
    candidate = $state('');
  let report = $state<RetainedComparison | null>(null);
  let linked = $state(false),
    linking = $state(false),
    linkError = $state('');
  let busy = $state(false),
    error = $state(''),
    retryAt = $state(0),
    retryBlocked = $state(false);
  let operation = 0,
    loadedKey = '';
  let alertElement = $state<HTMLParagraphElement | null>(null);
  $effect(() => {
    if (error) alertElement?.focus();
  });
  // Null while its list is on the way, so nobody starts typing in a box about to become a menu.
  let installations = $state<{ value: string; label: string }[] | null>(null);
  let repositories = $state<{ value: string; label: string }[] | null>(null);
  $effect(() => {
    const lists = new AbortController();
    // Without its list each of the two is typed instead, so a failed read is not an error here.
    void listInstallations(lists.signal)
      .then(
        (result) =>
          (installations = (result.items ?? []).map((i) => ({
            value: i.id ?? '',
            label: i.target ?? i.id ?? '',
          }))),
      )
      .catch(() => (installations = []));
    void getJobFacets(lists.signal)
      .then((facets) => (repositories = (facets.repos ?? []).map((r) => ({ value: r, label: r }))))
      .catch(() => (repositories = []));
    return () => lists.abort();
  });
  // An address may name one that is in neither list; it stays chosen, and offered.
  const withCurrent = (options: { value: string; label: string }[] | null, current: string) =>
    !current || options?.some((o) => o.value === current)
      ? (options ?? [])
      : [{ value: current, label: current }, ...(options ?? [])];
  // The list is what this fleet has run jobs for; evidence can be about another.
  const ANOTHER = 'Type another…';
  let typedRepo = $state(false);
  function typeRepo(typed: boolean, field: string): void {
    typedRepo = typed;
    repo = '';
    void tick().then(() => document.getElementById(field)?.focus());
  }
  let controller: AbortController | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  const canCapture = $derived(session.can('operator'));
  function scope() {
    if (
      !/^ins_[a-zA-Z0-9_-]{1,124}$/.test(installation) ||
      !/^[^\s/\\?#]+\/[^\s/\\?#]+$/.test(repo) ||
      repo.length > 1024
    )
      throw new Error(
        'Choose an installation and a repository. Typed, an installation ID starts ins_ and a repository reads OWNER/REPO.',
      );
  }
  function failed(e: unknown) {
    error =
      e instanceof ApiError && e.isNotFound
        ? 'This report is unavailable. It may be expired, evicted, deleted or outside this scope. No replacement was captured.'
        : e instanceof Error
          ? e.message
          : 'The comparison could not be read.';
    if (e instanceof ApiError && e.status === 429) {
      retryAt = e.retryAt ?? Date.now() + 60000;
      retryBlocked = true;
      clearTimeout(timer);
      timer = setTimeout(
        () => {
          retryBlocked = false;
        },
        Math.max(0, retryAt - Date.now()),
      );
    }
  }
  async function read(readId = id, inst = installation, repository = repo) {
    const current = ++operation;
    controller?.abort();
    controller = new AbortController();
    busy = true;
    error = '';
    report = null;
    try {
      installation = inst;
      repo = repository;
      id = readId;
      scope();
      if (!/^cmp_[a-zA-Z0-9_-]{1,124}$/.test(id))
        throw new Error('Supply a comparison ID starting cmp_.');
      const result = await getComparison(id, installation, repo, controller.signal);
      if (current !== operation) return;
      report = result;
      loadedKey = `${id}|${installation}|${repo}`;
      router.setQuery({
        id,
        installation_id: installation,
        repo,
        ...(previewId ? { preview: previewId } : {}),
      });
    } catch (e) {
      if (current === operation) failed(e);
    } finally {
      if (current === operation) busy = false;
    }
  }
  async function capture(event: SubmitEvent) {
    event.preventDefault();
    if (busy || retryBlocked || !canCapture) return;
    const current = ++operation;
    controller?.abort();
    busy = true;
    error = '';
    report = null;
    try {
      scope();
      const a = parseAttempts(baseline),
        b = parseAttempts(candidate);
      validateSelection(a, b);
      if (
        !hypothesis.trim() ||
        !delta.trim() ||
        new TextEncoder().encode(hypothesis).length > 4096 ||
        new TextEncoder().encode(delta).length > 4096
      )
        throw new Error('Supply a hypothesis and intended change within 4096 bytes each.');
      if (kind === 'workflow' && !revision.trim())
        throw new Error('Supply the retained exact workflow revision-delta reference.');
      // Both ends as they stand: the API leaves the end out, so it is not carried to the end of its minute.
      const from = startOfMoment(since),
        to = startOfMoment(until);
      if (!from || !to || to <= from)
        throw new Error('Choose a window whose end is after its start.');
      const result = await captureComparison({
        installation_id: installation,
        repository: repo,
        kind,
        hypothesis,
        intended_delta: delta,
        revision_delta_id: kind === 'workflow' ? revision : '',
        since: from,
        until: to,
        baseline: a,
        candidate: b,
      });
      if (current !== operation) return;
      report = result;
      id = result.id;
      loadedKey = `${id}|${installation}|${repo}`;
      router.setQuery({
        id,
        installation_id: installation,
        repo,
        ...(previewId ? { preview: previewId } : {}),
      });
    } catch (e) {
      if (current === operation) failed(e);
    } finally {
      if (current === operation) busy = false;
    }
  }
  async function link() {
    if (linking || linked || !report || !previewId || !canCapture) return;
    linking = true;
    linkError = '';
    try {
      await linkCheckoutVerification(previewId, {
        installation_id: installation,
        repository: repo,
        comparison_id: report.id,
      });
      linked = true;
    } catch (cause) {
      linkError =
        cause instanceof ApiError
          ? cause.message
          : 'Could not link this comparison to the preview.';
    } finally {
      linking = false;
    }
  }
  let prefilledKey = '';
  $effect(() => {
    const readId = router.param('id'),
      inst = router.param('installation_id'),
      repository = router.param('repo'),
      kindParam = router.param('kind'),
      revisionParam = router.param('revision'),
      previewParam = router.param('preview');
    untrack(() => {
      if (previewParam && previewParam !== previewId) {
        previewId = previewParam;
        linked = false;
        linkError = '';
      }
      if (readId && inst && repository) {
        if (`${readId}|${inst}|${repository}` !== loadedKey) void read(readId, inst, repository);
        return;
      }
      // A published checkout preview links here with the scope, kind and its
      // retained reference already chosen, so the operator only picks the runs.
      const key = `${inst}|${repository}|${kindParam}|${revisionParam}`;
      if (key === prefilledKey) return;
      prefilledKey = key;
      if (inst) installation = inst;
      if (repository) repo = repository;
      if (kindParam === 'runner' || kindParam === 'workflow') kind = kindParam;
      if (revisionParam) revision = revisionParam;
    });
  });
  onDestroy(() => {
    operation++;
    controller?.abort();
    clearTimeout(timer);
  });
</script>

<PageHeader
  title="Comparisons"
  subtitle="Inspect selected historical runs. Missing evidence stays inconclusive."
  ><Button href="/optimisations/checkout" variant="secondary">Checkout preview</Button><Button
    href="/jobs"
    variant="secondary">Job history</Button
  ></PageHeader
>
<div class="comparison-page">
  <section class="comparison-card" aria-labelledby="scope-title">
    <h2 id="scope-title">Open retained evidence</h2>
    <form
      onsubmit={(e) => {
        e.preventDefault();
        if (!busy && !retryBlocked) void read();
      }}
    >
      <div class="fields">
        <Field label={installations?.length === 0 ? 'Installation ID' : 'Installation'} required
          >{#snippet children(f)}{#if installations?.length !== 0}<Select
                {...f}
                bind:value={installation}
                options={withCurrent(installations, installation)}
                disabled={busy}
                required
                placeholder="Choose an installation"
              />{:else}<Input
                {...f}
                bind:value={installation}
                disabled={busy}
                required
                placeholder="ins_…"
              />{/if}{/snippet}</Field
        >
        <Field label="Repository" required
          >{#snippet children(f)}{#if repositories?.length !== 0 && !typedRepo}<Select
                {...f}
                bind:value={
                  () => repo, (next) => (next === ANOTHER ? typeRepo(true, f.id) : (repo = next))
                }
                options={[...withCurrent(repositories, repo), { value: ANOTHER, label: ANOTHER }]}
                disabled={busy}
                required
                placeholder="Choose a repository"
              />{:else}<Input
                {...f}
                bind:value={repo}
                disabled={busy}
                required
                placeholder="OWNER/REPO"
                trailing={typedRepo ? backToList : undefined}
              />{#snippet backToList()}<IconButton
                  icon={List}
                  label="Choose from the list"
                  size="sm"
                  disabled={busy}
                  onclick={() => typeRepo(false, f.id)}
                />{/snippet}{/if}{/snippet}</Field
        >
        <Field label="Comparison ID"
          >{#snippet children(f)}<Input
              {...f}
              bind:value={id}
              disabled={busy}
              placeholder="cmp_…"
            />{/snippet}</Field
        >
      </div>
      <Button type="submit" variant="secondary" disabled={busy || retryBlocked}>Open report</Button>
    </form>
  </section>
  {#if canCapture}
    <section class="comparison-card" aria-labelledby="capture-title">
      <h2 id="capture-title">Capture a comparison</h2>
      <p>
        Capture reads selected GitHub attempts and saves shared evidence for repository readers. It
        does not run jobs or change runners. History is bounded and expires after 30 days.
      </p>
      <form onsubmit={capture}>
        <div class="fields">
          <Field label="Comparison kind"
            >{#snippet children(f)}<Select
                {...f}
                bind:value={kind}
                options={[
                  { value: 'runner', label: 'Runner' },
                  { value: 'workflow', label: 'Workflow' },
                ]}
                disabled={busy}
              />{/snippet}</Field
          >
          <Field label="Hypothesis" required
            >{#snippet children(f)}<Textarea
                {...f}
                bind:value={hypothesis}
                disabled={busy}
                required
                rows={2}
              />{/snippet}</Field
          >
          <Field label="Intended change" required
            >{#snippet children(f)}<Textarea
                {...f}
                bind:value={delta}
                disabled={busy}
                required
                rows={2}
              />{/snippet}</Field
          >
          {#if kind === 'workflow'}<Field
              label="Workflow revision-delta reference"
              required
              hint="Reference to the retained exact revision change."
              >{#snippet children(f)}<Input
                  {...f}
                  bind:value={revision}
                  disabled={busy}
                  required
                />{/snippet}</Field
            >{/if}
          <div class="window">
            <span class="window-label" aria-hidden="true">Window</span>
            <DateRange
              {since}
              {until}
              withTime
              label="Window"
              onchange={(next) => ({ since, until } = next)}
            />
            <p>End is excluded. The configured history window applies.</p>
          </div>
          <Field
            label="Baseline run attempts"
            required
            hint="One GitHub run ID:attempt per line, for example 123456:1."
            >{#snippet children(f)}<Textarea
                {...f}
                bind:value={baseline}
                disabled={busy}
                required
                rows={3}
                mono
              />{/snippet}</Field
          >
          <Field
            label="Candidate run attempts"
            required
            hint="At most 10 unique attempts across both arms. Include failed attempts."
            >{#snippet children(f)}<Textarea
                {...f}
                bind:value={candidate}
                disabled={busy}
                required
                rows={3}
                mono
              />{/snippet}</Field
          >
        </div>
        <Button type="submit" loading={busy} disabled={busy || retryBlocked}
          >Capture and retain evidence</Button
        >
      </form>
    </section>
  {:else}<p>
      Reading retained evidence is available to viewers. Capturing new evidence requires an
      operator.
    </p>{/if}
  {#if busy}<p role="status">Reading comparison evidence…</p>{/if}
  {#if error}<p role="alert" tabindex="-1" bind:this={alertElement}>{error}</p>{/if}
  {#if retryBlocked}<p role="status">
      Wait until {new Date(retryAt).toLocaleTimeString()} before another request. Retry manually; this
      page does not poll.
    </p>{/if}
  {#if report}
    <ComparisonReport {report} />
    {#if previewId && canCapture}
      <section class="comparison-card" aria-labelledby="link-title">
        <h2 id="link-title">Link this comparison to the preview</h2>
        <p>
          The published preview <span class="mono">{previewId}</span> will show this report as its verification
          comparison. The report stays evidence to read; it is conclusive only when its own control and
          candidate support that.
        </p>
        {#if linked}
          <p role="status">
            Linked. <a
              href={`/optimisations/checkout?id=${encodeURIComponent(previewId)}&installation_id=${encodeURIComponent(installation)}&repo=${encodeURIComponent(repo)}`}
              >Open the preview</a
            >.
          </p>
        {:else}
          <Button onclick={link} loading={linking} disabled={linking || busy}
            >Link this comparison to {previewId}</Button
          >
        {/if}
        {#if linkError}<p role="alert">{linkError}</p>{/if}
      </section>
    {/if}
  {/if}
</div>

<style>
  .comparison-page {
    display: grid;
    gap: var(--z-space-6);
  }
  .comparison-card {
    padding: var(--z-space-6);
    background: var(--z-surface);
    border: var(--z-border-width) solid var(--z-border);
    border-radius: var(--z-radius-xl);
    min-width: 0;
  }
  .fields {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(100%, 20rem), 1fr));
    gap: var(--z-space-4);
    margin-block: var(--z-space-4);
  }
  .window-label {
    display: block;
    margin-bottom: var(--z-space-1);
    color: var(--z-text-muted);
    font-size: var(--z-text-xs);
    font-weight: var(--z-weight-medium);
  }
  .window p {
    margin-block: var(--z-space-1) 0;
    color: var(--z-text-muted);
    font-size: var(--z-text-xs);
  }
  h2 {
    font-size: var(--z-text-lg);
    font-weight: var(--z-weight-semibold);
    margin-block: var(--z-space-4);
  }
  p {
    margin-block: var(--z-space-3);
  }
</style>
