<!--
  One GitHub App connection.

  The card answers "can Zoomies still talk to GitHub for this target?".
  Health is the App's last probe result, and when it failed the error is shown
  in full rather than summarised, because it is usually the name of a permission
  somebody has to grant.

  It also carries the one setup step GitHub will not let a manifest do: an App
  created by Zoomies has no avatar until somebody uploads one, and it signs
  every "Set up job" line in the organisation's logs. The connect wizard says so
  once, which is easy to miss and impossible to find again, so the reminder
  lives here until the operator puts it away.
-->
<script lang="ts">
  import { BadgeCheck, Building2, ExternalLink, KeyRound, Puzzle, Trash2 } from '@lucide/svelte';
  import type { Installation } from '$lib/api/types';
  import { formatNumber, pluralise } from '$lib/format';
  import { needsRole } from '$lib/roles';
  import { installationStatus } from '$lib/status';
  import { prefs } from '$lib/state/prefs.svelte';
  import Badge from '$lib/components/Badge.svelte';
  import Button from '$lib/components/Button.svelte';
  import RelativeTime from '$lib/components/RelativeTime.svelte';
  import Tooltip from '$lib/components/Tooltip.svelte';

  /** The App avatar, at the size GitHub crops it to a circle. */
  const APP_LOGO = '/brand/app-logo.png';

  export interface RateLimit {
    limit?: number;
    remaining?: number;
    reset_at?: string;
  }

  interface Props {
    installation: Installation;
    /** The last rate-limit reading, when one has been taken. */
    rate?: RateLimit;
    verifying?: boolean;
    canOperate?: boolean;
    canAdmin?: boolean;
    onverify: (installation: Installation) => void;
    onreplacekey: (installation: Installation) => void;
    ondelete: (installation: Installation) => void;
    class?: string;
  }

  let {
    installation,
    rate,
    verifying = false,
    canOperate = false,
    canAdmin = false,
    onverify,
    onreplacekey,
    ondelete,
    class: className = '',
  }: Props = $props();

  const status = $derived(installationStatus(installation.healthy));
  const pools = $derived(installation.pool_count ?? 0);
  /** The API this connection talks to, in full, and its host on its own. */
  const apiBase = $derived(installation.api_base_url || 'https://api.github.com');
  const apiHost = $derived.by(() => {
    try {
      return new URL(apiBase).host;
    } catch {
      // Not a URL: show what the controller stored rather than nothing.
      return apiBase;
    }
  });
  const low = $derived(
    rate?.remaining !== undefined && rate.limit ? rate.remaining / rate.limit < 0.1 : false,
  );

  /*
    Whether the App has an avatar is not something GitHub will tell us -- the
    API returns an identicon for an App without one, indistinguishable from an
    uploaded image -- so the reminder is shown until it is dismissed rather than
    detected. It is per installation, because an operator with two Apps has to
    do it twice.
  */
  const avatarNotice = $derived(`app-avatar:${installation.id}`);
  let avatarDone = $state(false);
  const showAvatarStep = $derived(
    !avatarDone && !!installation.settings_url && !prefs.isDismissed(avatarNotice),
  );
</script>

<article class="card {className}" aria-labelledby="installation-{installation.id}">
  <header>
    <div class="identity">
      <h3 id="installation-{installation.id}">{installation.target || 'Unnamed target'}</h3>
      <div class="badges">
        <Badge {status} size="sm" help={status.hint} />
        <Badge
          tone="neutral"
          label={installation.target_type === 'repo'
            ? 'Repository'
            : installation.account_type === 'user'
              ? 'Personal account'
              : 'Organisation'}
          help={installation.target_type !== 'repo' && installation.account_type === 'user'
            ? 'GitHub keeps no runners on a personal account, so each runner is registered on the repository of the job it is for.'
            : undefined}
          size="sm"
          dot={false}
        />
        {#if installation.enterprise}
          <Badge
            tone="accent"
            label="GitHub Enterprise"
            size="sm"
            dot={false}
            help={installation.api_base_url}
          />
        {:else}
          <Badge tone="neutral" label="github.com" size="sm" dot={false} />
        {/if}
      </div>
    </div>
    <div class="actions">
      <Button
        size="sm"
        variant="secondary"
        icon={BadgeCheck}
        loading={verifying}
        disabled={!canOperate}
        reason={canOperate ? undefined : needsRole('operator')}
        lock
        onclick={() => onverify(installation)}
      >
        Verify
      </Button>
      <!-- The recovery from the commonest credential mistake there is. The
           route to replace a key has always existed; nothing surfaced it, so an
           operator who pasted the wrong .pem could only disconnect and start
           again -- which takes the installation's pools and runner rows with
           it. A key is replaceable; a fleet should not have to be. -->
      <Button
        size="sm"
        variant="ghost"
        icon={KeyRound}
        disabled={!canAdmin}
        reason={canAdmin ? undefined : needsRole('admin')}
        lock
        onclick={() => onreplacekey(installation)}
      >
        Replace key
      </Button>
      <Button
        size="sm"
        variant="ghost"
        icon={Trash2}
        disabled={!canAdmin}
        reason={canAdmin ? undefined : needsRole('admin')}
        lock
        onclick={() => ondelete(installation)}
      >
        Disconnect
      </Button>
    </div>
  </header>

  <dl class="facts">
    <div>
      <dt>App</dt>
      <dd>
        {#if installation.app_slug}
          <span class="with-icon"
            ><Puzzle size={13} aria-hidden="true" />{installation.app_slug}</span
          >
        {:else}
          <span class="muted">App {formatNumber(installation.app_id ?? 0)}</span>
        {/if}
      </dd>
    </div>
    <div>
      <dt>Installation</dt>
      <dd class="mono">{formatNumber(installation.installation_id ?? 0)}</dd>
    </div>
    <div>
      <dt>API</dt>
      <!--
        The host rather than the whole URL: a column this narrow broke
        `https://api.github.com` between "co" and "m", which reads as a typo in
        the connection rather than as a wrap. The address in full is one hover
        away, and is in the page for a screen reader either way.
      -->
      <dd class="mono api">
        <Tooltip bare text={apiBase}>
          <span class="with-icon">
            {#if installation.enterprise}<Building2 size={13} aria-hidden="true" />{/if}
            {apiHost}
          </span>
        </Tooltip>
      </dd>
    </div>
    <div>
      <dt>Pools</dt>
      <dd>
        {#if pools > 0}
          <!--
            The pools this connection answers for, as the Pools page's search
            already finds them. The address used to be `?installation=<id>`,
            which the Pools page never read: it opened every pool and said
            nothing about which connection was being asked about.
          -->
          <a href={`/pools?q=${encodeURIComponent(installation.target ?? '')}`}
            >{pluralise(pools, 'pool')}</a
          >
        {:else}
          <span class="muted">None yet</span>
        {/if}
      </dd>
    </div>
    <div>
      <dt>Rate limit</dt>
      <dd class="tabular" class:low>
        {#if rate?.remaining === undefined}
          <span class="muted">Not checked</span>
        {:else}
          {formatNumber(rate.remaining)}{rate.limit ? ` of ${formatNumber(rate.limit)}` : ''} left
          {#if rate.limit && rate.limit > 0}<meter
              class="quota-meter"
              min="0"
              max={rate.limit}
              low={rate.limit * 0.1}
              optimum={rate.limit}
              value={Math.min(rate.limit, Math.max(0, rate.remaining))}
              aria-label="GitHub API requests remaining">{rate.remaining} of {rate.limit}</meter
            >{/if}
          {#if rate.reset_at}
            <span class="muted">· resets <RelativeTime value={rate.reset_at} plain /></span>
          {/if}
        {/if}
      </dd>
    </div>
    <div>
      <dt>Last checked</dt>
      <dd>
        {#if installation.last_checked_at}
          <RelativeTime value={installation.last_checked_at} />
        {:else}
          <span class="muted">Never</span>
        {/if}
      </dd>
    </div>
  </dl>

  {#if showAvatarStep}
    <div class="avatar-step">
      <img src={APP_LOGO} alt="" width="40" height="40" />
      <div class="avatar-copy">
        <p class="avatar-title">This App may still be wearing GitHub's default avatar</p>
        <p>
          An App manifest cannot carry a logo, so Zoomies could not set one. Until somebody uploads
          it under <em>Display information</em>, the App signs every "Set up job" line in
          {installation.target || 'this account'} anonymously.
        </p>
        <p class="avatar-actions">
          <a href={APP_LOGO} download="zoomies-app-logo.png">Download the mark</a>
          <a href={installation.settings_url} target="_blank" rel="noopener noreferrer">
            Open the App's settings
            <ExternalLink size={12} aria-hidden="true" />
          </a>
        </p>
      </div>
      <Button
        size="sm"
        variant="ghost"
        onclick={() => {
          avatarDone = true;
          prefs.dismiss(avatarNotice);
        }}
      >
        Done
      </Button>
    </div>
  {/if}

  {#if installation.healthy === false && installation.last_error}
    <p class="error">{installation.last_error}</p>
  {:else if installation.healthy === false}
    <p class="error">
      The last check failed and GitHub gave no reason. Verify it to see which credential or
      permission is missing.
    </p>
  {/if}
</article>

<style>
  .card {
    display: flex;
    flex-direction: column;
    gap: var(--z-space-4);
    padding: var(--z-space-5);
    border: var(--z-border-width) solid var(--z-border);
    border-radius: var(--z-radius-xl);
    background: var(--z-surface);
    min-width: 0;
  }
  header {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: var(--z-space-4);
    flex-wrap: wrap;
  }
  .identity {
    display: flex;
    flex-direction: column;
    gap: var(--z-space-2);
    min-width: 0;
  }
  h3 {
    margin: 0;
    font-size: var(--z-text-lg);
    line-height: var(--z-leading-lg);
    font-weight: var(--z-weight-semibold);
    color: var(--z-text);
    overflow-wrap: anywhere;
  }
  .badges,
  .actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--z-space-2);
  }
  .facts {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(160px, 1fr));
    gap: var(--z-space-4);
    margin: 0;
  }
  dt {
    font-size: var(--z-text-xs);
    font-weight: var(--z-weight-medium);
    color: var(--z-text-muted);
  }
  dd {
    margin: var(--z-space-1) 0 0;
    font-size: var(--z-text-sm);
    color: var(--z-text);
    overflow-wrap: anywhere;
  }
  .api {
    font-size: var(--z-text-xs);
  }
  /* A setup step, not a fault, so it takes the neutral subtle surface rather
     than any of the status colours operators have learned to read. */
  .avatar-step {
    display: flex;
    align-items: flex-start;
    gap: var(--z-space-3);
    padding: var(--z-space-3);
    border: var(--z-border-width) solid var(--z-border);
    border-radius: var(--z-radius-sm);
    background: var(--z-surface-sunken);
  }
  .avatar-step img {
    flex: none;
    border-radius: var(--z-radius-full);
  }
  .avatar-copy {
    flex: 1;
    min-width: 0;
  }
  .avatar-copy p {
    margin: 0;
    font-size: var(--z-text-xs);
    line-height: var(--z-leading-xs);
    color: var(--z-text-muted);
  }
  .avatar-title {
    font-weight: var(--z-weight-medium);
    color: var(--z-text);
  }
  .avatar-actions {
    display: flex;
    flex-wrap: wrap;
    gap: var(--z-space-3);
    margin-top: var(--z-space-2);
  }
  .avatar-actions a {
    display: inline-flex;
    align-items: center;
    gap: var(--z-space-1);
  }
  .with-icon {
    display: inline-flex;
    align-items: center;
    gap: var(--z-space-1);
  }
  .muted {
    color: var(--z-text-subtle);
  }
  .low {
    color: var(--z-pending);
  }
  a {
    color: var(--z-accent);
  }
  .error {
    margin: 0;
    padding: var(--z-space-3);
    border: var(--z-border-width) solid var(--z-danger-border);
    border-radius: var(--z-radius-sm);
    background: var(--z-danger-subtle);
    color: var(--z-text);
    font-size: var(--z-text-xs);
    line-height: var(--z-leading-xs);
    overflow-wrap: anywhere;
  }
  .quota-meter {
    display: block;
    width: 100%;
    max-width: 18rem;
    height: var(--z-space-3);
    margin-top: var(--z-space-2);
    accent-color: var(--z-accent);
  }
</style>
