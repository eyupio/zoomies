<!--
  Put away everything listed at once: a menu of how long, as each problem's own
  menu is, with "until resolved" last as the most drastic. The drawer's header
  and the Overview's Needs attention card carry the same control, so a decision
  made at either means the same thing and is listed as dismissed in the drawer.

  A press takes the whole list off the screen, so a toast says what went and
  carries the way back. It names the errors, which must not go unnoticed.
-->
<script lang="ts">
  import { CheckCheck, Clock, X } from '@lucide/svelte';
  import DropdownMenu, { type MenuItem } from '$lib/components/DropdownMenu.svelte';
  import { pluralise } from '$lib/format';
  import { notifications, SNOOZE_OPTIONS } from '$lib/state/notifications.svelte';
  import { toasts } from '$lib/state/toasts.svelte';

  interface Props {
    size?: 'sm' | 'md';
    /** Everything has been put away, this button's own place with it. */
    ongone?: () => void;
  }
  let { size = 'sm', ongone }: Props = $props();

  const NAMED = 3;

  function putAway(act: () => () => void, verb: string, until = ''): void {
    const { active } = notifications;
    const errors = active.filter((p) => p.severity === 'error').map((p) => p.title);
    const names = errors.slice(0, NAMED);
    if (errors.length > NAMED) names.push(`and ${errors.length - NAMED} more`);
    // Not joinWords: a title is a clause and often has an "and" of its own.
    const named =
      errors.length > 0 ? `${pluralise(errors.length, 'error')}: ${names.join('; ')}. ` : '';
    toasts.success(
      `${verb} ${pluralise(active.length, 'problem')}${until}`,
      `${named}Hidden only for you.`,
      { label: 'Undo', run: act() },
    );
    ongone?.();
  }

  const items = $derived<MenuItem[]>([
    ...SNOOZE_OPTIONS.map((option) => ({
      id: `snooze-all-${option.id}`,
      label: `Snooze all for ${option.label}`,
      icon: Clock,
      onSelect: () =>
        putAway(() => notifications.snoozeAll(option.ms), 'Snoozed', ` for ${option.label}`),
    })),
    {
      id: 'dismiss-all',
      label: 'Dismiss all until resolved',
      icon: X,
      separated: true,
      onSelect: () => putAway(() => notifications.dismissAll(), 'Dismissed'),
    },
  ]);
</script>

<DropdownMenu
  label="Dismiss all"
  triggerLabel="Dismiss all"
  triggerIcon={CheckCheck}
  {items}
  {size}
/>
