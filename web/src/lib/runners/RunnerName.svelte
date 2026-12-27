<!--
  A runner's name on one line, cut in the middle where it does not fit.

  The two halves are inline, so a copy and a search read one string; a flex row
  would put a line break between them. A screen reader still hears a gap, so the
  link around this carries the whole name as its label. A caller that wants the
  whole name in a tooltip wraps this in `Tooltip whenTruncated`, which finds the
  cut in here.

  Set in the monospaced font, always: that is what makes the room the end needs
  a number of characters.
-->
<script lang="ts">
  import { splitRunnerName } from './name';

  let { name }: { name: string } = $props();
  const parts = $derived(splitRunnerName(name));
</script>

<span class="runner-name" style:--tail="{parts[1].length}ch"
  ><span class="head" data-tip-cut>{parts[0]}</span><span class="tail">{parts[1]}</span></span
>

<style>
  .runner-name {
    display: block;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .head {
    display: inline-block;
    /* The pixel is for rounding: a name that fits exactly is not to be cut. */
    max-width: calc(100% - var(--tail) + 1px);
    overflow: hidden;
    text-overflow: ellipsis;
    vertical-align: bottom;
  }
</style>
