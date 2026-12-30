<script module lang="ts">
  import type { Snippet } from 'svelte';
  import type { LucideIcon } from '@lucide/svelte';

  /** What the grid asks the server for. It lives in the URL, so a view is shareable. */
  export interface GridQuery {
    limit: number;
    offset: number;
    sort: string;
    order: 'asc' | 'desc';
  }

  /** What the fetcher gives back: this page of rows, and how many there are in total. */
  export interface GridPage<T> {
    items: T[];
    total: number;
  }

  export interface GridColumn<T> {
    /** Also the `sort` value sent to the API, and the key column visibility persists under. */
    id: string;
    header: string;
    /**
     * What the heading means, for a column whose name is not enough. The heading
     * becomes a button with a dotted rule under it and the sentence opens in the
     * shared tooltip, on hover and on keyboard focus.
     */
    help?: string;
    /** Plain text for the cell. Used when no `cell` snippet is given. */
    value?: (row: T) => string;
    /** Rich cell content -- a badge, a link, a duration. */
    cell?: Snippet<[T]>;
    sortable?: boolean;
    /**
     * What the sort reads as, where that is not a figure or a date. `text`
     * starts from A on the first press. `elapsed` is a time since, sorted by
     * the moment it began: earliest first is longest first, so the arrow is
     * turned to match what is on screen.
     */
    sorts?: 'text' | 'elapsed';
    /** Whether the operator may hide it. Defaults to true. */
    hideable?: boolean;
    /**
     * How much of the frame this column is worth, as a `rem` or `px` measure.
     *
     * It is a share rather than a measure: the grid never scrolls sideways, so
     * the columns divide whatever width there is and a declared width says how
     * generously. A column that leaves it out gets an ordinary share.
     */
    width?: string;
    /**
     * Take `width` as a measure rather than a share.
     *
     * A column of controls cannot be narrower than the controls in it -- a
     * button squeezed to two thirds of itself is a button half outside its
     * column -- so it takes its width outright and the columns of text divide
     * whatever is left.
     */
    fixed?: boolean;
    align?: 'start' | 'end';
    /**
     * Whether this column's cell may paint outside its column.
     *
     * A cell is one line, cut off at its column's edge, so that one long
     * runner name cannot make every row in the table three lines tall. The
     * exception is a cell that opens something anchored inside it -- a menu, a
     * popover -- which has to be let out or it is cut off at the row's edge.
     */
    overflows?: boolean;
    /** Keep operational status labels complete when the operator narrows a column. */
    wrap?: boolean;
    /**
     * `wide` columns are the ones a narrow desktop does without.
     *
     * Twelve columns in the 660 pixels a 768px window leaves is 55 pixels
     * each, which fits and says nothing. The columns that answer the page's
     * own question stay; the rest wait for the room to show them properly, and
     * come back in full on a phone, where every row is a card and there is a
     * whole line for each of them.
     */
    priority?: 'wide';
    /**
     * Start hidden. The column chooser still lists it, and the operator's choice
     * to show it is remembered like any other; a column added this way stays
     * out of the way of everyone who had already arranged the grid.
     */
    hiddenByDefault?: boolean;
  }

  export interface BulkAction {
    id: string;
    label: string;
    icon?: LucideIcon;
    danger?: boolean;
    /**
     * This action opens something rather than doing something to a set, so it
     * only makes sense for one row. It is offered whatever is selected, and
     * disabled with a reason while more than one row is ticked -- an operator
     * who ticked a row to act on it should not have to work out that the
     * button they want is on a menu somewhere else.
     */
    single?: boolean;
    /**
     * Act on the selected ids. Once it settles the selection is cleared, so
     * the same rows cannot be acted on twice by accident; resolve `false` to
     * keep it -- a confirmation the operator cancelled, say.
     */
    run: (ids: string[]) => void | boolean | Promise<void | boolean>;
  }
</script>

<!--
  The grid.

  TanStack Table's core builds the column and row models and owns column
  visibility; every pixel of markup is ours, because a table is where this
  product's density and keyboard behaviour actually live.

  Everything is server side: the fetcher receives the query, returns the page
  and the total, and the query itself lives in the URL so a filtered view can be
  pasted to a colleague. Sorting, paging and filters therefore never touch the
  rows in the browser.

  Keyboard: up and down move between rows, Enter opens, Space selects,
  Shift with the arrows extends the selection, Home and End jump to the ends.
-->
<script lang="ts" generics="T extends Record<string, unknown>">
  import { tick, untrack } from 'svelte';
  import {
    ChevronRight,
    ChevronsLeftRight,
    ChevronsRightLeft,
    Columns3,
    GripVertical,
    Maximize2,
    RotateCcw,
  } from '@lucide/svelte';
  import {
    columnVisibilityFeature,
    createTable,
    tableFeatures,
    type ColumnDef,
  } from '@tanstack/svelte-table';
  import { laterRead } from '../api/reads';
  import { layers } from '../keys';
  import { startColumnDrag, startColumnResize } from '../actions/columnGesture';
  import { shareWidth } from '../actions/shareWidth';
  import { visualStyle } from '../state/ui-style.svelte';
  import { prefs, type GridView } from '../state/prefs.svelte';
  import { viewport } from '../state/viewport.svelte';
  import { router } from '../router';
  import { FOCUS_PARAM, focusAddress } from '../table-focus';
  import { tableFocus } from '../state/table-focus.svelte';
  import Button from './Button.svelte';
  import Checkbox from './Checkbox.svelte';
  import EmptyState from './EmptyState.svelte';
  import ErrorState from './ErrorState.svelte';
  import Pagination from './Pagination.svelte';
  import TourPager from './TourPager.svelte';
  import { fullscreen } from '../command/fullscreen.svelte';
  import { Tour } from '../tour/tour.svelte';
  import Segmented from './Segmented.svelte';
  import Tooltip from './Tooltip.svelte';
  import Skeleton from './Skeleton.svelte';

  interface Props {
    /** Stable id. Column visibility and page size persist under it. */
    gridId: string;
    /** Names the table for assistive technology: "Runners". */
    label: string;
    columns: ReadonlyArray<GridColumn<T>>;
    /** Server-side fetch. Called whenever the query, the filters or `liveKey` change. */
    fetcher: (query: GridQuery, signal: AbortSignal) => Promise<GridPage<T>>;
    rowId: (row: T) => string;
    /** Anything serialisable. A change refetches from the first page. */
    filters?: unknown;
    defaultSort?: string;
    defaultOrder?: 'asc' | 'desc';
    selectable?: boolean;
    bulkActions?: ReadonlyArray<BulkAction>;
    /** What Enter and a click on a row do. */
    onopen?: (row: T) => void;
    /** Called with every page as it lands, for warming the fleet cache. */
    onrows?: (rows: T[], total: number) => void;
    /**
     * Bump to refetch. Pages pass the fleet's `shape`, so SSE keeps the grid
     * live without a round trip for every heartbeat; the grid itself refreshes
     * at most about once a second however fast the key moves.
     */
    liveKey?: number;
    /**
     * Ids of rows the page has already acted on, left out while the list's next
     * answer, which will not have them, is on its way.
     */
    gone?: ReadonlyArray<string>;
    noun?: string;
    /** What a row is called, for the tick box that picks it. A selectable grid gives one. */
    rowName?: (row: T) => string | undefined;
    emptyTitle?: string;
    emptyDescription?: string;
    /** The action that fills an empty grid. */
    emptyAction?: Snippet;
    /**
     * A list's own filter chips, drawn at the start of the grid toolbar so
     * choosing a filter and choosing a column share one row instead of two.
     */
    toolbar?: Snippet;
    /**
     * Rich content for a row opened in place -- a run's jobs, say -- drawn in
     * a row of its own beneath it. Given, every row gains a chevron that opens
     * it, and a click or Enter on the row itself opens it too, unless `onopen`
     * has another use for them.
     */
    expanded?: Snippet<[T]>;
    /** What the chevron and the phone's card call that content: "Jobs". */
    expandHeader?: string;
    /** Drop the grid's own border, radius and background: it sits flush inside a Panel. */
    bare?: boolean;
    /**
     * Share out the width the columns leave unused, so the table meets its
     * frame's right edge. On by default: every list here is a working list,
     * and a strip of nothing down its right-hand side reads as a page that has
     * not finished drawing. `false` keeps the columns at their own widths.
     */
    fill?: boolean;
    class?: string;
  }

  let {
    gridId,
    label,
    columns,
    fetcher,
    rowId,
    filters,
    defaultSort = '',
    defaultOrder = 'desc',
    selectable = false,
    bulkActions = [],
    onopen,
    onrows,
    liveKey = 0,
    gone = [],
    noun = 'rows',
    rowName,
    emptyTitle = `No ${noun} yet`,
    emptyDescription,
    emptyAction,
    toolbar,
    expanded,
    expandHeader = 'Details',
    bare = false,
    fill = true,
    class: className = '',
  }: Props = $props();

  /* -- rows opened in place ------------------------------------------------ */

  /**
   * Which rows are open, by id rather than by index, so a live refresh that
   * reorders the page leaves the run an operator is reading open.
   */
  let opened = $state<string[]>([]);
  const isOpen = (id: string): boolean => opened.includes(id);
  function setOpen(id: string, open: boolean): void {
    if (open === isOpen(id)) return;
    opened = open ? [...opened, id] : opened.filter((other) => other !== id);
  }

  /* -- query state, held in the URL --------------------------------------- */

  const limit = $derived(router.paramNumber('limit', prefs.pageSize(gridId)));
  const offset = $derived(router.paramNumber('offset', 0));
  const sort = $derived(router.param('sort', defaultSort));
  const order = $derived<'asc' | 'desc'>(
    router.param('order', defaultOrder) === 'asc' ? 'asc' : 'desc',
  );

  /** The filters by value: a page rebuilds the object whenever any part of the address changes. */
  const filterKey = $derived(JSON.stringify(filters ?? null));

  let rows = $state<T[]>([]);
  const shown = $derived(gone.length ? rows.filter((row) => !gone.includes(rowId(row))) : rows);
  let total = $state(0);
  let loading = $state(true);
  /**
   * True once the first request has answered, either way. The skeleton is
   * for the page that has nothing to show yet; a later fetch -- a live
   * refresh, a filter change -- keeps whatever is on screen until its answer
   * lands, because a grid that flashes back to grey bars every time an event
   * arrives is a grid nobody can read.
   */
  let settled = $state(false);
  let error = $state<unknown>(null);
  /**
   * The fetch in flight is a live refresh, which keeps the rows on screen and so
   * must not be announced as a page that is loading: a busy fleet would have a
   * screen reader say "Loading" and then the count once a second. A change the
   * operator made -- a filter, a page, a sort -- still does.
   */
  let quiet = $state(false);
  /**
   * The count read out: what the operator last asked for, and not what a live
   * refresh made of it, or a busy list is a voice counting to itself.
   */
  let announced = $state('');
  let lastFilterKey = '';

  /** A short debounce so a burst of changes costs one request, not forty. */
  const DEBOUNCE_MS = 120;
  /**
   * How often a live refresh may run, and how long the grid will go without
   * one while frames keep arriving. A trailing debounce alone was reset by
   * every frame, so a stream busier than one frame per 120ms -- a crash loop,
   * a busy fleet's heartbeats -- meant the timer never fired and the page
   * never refreshed; below that rate it was a round trip per frame.
   */
  const LIVE_EVERY_MS = 1000;

  /** The request in flight, so a newer one can end it. */
  let inflight: AbortController | null = null;
  /** The query the rows on screen answer, for a live refresh to repeat. */
  let current: GridQuery | null = null;
  let liveTimer: ReturnType<typeof setTimeout> | null = null;
  let lastLiveAt = 0;
  /** A live change landed while a fetch was in flight: refresh once it lands. */
  let liveAgain = false;
  /**
   * When a mouse last moved over a row's own controls. A live change waits this
   * long after it, so a row does not move between the aim and the press; no
   * longer, or a mouse left lying there would stop the list.
   */
  let aimedAt = 0;
  const AIM_MS = 1500;
  const onControls = (target: EventTarget | null): boolean =>
    target instanceof Element && Boolean(target.closest('td.pick, td.expand, td.acts'));
  /** Tells a refresh that asked for a live read to wait for it. */
  const later = laterRead();

  function fetchNow(query: GridQuery): void {
    inflight?.abort();
    const controller = new AbortController();
    inflight = controller;
    loading = true;
    void (async () => {
      try {
        const page = await fetcher(query, controller.signal);
        if (controller.signal.aborted) return;
        rows = page.items;
        total = page.total;
        error = null;
        if (!quiet || !announced) announced = `${page.total} ${noun}`;
        onrows?.(page.items, page.total);
      } catch (cause) {
        if (controller.signal.aborted) return;
        if (cause instanceof DOMException && cause.name === 'AbortError') return;
        error = cause;
        announced = '';
      } finally {
        if (!controller.signal.aborted) {
          loading = false;
          settled = true;
          if (inflight === controller) inflight = null;
          if (liveAgain) {
            liveAgain = false;
            scheduleLive();
          }
        }
      }
    })();
  }

  /**
   * Refresh for a live change: soon, but not more than once a second, and
   * never by abandoning a request that is already on its way -- under a
   * sustained stream that would be a page that never finishes loading.
   */
  function scheduleLive(): void {
    later.ask();
    if (liveTimer !== null) return;
    const wait = Math.max(DEBOUNCE_MS, lastLiveAt + LIVE_EVERY_MS - Date.now());
    const refresh = (): void => {
      const aiming = aimedAt + AIM_MS - Date.now();
      if (aiming > 0) {
        liveTimer = setTimeout(refresh, aiming);
        return;
      }
      liveTimer = null;
      const query = current;
      if (!query) return later.send();
      if (inflight) {
        liveAgain = true;
        return;
      }
      lastLiveAt = Date.now();
      quiet = true;
      later.send(() => fetchNow(query));
    };
    liveTimer = setTimeout(refresh, wait);
  }

  $effect(() => {
    // Built here, from values, so that a change to the address that is not about
    // this list (the job that is open) is not taken for a new question.
    const query: GridQuery = { limit, offset, sort, order };
    // A filter change means the operator is looking at a different set: page
    // one, and nothing selected from the old set still ticked out of sight.
    if (lastFilterKey && lastFilterKey !== filterKey) {
      selected = [];
      if (query.offset !== 0) {
        lastFilterKey = filterKey;
        router.setQuery({ offset: null });
        return;
      }
    }
    lastFilterKey = filterKey;
    current = query;

    // A live refresh waiting for the old query would answer the wrong
    // question; the fetch below covers it.
    if (liveTimer !== null) {
      clearTimeout(liveTimer);
      liveTimer = null;
    }
    loading = true;
    quiet = false;
    lastFocused = 0;
    const timer = setTimeout(() => later.send(() => fetchNow(query)), DEBOUNCE_MS);
    return () => {
      clearTimeout(timer);
      // The rows on screen must never answer a query the operator has left.
      inflight?.abort();
      inflight = null;
    };
  });

  // A page the list has shrunk out from under -- the last page emptied by a live
  // refresh, or a pasted `?offset=` from before the fleet shrank -- answers no
  // rows beside a total that says there are some. Step back to the last page that
  // has rows rather than say "none" next to "51-50 of 50". `loading` keeps this
  // from acting on the answer to a query the operator has already left, and the
  // step replaces the history entry so Back does not return to the dead page.
  // Several grids on one page (the orphan review) share one offset parameter, so
  // a shorter list pulls the longer ones back with it.
  $effect(() => {
    if (!settled || loading || error || rows.length > 0) return;
    if (total <= 0 || offset <= 0 || limit <= 0) return;
    const lastOffset = Math.max(0, (Math.ceil(total / limit) - 1) * limit);
    router.setQuery({ offset: lastOffset || null });
  });

  // The first value of liveKey is the one the initial fetch already answers;
  // every later change is a live event worth a refresh.
  let liveSeen = false;
  $effect(() => {
    void liveKey;
    untrack(() => {
      if (!liveSeen) {
        liveSeen = true;
        return;
      }
      scheduleLive();
    });
  });

  $effect(() => () => {
    if (liveTimer !== null) clearTimeout(liveTimer);
    inflight?.abort();
    later.send();
  });

  /* -- the table model ------------------------------------------------------ */

  const features = tableFeatures({ columnVisibilityFeature });

  // Read once on mount: the operator's stored choice is the starting point, and
  // it is theirs to change from there.
  let visibility = $state<Record<string, boolean>>(
    untrack(() => {
      // A grid arranged before a column became hidden by default keeps it.
      prefs.upgradeShownColumns(
        gridId,
        columns.filter((c) => c.hiddenByDefault).map((c) => c.id),
      );
      return Object.fromEntries(
        columns.map((c) => [c.id, prefs.isColumnVisible(gridId, c.id, c.hiddenByDefault)]),
      );
    }),
  );

  const orderedColumns = $derived.by(() => {
    const byColumnId = new Map(columns.map((column) => [column.id, column]));
    return prefs
      .columnOrder(
        gridId,
        columns.map((column) => column.id),
      )
      .map((id) => byColumnId.get(id))
      .filter((column): column is GridColumn<T> => Boolean(column));
  });

  const definitions = $derived(
    orderedColumns.map(
      (column) =>
        ({
          id: column.id,
          header: column.header,
          accessorFn: (row: T) => (column.value ? column.value(row) : ''),
        }) as ColumnDef<typeof features, T, unknown>,
    ),
  );

  const table = createTable<typeof features, T>({
    features,
    get data() {
      return shown;
    },
    get columns() {
      return definitions;
    },
    getRowId: (row: T) => rowId(row),
    state: {
      get columnVisibility() {
        return visibility;
      },
    },
  });

  /* -- how wide the columns are ---------------------------------------------
   * Defaults divide the frame when they need to fit, and otherwise use only
   * the useful width they declare. An operator's explicit widths are measures,
   * so the grid frame scrolls rather than silently undoing their resize. The
   * arithmetic is done here rather than in CSS because a percentage inside a
   * `calc()` does not resolve for a column of a fixed-layout table -- Chrome
   * quietly falls back to dividing the width equally, which throws away every
   * proportion the pages asked for.
   * ---------------------------------------------------------------------- */

  let frame = $state<HTMLDivElement | null>(null);
  let frameWidth = $state(0);
  /** What a rem is worth here, read once: the root font size is not ours to assume. */
  let remPx = $state(16);

  $effect(() => {
    const element = frame;
    if (!element) return;
    /*
      Re-read with every measurement rather than once: a `fixed` column is
      emitted in absolute pixels, so a root font size that changed under the
      page -- a browser's own font setting, which Chrome applies live -- would
      leave those columns sized against a rem that no longer exists. A font
      change resizes the frame too, so the observer is already firing.
    */
    const readRem = (): void => {
      const root = parseFloat(getComputedStyle(document.documentElement).fontSize);
      if (Number.isFinite(root) && root > 0) remPx = root;
    };
    readRem();
    /*
      Measured in the observer, acted on a frame later, and coalesced: a resize
      notification is delivered inside the browser's own rendering steps, and
      writing state there lays the frame out a second time -- which is both the
      "ResizeObserver loop" warning and a frame of work charged to whatever
      else was queued. A frame's delay in a column width nobody can see is the
      cheaper side of that trade.
    */
    let queued = 0;
    const measure = (): void => {
      queued = 0;
      readRem();
      frameWidth = element.clientWidth;
    };
    const observer = new ResizeObserver(() => {
      if (queued === 0) queued = requestAnimationFrame(measure);
    });
    observer.observe(element);
    frameWidth = element.clientWidth;
    return () => {
      observer.disconnect();
      if (queued !== 0) cancelAnimationFrame(queued);
    };
  });

  /** What a column with nothing to say about its width is worth. */
  const DEFAULT_SHARE_REM = 8;
  /** The tick column, which is a control rather than a column of data. */
  const PICK_SHARE_REM = 2.5;
  /** The chevron column, for the same reason. */
  const EXPAND_SHARE_REM = 2.25;

  /**
   * A declared width in pixels.
   *
   * Anything the browser could be trusted to parse but this cannot -- a
   * `clamp()`, a percentage -- falls back to an ordinary share rather than to
   * a NaN, which would take the whole table's arithmetic with it.
   */
  function share(width: string | undefined, rem: number): number {
    const measure = width ? /^([\d.]+)(rem|px)$/.exec(width.trim()) : null;
    const value = measure ? Number(measure[1]) : Number.NaN;
    if (!Number.isFinite(value) || value <= 0) return DEFAULT_SHARE_REM * rem;
    return measure![2] === 'px' ? value : value * rem;
  }

  /*
   * Which band the window is in, from the app's one listener rather than two
   * more per grid. Asked of script at all -- rather than left to a media query,
   * where a responsive rule belongs -- because the column widths are worked out
   * here: a column hidden by CSS would still have been given its share of the
   * frame, and the columns left would be narrower than the space they actually
   * have. `viewport.phone` is the card threshold; below it there is no band,
   * because every column has a line of its own again.
   */
  const narrowDesktop = $derived(viewport.narrow);
  /*
    Which of the two phone layouts this grid is in, and the operator's answer
    wins: `cards` gives every row a card that names its values, `rows` keeps the table
    and lets the frame scroll to the columns that do not fit. The choice is
    only asked below the phone threshold, because above it there is room for
    the table and the cards never appear.
  */
  const view = $derived<GridView>(
    prefs.gridViewFor(gridId, visualStyle.choice === 'mission-control' ? 'cards' : 'rows'),
  );
  const cards = $derived(viewport.phone && view === 'cards');
  /*
    The table on a phone, which is what a grid does unless it has been told
    otherwise: the same shape as on a desktop, so the page an operator learned
    at a desk is the page they get on a phone. The columns cannot divide 360
    pixels between them and still say anything, so here alone a declared width
    is taken as the measure it names and the frame scrolls sideways to reach
    the rest -- the trade this layout makes, and the reason Cards is one press
    away. The page around it still does not scroll: the frame clips.
  */
  const phoneRows = $derived(viewport.phone && view === 'rows');

  const byId = $derived(new Map(orderedColumns.map((c) => [c.id, c])));
  const sortColumn = $derived(columns.find((c) => c.id === sort));
  const visibleColumns = $derived(
    table
      .getVisibleLeafColumns()
      .map((c) => byId.get(c.id))
      .filter((c): c is GridColumn<T> => Boolean(c))
      .filter((c) => !(narrowDesktop && c.priority === 'wide')),
  );
  /*
    A card draws the row's actions on its head line, after the first column, so
    a card's cells are written in that order too: Tab and a screen reader then
    reach the actions where they are seen, not after every figure under them. The
    headings follow, because a screen reader pairs the two by their place.
  */
  const bodyColumns = $derived.by(() => {
    const acts = visibleColumns.findIndex((c) => c.id === 'actions');
    if (!cards || acts < 2) return visibleColumns;
    return [
      visibleColumns[0]!,
      visibleColumns[acts]!,
      ...visibleColumns.filter((_, at) => at !== 0 && at !== acts),
    ];
  });
  const modelRows = $derived(table.getRowModel().rows);

  // Kept locally while a pointer moves, then persisted once on release. A
  // drag should repaint at pointer speed without writing storage at pointer
  // speed, and an account-backed preference should become one request rather
  // than hundreds when those preferences are synchronised.
  let layoutWidths = $state<Record<string, number>>(
    untrack(() =>
      Object.fromEntries(
        columns.flatMap((column) => {
          const width = prefs.columnWidth(gridId, column.id);
          return width === undefined ? [] : [[column.id, width]];
        }),
      ),
    ),
  );

  const hasCustomWidths = $derived(Object.keys(layoutWidths).length > 0);

  /**
   * Every visible column's width, and the table's.
   *
   * Under a fixed layout a declared width is taken literally, so nine columns
   * that each know what they are worth add up to a table wider than the window,
   * which is the sideways scroll the defaults are not supposed to have.
   * Sharing the frame out instead keeps the same relative weights, fills the
   * width exactly at any size, and means no column is ever squeezed to nothing
   * while another keeps its full measure.
   *
   * Columns that add up to less than the frame are given the rest of it (see
   * `shareWidth`): the ones nobody has sized take it, so a dragged column keeps
   * the width it was dragged to. That width is drawn here and never stored; the
   * stored layout is only what the operator chose.
   */
  const columnWidths = $derived.by(() => {
    const none = {
      pick: undefined,
      expand: undefined,
      columns: visibleColumns.map(() => undefined),
      table: undefined,
    };
    // A card has no columns to divide, and a width left on the heading strip
    // would squeeze the sort controls into the shapes of columns that are no
    // longer there.
    if (cards || frameWidth <= 0) return none;

    const wanted = visibleColumns.map(
      (column) => layoutWidths[column.id] ?? share(column.width, remPx),
    );
    // The tick and the chevron are controls like any other, so they are
    // measured rather than shared.
    const pick = selectable ? PICK_SHARE_REM * remPx : 0;
    const expand = expanded ? EXPAND_SHARE_REM * remPx : 0;
    const total = wanted.reduce((sum, value) => sum + value, pick + expand);
    const px = (value: number) => `${value.toFixed(2)}px`;

    // A drag in progress: every other column holds the width it was drawn at
    // when the drag began, so the edge stays under the pointer. Sharing the
    // spare out afresh on every move gave some of each pixel to the columns
    // left of the edge, and the handle crept away from the cursor. The share
    // is worked out again once the drag ends.
    if (frozen) {
      const held = frozen;
      const drawn = visibleColumns.map((column, index) =>
        column.id === held.column ? wanted[index]! : (held.widths[column.id] ?? wanted[index]!),
      );
      const width = drawn.reduce((sum, value) => sum + value, pick + expand);
      return {
        pick: selectable ? px(pick) : undefined,
        expand: expanded ? px(expand) : undefined,
        columns: drawn.map(px),
        table: px(width),
      };
    }

    // Defaults that want more than the frame still fit it: what the measured
    // columns leave is divided in the proportions the rest asked for. Once the
    // operator resizes a column, that explicit measure wins and the grid's own
    // frame scrolls if necessary; silently shrinking every other column would
    // make the resize handle lie.
    if (!phoneRows && !hasCustomWidths && total >= frameWidth) {
      const measured =
        pick +
        expand +
        visibleColumns.reduce((sum, column, index) => sum + (column.fixed ? wanted[index]! : 0), 0);
      const shared = visibleColumns.reduce(
        (sum, column, index) => sum + (column.fixed ? 0 : wanted[index]!),
        0,
      );
      if (shared <= 0) return none;
      // Never below zero: a frame narrower than the controls in it is a frame
      // the phone's card layout has already taken over.
      const spare = Math.max(0, frameWidth - measured);
      return {
        pick: selectable ? px(pick) : undefined,
        expand: expanded ? px(expand) : undefined,
        columns: visibleColumns.map((column, index) =>
          column.fixed ? px(wanted[index]!) : px((wanted[index]! / shared) * spare),
        ),
        table: undefined,
      };
    }

    /*
      Every column gets what it asked for, and when that leaves part of the
      frame empty the spare is shared out. The widths are emitted rather than
      left to the automatic layout, or the longest repository name on the page
      would decide how wide the table is and the ellipsis could never fire.
    */
    const drawn =
      fill && total < frameWidth
        ? shareWidth(
            [
              ...(selectable ? [{ width: pick, fixed: true }] : []),
              ...(expanded ? [{ width: expand, fixed: true }] : []),
              ...visibleColumns.map((column, index) => ({
                width: wanted[index]!,
                fixed: column.fixed === true,
                hand: layoutWidths[column.id] !== undefined,
              })),
            ],
            frameWidth,
          ).slice((selectable ? 1 : 0) + (expanded ? 1 : 0))
        : wanted;
    const width = drawn.reduce((sum, value) => sum + value, pick + expand);
    return {
      pick: selectable ? px(pick) : undefined,
      expand: expanded ? px(expand) : undefined,
      columns: drawn.map(px),
      table: width > 0 ? px(width) : undefined,
    };
  });

  const MIN_COLUMN_PX = 56;
  const MAX_COLUMN_PX = 640;

  function setLayoutWidth(column: GridColumn<T>, width: number, persist = false): void {
    const next = Math.max(MIN_COLUMN_PX, Math.min(MAX_COLUMN_PX, Math.round(width)));
    layoutWidths = { ...layoutWidths, [column.id]: next };
    if (persist) prefs.setColumnWidth(gridId, column.id, next);
  }

  /** The widths drawn when a drag began, held while it lasts (see `columnWidths`). */
  let frozen = $state<{ column: string; widths: Record<string, number> } | null>(null);

  function beginResize(event: PointerEvent, column: GridColumn<T>): void {
    const heading = (event.currentTarget as HTMLElement).closest('th');
    const startWidth = heading?.getBoundingClientRect().width ?? share(column.width, remPx);
    startColumnResize(event, startWidth, {
      move: (width) => {
        // Read on the first move rather than the press, which may be a
        // double-click that restores the width instead.
        if (!frozen) frozen = { column: column.id, widths: drawnWidths() };
        setLayoutWidth(column, width);
      },
      done: () => {
        frozen = null;
        const width = layoutWidths[column.id];
        if (width !== undefined) prefs.setColumnWidth(gridId, column.id, width);
      },
    });
  }

  /** Every visible column's width as it is drawn now, by column id. */
  function drawnWidths(): Record<string, number> {
    const widths: Record<string, number> = {};
    for (const heading of frame?.querySelectorAll<HTMLElement>('thead th[data-table-column]') ??
      []) {
      const id = heading.dataset.tableColumn;
      if (id) widths[id] = heading.getBoundingClientRect().width;
    }
    return widths;
  }

  function resizeByKey(event: KeyboardEvent, column: GridColumn<T>): void {
    if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return;
    event.preventDefault();
    event.stopPropagation();
    resizeBy(column, event.key === 'ArrowRight' ? 1 : -1);
  }

  function resizeBy(column: GridColumn<T>, by: -1 | 1): void {
    const current =
      drawnWidths()[column.id] ?? layoutWidths[column.id] ?? share(column.width, remPx);
    setLayoutWidth(column, current + by * 8, true);
  }

  function resetColumnWidth(column: GridColumn<T>): void {
    const { [column.id]: _removed, ...rest } = layoutWidths;
    layoutWidths = rest;
    prefs.clearColumnWidth(gridId, column.id);
  }

  let draggedColumn = $state('');
  let dropColumn = $state('');

  function beginMove(event: PointerEvent, column: GridColumn<T>): void {
    if (!frame) return;
    // The last heading the pointer crossed, kept because a finger dragging
    // along a 44px strip drifts off it. Without this the drag would silently
    // become a no-op whenever it ended a few pixels below the headings.
    let target = '';
    startColumnDrag(event, frame, {
      over: (id) => {
        draggedColumn = column.id;
        if (id) target = id;
        dropColumn = target === column.id ? '' : target;
      },
      drop: (id) => {
        if (id) target = id;
        if (target) moveColumn(column.id, target);
        draggedColumn = '';
        dropColumn = '';
      },
      cancel: () => {
        draggedColumn = '';
        dropColumn = '';
      },
    });
  }

  function moveColumn(id: string, target: string): void {
    if (id === target) return;
    const order = prefs.columnOrder(
      gridId,
      columns.map((column) => column.id),
    );
    const from = order.indexOf(id);
    const to = order.indexOf(target);
    if (from < 0 || to < 0) return;
    order.splice(from, 1);
    order.splice(to, 0, id);
    prefs.setColumnOrder(gridId, order);
  }

  function moveColumnBy(column: GridColumn<T>, by: -1 | 1): void {
    const order = prefs.columnOrder(
      gridId,
      columns.map((item) => item.id),
    );
    const index = order.indexOf(column.id);
    const target = order[index + by];
    if (!target) return;
    // The control pressed moves in the document with its column, which drops the
    // focus on it, and the next press would go nowhere.
    const pressed = document.activeElement as HTMLElement | null;
    moveColumn(column.id, target);
    void tick().then(() => pressed?.focus());
  }

  function moveByKey(event: KeyboardEvent, column: GridColumn<T>): void {
    if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return;
    event.preventDefault();
    event.stopPropagation();
    moveColumnBy(column, event.key === 'ArrowLeft' ? -1 : 1);
  }

  function resetLayout(): void {
    layoutWidths = {};
    visibility = Object.fromEntries(columns.map((c) => [c.id, !c.hiddenByDefault]));
    prefs.resetColumnLayout(gridId);
  }

  function toggleColumn(id: string, visible: boolean): void {
    visibility = { ...visibility, [id]: visible };
    prefs.setColumnVisible(gridId, id, visible, columns.find((c) => c.id === id)?.hiddenByDefault);
  }

  /* -- sorting and paging --------------------------------------------------- */

  function toggleSort(column: GridColumn<T>): void {
    if (!column.sortable) return;
    const first = column.sorts ? 'asc' : 'desc';
    const next = sort !== column.id ? first : order === 'asc' ? 'desc' : 'asc';
    router.setQuery({ sort: column.id, order: next, offset: null });
  }

  /** The order as it looks on screen, for the arrow and for what is announced. */
  const shownOrder = (column: GridColumn<T>): 'asc' | 'desc' =>
    (order === 'asc') === (column.sorts !== 'elapsed') ? 'asc' : 'desc';

  function goTo(nextOffset: number): void {
    router.setQuery({ offset: nextOffset || null });
  }

  function setLimit(nextLimit: number): void {
    prefs.setPageSize(gridId, nextLimit);
    router.setQuery({ limit: nextLimit, offset: null });
  }

  /* -- selection ------------------------------------------------------------- */

  let selected = $state<string[]>([]);
  // Rows, not row numbers. A refresh that drops the first row moves every
  // number up by one, so a remembered number named the row below the outlined
  // one, and Space and Enter acted on a job nobody had chosen.
  let anchorId = $state<string | null>(null);
  let focusedId = $state<string | null>(null);
  let body = $state<HTMLTableSectionElement | null>(null);

  const pageIds = $derived(modelRows.map((r) => r.id));
  const anchor = $derived(anchorId === null ? -1 : pageIds.indexOf(anchorId));
  const focused = $derived(focusedId === null ? -1 : pageIds.indexOf(focusedId));
  // A focused row that leaves the list hands Tab to the row that took its place,
  // or the last one, rather than sending somebody back to the top.
  let lastFocused = $state(0);
  $effect(() => {
    if (focused >= 0) lastFocused = focused;
  });
  const tabStop = $derived(
    focused >= 0 ? focused : Math.max(0, Math.min(lastFocused, modelRows.length - 1)),
  );
  const allSelected = $derived(pageIds.length > 0 && pageIds.every((id) => selected.includes(id)));
  const someSelected = $derived(selected.length > 0 && !allSelected);

  function isSelected(id: string): boolean {
    return selected.includes(id);
  }

  function setSelected(id: string, on: boolean): void {
    selected = on ? [...new Set([...selected, id])] : selected.filter((s) => s !== id);
  }

  function toggleAll(): void {
    selected = allSelected
      ? selected.filter((id) => !pageIds.includes(id))
      : [...new Set([...selected, ...pageIds])];
  }

  async function runBulk(action: BulkAction): Promise<void> {
    const ids = selected;
    if ((await action.run(ids)) !== false) selected = [];
  }

  function selectRange(from: number, to: number): void {
    const [lo, hi] = from < to ? [from, to] : [to, from];
    const ids = pageIds.slice(lo, hi + 1);
    selected = [...new Set([...selected, ...ids])];
  }

  function focusRow(index: number): void {
    if (index < 0 || index >= modelRows.length) return;
    focusedId = pageIds[index] ?? null;
    queueMicrotask(() => body?.querySelector<HTMLElement>(`[data-row="${index}"]`)?.focus());
  }

  function openRow(index: number): void {
    const row = modelRows[index];
    if (!row) return;
    if (onopen) onopen(row.original);
    else if (expanded) setOpen(row.id, !isOpen(row.id));
  }

  function onBodyKeydown(event: KeyboardEvent): void {
    // Only the row itself. A link, a copy button or a menu inside a cell has
    // its own meaning for Enter, Space and the arrows, and swallowing them
    // here opened the row instead of the link and moved the grid's focus
    // while a menu was open.
    if (!(event.target instanceof HTMLTableRowElement)) return;
    const index = Number(event.target.dataset.row);
    switch (event.key) {
      case 'ArrowDown':
        event.preventDefault();
        if (event.shiftKey && selectable && index >= 0)
          selectRange(anchor >= 0 ? anchor : index, Math.min(index + 1, modelRows.length - 1));
        focusRow(index + 1);
        break;
      case 'ArrowUp':
        event.preventDefault();
        if (event.shiftKey && selectable && index >= 0)
          selectRange(anchor >= 0 ? anchor : index, Math.max(index - 1, 0));
        focusRow(index - 1);
        break;
      case 'Home':
        event.preventDefault();
        focusRow(0);
        break;
      case 'End':
        event.preventDefault();
        focusRow(modelRows.length - 1);
        break;
      case 'Enter':
        event.preventDefault();
        openRow(index);
        break;
      // The arrows a tree uses, for the same gesture: a row that opens in
      // place is a branch, and an operator who has learned one has learned
      // the other.
      case 'ArrowRight':
      case 'ArrowLeft':
        if (!expanded) return;
        event.preventDefault();
        {
          const id = pageIds[index];
          if (id) setOpen(id, event.key === 'ArrowRight');
        }
        break;
      case ' ':
        if (!selectable) return;
        event.preventDefault();
        {
          const id = pageIds[index];
          if (id) {
            setSelected(id, !isSelected(id));
            anchorId = id;
          }
        }
        break;
      default:
        break;
    }
  }

  /* Focus: this table alone, full page ---------------------------------------
   * The page is not rebuilt for it. The same grid, in the same route, marks the
   * elements between itself and the page's <main>, and the stylesheet hides
   * every sibling along that path (the header, the band, the other panels) while
   * the shell swaps its chrome for a slim bar. So filters, sort, selection, an
   * open drawer and the column layout are simply still there, because nothing
   * that holds them was ever unmounted.
   * ---------------------------------------------------------------------- */

  let root = $state<HTMLDivElement | null>(null);
  const inFocus = $derived(tableFocus.shell && router.param(FOCUS_PARAM) === gridId);
  const focusHref = $derived(focusAddress(router.pathname, router.search, gridId));

  $effect(() => tableFocus.register(gridId));

  $effect(() => {
    const element = root;
    if (!inFocus || !element) return;
    return untrack(() => holdFocus(element));
  });

  /**
   * Mark the page for focus, and return what unmarks it.
   *
   * What fills the page is the grid's card: the Panel it sits bare inside, with
   * the card's search and its chips, since those are the grid's own filters; a
   * grid with a frame of its own is its own card. Everything between that card
   * and <main> is the path, whose other children the stylesheet hides, and
   * everything from the grid up is told to fill, so the rows scroll inside the
   * page while the bar and the pagination stay put.
   */
  function holdFocus(element: HTMLElement): () => void {
    const main = element.closest('main');
    const card = (bare ? element.closest<HTMLElement>('[data-grid-card]') : null) ?? element;
    const unmark: Array<() => void> = [];
    const mark = (node: HTMLElement, name: string): void => {
      unmark.push(tableFocus.mark(node, name));
    };
    mark(card, 'data-focus-unit');
    for (let node: HTMLElement | null = element; node; node = node.parentElement) {
      mark(node, 'data-focus-fill');
      if (node !== card && card.contains(node)) continue;
      if (node !== card) mark(node, 'data-focus-path');
      if (node === main || !main) break;
    }
    const release = tableFocus.claim(gridId);
    return () => {
      release();
      for (const take of unmark) take();
    };
  }

  /* -- the column chooser ----------------------------------------------------- */

  let chooserOpen = $state(false);
  let chooser = $state<HTMLDivElement | null>(null);

  /* -- the tour: a wall display nobody scrolls ---------------------------------
   * Focus in full screen is a table put on a wall, and rows past the foot of a
   * wall are rows nobody sees. So there, and only there, the rows are shown a
   * page at a time, and after the last of them the list's next page is
   * fetched, round to the first again. Focus at a desk stays a still table:
   * rows that moved under somebody reading or selecting them would be worse
   * than a scroll. The tour waits for anything an operator has in hand, a
   * selection, an open row, the column chooser, a drawer or dialog, since
   * turning the page would take it away or carry on behind it.
   * ---------------------------------------------------------------------- */

  const touring = $derived(inFocus && fullscreen.active && !viewport.phone);
  const tour = new Tour({
    items: (scroller) => Array.from(scroller.querySelectorAll<HTMLElement>('tbody > tr[data-row]')),
    enabled: () => touring,
    busy: () =>
      loading || selected.length > 0 || opened.length > 0 || chooserOpen || layers.size > 0,
    total: () => total,
    noun: () => ({ plural: noun, from: offset }),
    more: () => total > limit,
    next: () => {
      if (total <= limit) return false;
      goTo(offset + limit >= total ? 0 : offset + limit);
      return true;
    },
  });
  $effect(() => {
    void touring;
    tour.refresh();
  });

  $effect(() => {
    if (!chooserOpen) return;
    const layer = layers.push('dropdown', () => {
      // Focus inside the panel goes when the panel does, and a keyboard user
      // would land on the document with the next Tab starting from its top.
      // Only then: Escape pressed with focus elsewhere must not pull it back.
      const inside = chooser?.contains(document.activeElement);
      chooserOpen = false;
      if (inside) chooser?.querySelector('button')?.focus();
    });
    const onDocument = (event: MouseEvent) => {
      if (!chooser?.contains(event.target as Node)) chooserOpen = false;
    };
    document.addEventListener('mousedown', onDocument);
    return () => {
      layers.remove(layer);
      document.removeEventListener('mousedown', onDocument);
    };
  });

  // `total === 0` as well: an empty page beside a positive total is a page past
  // the end, which the effect above steps back from, not a list with nothing in it.
  // Every row the server has may be one the page has just taken away.
  const isEmpty = $derived(settled && !error && modelRows.length === 0 && total <= rows.length);
</script>

{#snippet headingLabel(text: string)}
  <!--
    The column's name, with its whole text in a bubble when the column is too
    narrow for it. A working page at 1440 divides eleven or twelve columns into
    a frame of about 1150px, so a heading arrives as two or three letters plus
    an ellipsis; this is what turns that back into words. A heading that fits
    says nothing, since the words are already in front of the reader.
  -->
  <Tooltip bare whenTruncated {text} placement="bottom">
    <span class="heading-label">{text}</span>
  </Tooltip>
{/snippet}

<div
  class="grid {className}"
  class:rows={phoneRows}
  class:custom={hasCustomWidths}
  class:bare
  class:in-focus={inFocus}
  data-grid-id={gridId}
  bind:this={root}
>
  <div class="toolbar">
    {#if toolbar}<div class="toolbar-start" data-focus-head>{@render toolbar()}</div>{/if}
    {#if selectable && selected.length > 0}
      <div class="bulk" role="group" aria-label="Actions for the selected {noun}">
        <span class="bulk-count tabular">{selected.length} selected</span>
        {#each bulkActions as action (action.id)}
          {@const tooMany = action.single === true && selected.length > 1}
          <Button
            size="sm"
            variant={action.danger ? 'danger' : 'secondary'}
            icon={action.icon}
            disabled={tooMany}
            reason={tooMany
              ? `${action.label} works on one at a time. Tick just one to use it.`
              : undefined}
            onclick={() => void runBulk(action)}
          >
            {action.label}
          </Button>
        {/each}
        <Button size="sm" variant="ghost" onclick={() => (selected = [])}>Clear selection</Button>
      </div>
    {/if}
    <!-- The grid's own controls, together at the end of its toolbar. Leaving
         focus puts the keyboard back on the Focus link by `.tools a[href]`, so
         it is the only link in here. -->
    <div class="tools">
      {#if viewport.phone}
        <!--
          The layout choice, where the two layouts differ, in the toolbar
          where it can be seen. It lived inside the Columns panel for a while,
          to save the room, and an operator on a tablet looking for cards
          reported it missing: a choice that changes the whole list has to be
          on the screen, not behind a button named for something else. It is
          this grid's alone and outlives the visit; Settings holds the default
          for a grid nobody has decided.
        -->
        <Segmented
          label="How a {noun.replace(/s$/, '')} is laid out"
          value={view}
          options={[
            { value: 'cards', label: 'Cards', name: 'A card for each row, every value named' },
            { value: 'rows', label: 'Rows', name: 'The table, scrolling sideways' },
          ]}
          onchange={(next) => prefs.setGridView(gridId, next as GridView)}
        />
      {/if}
      {#if sortColumn && !visibleColumns.includes(sortColumn)}
        <!-- The heading that would say so is hidden or folded away. -->
        <span class="sorted-by"
          >Sorted by {sortColumn.header} {shownOrder(sortColumn) === 'asc' ? '↑' : '↓'}</span
        >
      {/if}
      {#if tableFocus.shell && !inFocus}
        <!-- A link, because it goes somewhere: the same page, with this table alone. -->
        <Button
          size="sm"
          variant="ghost"
          icon={Maximize2}
          href={focusHref}
          help="Show only this table, full page"
          keys={['f']}
        >
          Focus
        </Button>
      {/if}
      <div class="chooser-wrap" bind:this={chooser}>
        <Button
          size="sm"
          variant="ghost"
          icon={Columns3}
          ariaExpanded={chooserOpen}
          ariaHaspopup="dialog"
          ariaControls="{gridId}-columns"
          onclick={() => (chooserOpen = !chooserOpen)}
        >
          Columns
        </Button>
        {#if chooserOpen}
          <div class="chooser" id="{gridId}-columns" role="group" aria-label="Column layout">
            {#each orderedColumns as column (column.id)}
              <!--
              A column the window is too narrow for is still listed, and still
              takes the operator's choice, because that choice is theirs and
              outlives this window size -- but it says why ticking it changes
              nothing they can see. A tick that does nothing and does not say so
              is the kind of control that gets reported as broken.
            -->
              <div class="chooser-row">
                <!-- One that cannot be hidden is listed all the same: this is
                     where a keyboard moves and sizes every column. -->
                <Checkbox
                  label={column.header}
                  disabled={column.hideable === false}
                  description={column.hideable === false
                    ? 'Always shown'
                    : narrowDesktop && column.priority === 'wide'
                      ? 'Shown when the window is wider'
                      : undefined}
                  checked={visibility[column.id] !== false}
                  onchange={(on) => toggleColumn(column.id, on)}
                />
                <span class="chooser-move">
                  <Tooltip bare title="Move {column.header} left">
                    <button
                      type="button"
                      aria-label="Move {column.header} left"
                      onclick={() => moveColumnBy(column, -1)}>←</button
                    >
                  </Tooltip>
                  <Tooltip bare title="Move {column.header} right">
                    <button
                      type="button"
                      aria-label="Move {column.header} right"
                      onclick={() => moveColumnBy(column, 1)}>→</button
                    >
                  </Tooltip>
                  <!-- A card has no columns to size. -->
                  {#if !cards}
                    {@const undrawn = visibleColumns.includes(column)
                      ? undefined
                      : visibility[column.id] === false
                        ? 'Hidden. Show the column to size it.'
                        : 'Shown when the window is wider.'}
                    <Tooltip bare title="Make {column.header} narrower" reason={undrawn}>
                      <button
                        type="button"
                        aria-label="Make {column.header} narrower"
                        aria-disabled={undrawn ? 'true' : undefined}
                        onclick={() => !undrawn && resizeBy(column, -1)}
                        ><ChevronsRightLeft size={14} aria-hidden="true" /></button
                      >
                    </Tooltip>
                    <Tooltip bare title="Make {column.header} wider" reason={undrawn}>
                      <button
                        type="button"
                        aria-label="Make {column.header} wider"
                        aria-disabled={undrawn ? 'true' : undefined}
                        onclick={() => !undrawn && resizeBy(column, 1)}
                        ><ChevronsLeftRight size={14} aria-hidden="true" /></button
                      >
                    </Tooltip>
                  {/if}
                </span>
              </div>
            {/each}
            <Button size="sm" variant="ghost" icon={RotateCcw} onclick={resetLayout}
              >Reset layout</Button
            >
          </div>
        {/if}
      </div>
    </div>
  </div>

  <div class="scroll" bind:this={frame} data-touring={tour.active} {@attach tour.attach}>
    <!--
      aria-rowcount is the server's total, not this page's length, so every row
      has to say which of that total it is. Without aria-rowindex a screen
      reader announces "row 3 of 1,284" for the third row of page nine, and the
      count it was given becomes noise. The header is row 1, so the data starts
      at offset + 2.
    -->
    <table
      role="grid"
      aria-label={label}
      aria-rowcount={total}
      style:width={columnWidths.table}
      onkeydown={onBodyKeydown}
    >
      <!--
        The rest of the roles are spelled out for the reason the row's and the
        cell's are: below the phone breakpoint `thead`, `tbody` and the heading
        row all stop being table boxes, and a browser drops an implicit role the
        moment that happens -- which would leave the grid with an
        `aria-rowcount` and nothing to count.
      -->
      <!-- svelte-ignore a11y_no_redundant_roles -->
      <thead role="rowgroup">
        <!-- svelte-ignore a11y_no_redundant_roles -->
        <tr role="row" aria-rowindex={1}>
          {#if selectable}
            <th role="columnheader" class="pick" scope="col" style:width={columnWidths.pick}>
              <Checkbox
                checked={allSelected}
                indeterminate={someSelected}
                ariaLabel="Select all {noun} on this page"
                onchange={toggleAll}
              />
            </th>
          {/if}
          {#if expanded}
            <th role="columnheader" class="expand" scope="col" style:width={columnWidths.expand}>
              <span class="sr-only">{expandHeader}</span>
            </th>
          {/if}
          {#each bodyColumns as column, index (column.id)}
            <!--
              `data-table-column` is what a drag in progress hit-tests against:
              the gesture asks the document what is under the pointer, and the
              answer has to name a column rather than whichever span of the
              heading the finger happened to land on.
            -->
            <th
              role="columnheader"
              scope="col"
              data-table-column={column.id}
              style:width={columnWidths.columns[index]}
              class:end={column.align === 'end'}
              class:sortable={column.sortable}
              class:dragging={draggedColumn === column.id}
              class:drop-target={dropColumn === column.id && draggedColumn !== column.id}
              aria-sort={sort === column.id
                ? shownOrder(column) === 'asc'
                  ? 'ascending'
                  : 'descending'
                : undefined}
            >
              <div class="heading">
                <!-- Neither this nor the resize edge is a Tab stop: two on every
                     heading put twenty presses before the first row. The Columns
                     menu does both jobs from the keyboard. -->
                <Tooltip bare text="Drag to reposition {column.header}">
                  <button
                    type="button"
                    class="move"
                    tabindex={-1}
                    aria-label="Reposition {column.header} column"
                    onkeydown={(event) => moveByKey(event, column)}
                    onpointerdown={(event) => beginMove(event, column)}
                  >
                    <GripVertical size={12} aria-hidden="true" />
                  </button>
                </Tooltip>
                <!--
                  A heading with help is a button with a dotted rule under it: the
                  bubble is the only place the help is, so something has to say
                  there is one, and a button is what the keyboard reaches. The
                  bubble's heading is the column's own name, because a narrow
                  column cuts that name to three letters and the help sentence
                  alone never says which column is being explained.
                -->
                {#if column.help}
                  <Tooltip bare title={column.header} text={column.help} placement="bottom">
                    {#if column.sortable}
                      <button
                        type="button"
                        class="sort help-term"
                        onclick={() => toggleSort(column)}
                      >
                        {@render headingLabel(column.header)}
                        <span class="arrow" aria-hidden="true">
                          {#if sort === column.id}{shownOrder(column) === 'asc' ? '↑' : '↓'}{/if}
                        </span>
                      </button>
                    {:else}
                      <button type="button" class="heading-label help-term">{column.header}</button>
                    {/if}
                  </Tooltip>
                {:else if column.sortable}
                  <button type="button" class="sort" onclick={() => toggleSort(column)}>
                    {@render headingLabel(column.header)}
                    <span class="arrow" aria-hidden="true">
                      {#if sort === column.id}{shownOrder(column) === 'asc' ? '↑' : '↓'}{/if}
                    </span>
                  </button>
                {:else}
                  {@render headingLabel(column.header)}
                {/if}
              </div>
              <Tooltip bare text="Drag to resize; double-click to restore the default width">
                <button
                  type="button"
                  class="resizer"
                  tabindex={-1}
                  aria-label="Resize {column.header} column"
                  onpointerdown={(event) => beginResize(event, column)}
                  onkeydown={(event) => resizeByKey(event, column)}
                  ondblclick={() => resetColumnWidth(column)}
                ></button>
              </Tooltip>
            </th>
          {/each}
        </tr>
      </thead>
      <!-- svelte-ignore a11y_no_redundant_roles -->
      <tbody
        role="rowgroup"
        bind:this={body}
        onpointermove={(event) => {
          if (event.pointerType === 'mouse' && onControls(event.target)) aimedAt = Date.now();
        }}
        onclickcapture={(event) => {
          if (onControls(event.target)) aimedAt = 0;
        }}
      >
        {#if !settled}
          {#each Array.from({ length: 8 }, (_, i) => i) as line (line)}
            <!-- svelte-ignore a11y_no_redundant_roles -->
            <tr role="row" class="skeleton-row" aria-rowindex={offset + line + 2}>
              {#if selectable}<td role="gridcell" class="pick"
                  ><Skeleton width="var(--z-control-box)" height="var(--z-control-box)" /></td
                >{/if}
              {#each visibleColumns as column (column.id)}
                <td role="gridcell"
                  ><Skeleton width={column.align === 'end' ? '3rem' : '70%'} height="0.9rem" /></td
                >
              {/each}
            </tr>
          {/each}
        {:else}
          {#each modelRows as row, index (row.id)}
            <!--
              `role` is spelled out on the row and every cell rather than left
              to the table's own display type. On a phone the rows become
              cards, which means `display` is no longer `table-row`, and a
              browser drops the implicit row and cell roles the moment that
              happens -- so the grid would keep its `role="grid"` and lose the
              rows inside it.
            -->
            <tr
              role="row"
              data-row={index}
              aria-rowindex={offset + index + 2}
              tabindex={index === tabStop ? 0 : -1}
              class:selected={isSelected(row.id)}
              class:clickable={Boolean(onopen || expanded)}
              aria-selected={selectable ? isSelected(row.id) : undefined}
              aria-expanded={expanded ? isOpen(row.id) : undefined}
              onclick={() => {
                focusedId = row.id;
                openRow(index);
              }}
              onfocus={() => (focusedId = row.id)}
            >
              {#if selectable}
                <!--
                  The row's own click opens the row, so the cell that holds the
                  selection checkbox has to stop the event reaching it. Without
                  this, ticking a row navigates away and selects nothing, which
                  makes bulk selection impossible with a mouse -- the keyboard
                  path is unaffected, which is exactly why it went unnoticed.
                  Every other cell that holds a control does the same.
                -->
                <td role="gridcell" class="pick" onclick={(event) => event.stopPropagation()}>
                  <Checkbox
                    checked={isSelected(row.id)}
                    ariaLabel="Select {rowName?.(row.original) || 'this row'}"
                    onchange={(on) => {
                      setSelected(row.id, on);
                      anchorId = row.id;
                      focusedId = row.id;
                    }}
                  />
                </td>
              {/if}
              {#if expanded}
                <td
                  role="gridcell"
                  class="expand"
                  data-label={expandHeader}
                  onclick={(event) => event.stopPropagation()}
                >
                  <button
                    type="button"
                    class="chevron"
                    aria-expanded={isOpen(row.id)}
                    aria-label="{isOpen(row.id) ? 'Hide' : 'Show'} {expandHeader.toLowerCase()}"
                    onclick={() => {
                      focusedId = row.id;
                      setOpen(row.id, !isOpen(row.id));
                    }}
                  >
                    <ChevronRight size={16} aria-hidden="true" />
                  </button>
                </td>
              {/if}
              {#each bodyColumns as column, at (column.id)}
                {@const plain = column.cell ? '' : (column.value?.(row.original) ?? '')}
                <!--
                  `data-label` is what the cell calls itself once the heading
                  row is gone and the row is a card, so a figure is never left
                  on a phone without the word that says what it is.
                -->
                <!--
                  `lead` and `acts` are for the phone's card: the first column
                  heads it and the row's actions close that line.
                -->
                <td
                  role="gridcell"
                  data-label={column.header}
                  class:end={column.align === 'end'}
                  class:lead={at === 0}
                  class:acts={column.id === 'actions'}
                >
                  {#if column.cell}
                    <!--
                      The tooltip is the plain renderer's, for the same reason: a
                      cell cut off at its column's edge has to keep the whole
                      value somewhere, and a column that draws itself still
                      knows what it is worth in words. It opens only on a cell
                      that is cut off.
                    -->
                    <Tooltip
                      bare
                      whenTruncated
                      text={column.wrap ? '' : column.value?.(row.original) || ''}
                    >
                      <div
                        class="cell-body"
                        class:loose={column.overflows}
                        class:wrap={column.wrap}
                      >
                        {@render column.cell(row.original)}
                      </div>
                    </Tooltip>
                  {:else}
                    <!--
                      One line and an ellipsis, with the whole value in a tooltip
                      when it is cut off. A column has a width, and a hyphenated
                      name with nothing stopping it wraps one segment per line --
                      which makes every row in the grid as tall as the longest
                      name in it.
                    -->
                    <Tooltip bare whenTruncated text={plain}>
                      <span class="plain">{plain}</span>
                    </Tooltip>
                  {/if}
                </td>
              {/each}
            </tr>
            {#if expanded && isOpen(row.id)}
              <!--
                Presentation rather than a row of the grid: the grid's row
                count is the server's total, and a row opened in place is not
                one of those. Its content is still reached by Tab, since the
                role only silences the row itself.
              -->
              <!-- svelte-ignore a11y_no_interactive_element_to_noninteractive_role -->
              <tr class="expansion" role="presentation">
                <!-- svelte-ignore a11y_no_interactive_element_to_noninteractive_role -->
                <td role="presentation" colspan={visibleColumns.length + (selectable ? 1 : 0) + 1}>
                  <div class="expansion-body">{@render expanded(row.original)}</div>
                </td>
              </tr>
            {/if}
          {/each}
        {/if}
      </tbody>
    </table>
  </div>

  {#if error}
    <ErrorState {error} onretry={() => router.setQuery({ offset: offset || null })} />
  {:else if isEmpty}
    <EmptyState title={emptyTitle} description={emptyDescription}>
      {#if emptyAction}{@render emptyAction()}{/if}
    </EmptyState>
  {/if}

  {#if touring}
    <div class="tour"><div class="tour-pill"><TourPager {tour} {noun} /></div></div>
  {/if}
  <Pagination {total} {limit} {offset} {noun} onpage={goTo} onlimit={setLimit} />
  <p class="sr-only" aria-live="polite">
    {loading && !quiet ? 'Loading' : announced}
  </p>
</div>

<style>
  .grid {
    display: flex;
    flex-direction: column;
    border: var(--z-border-width) solid var(--z-border);
    border-radius: var(--z-radius-xl);
    background: var(--z-surface);
    min-width: 0;
  }
  /* Inside a Panel the card is the frame; a second one would be a box in a box. */
  .grid.bare {
    border: 0;
    border-radius: 0;
    background: transparent;
  }
  .toolbar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: var(--z-space-3);
    padding: var(--z-space-2) var(--z-space-3);
    border-bottom: var(--z-border-width) solid var(--z-border);
    min-height: var(--z-space-10);
  }
  .toolbar-start {
    min-width: 0;
    flex: 1 1 auto;
  }
  .bulk {
    display: flex;
    align-items: center;
    /* Two actions and "Clear selection" are wider than a phone, and a bar that
       does not wrap makes the whole page scroll sideways. */
    flex-wrap: wrap;
    gap: var(--z-space-2);
  }

  .sorted-by {
    font-size: var(--z-text-xs);
    color: var(--z-text-muted);
    white-space: nowrap;
  }
  .bulk-count {
    font-size: var(--z-text-xs);
    font-weight: var(--z-weight-medium);
    color: var(--z-text-muted);
    font-variant-numeric: tabular-nums;
  }
  .tools {
    display: flex;
    align-items: center;
    justify-content: flex-end;
    gap: var(--z-space-1);
    margin-left: auto;
  }
  .chooser-wrap {
    position: relative;
  }
  .chooser {
    position: absolute;
    right: 0;
    top: calc(100% + var(--z-space-1));
    z-index: var(--z-layer-dropdown);
    display: flex;
    flex-direction: column;
    gap: var(--z-space-2);
    min-width: min(320px, calc(100vw - var(--z-space-10)));
    padding: var(--z-space-3);
    border: var(--z-border-width) solid var(--z-border);
    border-radius: var(--z-radius-md);
    background: var(--z-surface-raised);
    box-shadow: var(--z-shadow-md);
  }
  .chooser-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--z-space-3);
  }
  .chooser-row :global(label) {
    min-width: 0;
  }
  .chooser-move {
    display: inline-flex;
    flex: none;
    gap: var(--z-space-1);
  }
  .chooser-move button,
  .move,
  .resizer {
    border: 0;
    background: transparent;
    color: var(--z-text-muted);
  }
  .chooser-move button {
    width: var(--z-space-8);
    height: var(--z-space-8);
    border-radius: var(--z-radius-sm);
    cursor: pointer;
  }
  .chooser-move button :global(svg) {
    display: inline-block;
  }
  .chooser-move button[aria-disabled='true'] {
    cursor: not-allowed;
    opacity: 0.6;
  }
  .chooser-move button:not([aria-disabled='true']):hover,
  .move:hover {
    background: var(--z-surface-hover);
    color: var(--z-text);
  }
  .scroll {
    /*
      Down, never across. A grid that scrolls sideways hides the column an
      operator is looking for behind a gesture nobody makes on a page that has
      already scrolled once, and puts the row's name off the left edge as soon
      as they do -- so the table is made to fit instead, below, and the frame
      is told plainly that it has nothing to scroll horizontally.
    */
    overflow-x: hidden;
    overflow-y: auto;
    max-height: 70vh;
    /*
      Also the containing block for anything absolutely positioned inside it.
      Without this, a visually-hidden `.sr-only` span in a cell 500px along a
      1200px-wide table is positioned against the page instead, escapes this
      frame's clipping, and makes the whole document that wide -- so on a phone
      the page scrolls sideways and the browser zooms out to fit, which is a
      strange amount of damage for a one-pixel span nobody can see.
    */
    position: relative;
  }
  .grid.custom .scroll {
    overflow-x: auto;
  }
  /*
    In focus the frame is the page, less the bar, the card's head and the
    pagination: the rows scroll inside it and the heading row stays at its top.
    The 70vh cap is for a grid sharing the page with other things.
  */
  .grid.in-focus .scroll {
    flex: 1 1 auto;
    /* Room for a few rows however short the window: below this the card runs
       past the window and <main> scrolls under the bar, rather than the rows
       shrinking to nothing. */
    min-height: min(16rem, 40dvh);
    max-height: none;
  }
  /* Toured, the frame keeps the pager's room clear under its last row and
     lets what is below the page fade out: a row cut by a hard edge reads as a
     fault, and one that fades reads as more to come. The mask is alpha alone,
     so it is the same in either theme. */
  .grid.in-focus .scroll[data-touring='true'] {
    padding-bottom: var(--z-tour-pager);
    mask-image: linear-gradient(
      to bottom,
      black calc(100% - var(--z-tour-pager)),
      transparent calc(100% - var(--z-space-2))
    );
  }
  /* No height of its own, so the pagination stays where it was; the pill
     floats over the frame's faded foot and only it takes the pointer. */
  .tour {
    position: relative;
    height: 0;
  }
  .tour-pill {
    position: absolute;
    right: 0;
    bottom: var(--z-space-2);
    left: 0;
    display: flex;
    justify-content: center;
    pointer-events: none;
  }
  table {
    width: 100%;
    /*
      Fixed, so the frame decides the width and the columns divide it, rather
      than the longest repository name in the page deciding for everybody. Under
      the automatic layout a declared width is a floor and `width: 100%` is a
      floor as well, so a wide row made the table wider than its frame and the
      ellipsis on a truncating cell could never fire -- there was always more
      room to be had by growing. Here a declared width is what the column gets,
      what is left over is shared between the rest, and a cell too small for its
      content says so with an ellipsis and keeps the whole value in its title.
    */
    table-layout: fixed;
    border-collapse: separate;
    border-spacing: 0;
    font-size: var(--z-text-sm);
    font-variant-numeric: tabular-nums;
  }
  thead th {
    position: sticky;
    top: 0;
    z-index: var(--z-layer-sticky);
    padding: var(--z-space-2) var(--z-space-4);
    border-bottom: var(--z-border-width) solid var(--z-border);
    background: var(--z-surface-sunken);
    color: var(--z-text-muted);
    font-size: var(--z-text-xs);
    font-weight: var(--z-weight-medium);
    text-align: left;
    white-space: nowrap;
    /* The resize handle sits across the column edge, so the cell stays open
       and the heading inside it owns truncation. */
    overflow: visible;
  }
  .heading {
    display: flex;
    align-items: center;
    min-width: 0;
  }
  .heading-label {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .move {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex: none;
    width: var(--z-space-5);
    height: var(--z-space-6);
    margin-left: calc(-1 * var(--z-space-2));
    margin-right: var(--z-space-1);
    padding: 0;
    border-radius: var(--z-radius-sm);
    cursor: grab;
    /* The drag is the gesture, so the browser must not read it as a scroll of
       the frame the heading sits in and take the pointer away mid-column. */
    touch-action: none;
    /*
      Reordering is the least frequent of the three things a heading does, and
      a grip in front of every one of them took 20px of a 78px cell from the
      name. It arrives with the pointer or with the focus inside the heading.
    */
    opacity: 0;
    transition: opacity var(--z-motion-fast) var(--z-ease);
  }
  th:hover .move,
  th:focus-within .move,
  th.dragging .move {
    opacity: 1;
  }
  @media (prefers-reduced-motion: reduce) {
    .move {
      transition: none;
    }
  }
  .move:active {
    cursor: grabbing;
  }
  /* Under a mouse the grip lives in the cell's own padding, so the name starts
     where the values under it do. A finger's grip is too big for that. */
  @media (pointer: fine) {
    .move {
      position: absolute;
      left: var(--z-space-1);
      width: var(--z-space-3);
      margin: 0;
    }
  }
  .resizer {
    position: absolute;
    top: 0;
    right: calc(-1 * var(--z-space-1));
    z-index: 1;
    width: var(--z-space-3);
    height: 100%;
    padding: 0;
    cursor: col-resize;
    touch-action: none;
  }
  /*
    The handle straddles the boundary it drags, which puts half of the last
    column's outside the table. Absolutely positioned or not, it still counts
    towards the table's scrollWidth, so every grid reported itself four pixels
    wider than the frame it had just been divided to fit -- a sideways scroll
    on a table whose columns add up exactly. The last one is pulled back level
    with the edge instead; there is no boundary out there to straddle.
  */
  thead th:last-child .resizer {
    right: 0;
  }
  /*
    The line is drawn at rest, because a handle an operator has to discover by
    hovering is one they never find. It turns accent when the column or the
    handle is under the pointer, or when the keyboard has reached the handle.
  */
  .resizer::after {
    content: '';
    position: absolute;
    top: 25%;
    bottom: 25%;
    left: 50%;
    width: var(--z-border-width);
    background: var(--z-border-strong);
  }
  thead th:hover .resizer::after,
  .resizer:hover::after,
  .resizer:focus-visible::after {
    background: var(--z-accent);
  }
  thead th.drop-target {
    box-shadow: inset 0 0 0 var(--z-focus-width) var(--z-focus-colour);
  }
  /*
    Which column is in the air. The native drag protocol drew this for us --
    it greyed the source and followed the cursor with a ghost of it -- and
    once the gesture is ours the feedback is ours too, or a finger holding a
    column gets no sign that anything has been picked up.
  */
  thead th.dragging {
    opacity: 0.55;
  }
  /* The sort button is the heading, so it has to truncate where the heading does.
     The label is named rather than taken as the button's first child, because
     the bubble that carries its whole text sits between the two. */
  .sort .heading-label {
    overflow: hidden;
    text-overflow: ellipsis;
  }
  th.end,
  td.end {
    text-align: right;
  }
  th.end .heading {
    justify-content: flex-end;
  }
  /* The room kept for the arrow falls on the inside, off the values' edge. */
  th.end .sort {
    flex-direction: row-reverse;
  }
  th.pick,
  td.pick {
    /* The width is a share of the frame like every other column's, set inline. */
    padding-left: var(--z-space-3);
    padding-right: 0;
  }
  th.expand,
  td.expand {
    padding-left: var(--z-space-2);
    padding-right: 0;
  }
  .chevron {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: var(--z-space-6);
    height: var(--z-space-6);
    border: 0;
    padding: 0;
    border-radius: var(--z-radius-sm);
    background: none;
    color: var(--z-text-muted);
    cursor: pointer;
  }
  .chevron:hover {
    background: var(--z-surface-hover);
    color: var(--z-text);
  }
  .chevron :global(svg) {
    transition: transform var(--z-motion-fast) var(--z-ease);
  }
  .chevron[aria-expanded='true'] :global(svg) {
    transform: rotate(90deg);
  }
  /*
    The opened row is the row above it, continued: sunken so it reads as
    inside rather than beside, and left alone by the hover tint, because it is
    not a row anybody opens.
  */
  tbody tr.expansion td,
  tbody tr.expansion:hover td {
    padding: 0;
    background: var(--z-surface-sunken);
  }
  .expansion-body {
    padding: var(--z-space-3) var(--z-space-4) var(--z-space-4);
  }
  .sort {
    display: inline-flex;
    align-items: center;
    gap: var(--z-space-1);
    border: 0;
    padding: 0;
    background: transparent;
    color: inherit;
    font: inherit;
    text-transform: inherit;
    letter-spacing: inherit;
    cursor: pointer;
    min-width: 0;
  }
  /* A heading that sorts and also carries help says the help is there; the dotted
     rule is global, but this component's own cursor would beat it. */
  .sort.help-term {
    cursor: help;
  }
  .sort:hover {
    color: var(--z-text);
  }
  .arrow {
    display: inline-block;
    min-width: var(--z-space-2);
  }
  tbody td {
    padding: var(--z-space-3) var(--z-space-4);
    border-bottom: var(--z-border-width) solid var(--z-border);
    color: var(--z-text);
    vertical-align: middle;
  }
  /*
    Content is cut off inside the cell rather than by it. The cell itself has
    to stay unclipped -- a menu or a popover opened from a row is anchored in
    one, and a cell that clipped its own overflow would cut it off at the row's
    edge -- so the clipping happens one level in, where a column that opens
    something can say it wants none.

    A row is one line high whatever is in it. A runner name is hyphenated, and
    a cell narrow enough to wrap it puts one segment per line, which makes
    every row in the table as tall as the longest name in it -- the same
    failure the default renderer has always guarded against.
  */
  .cell-body {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    /*
      The clip is pushed a ring's width outwards and pulled straight back, so
      the box that cuts content off is wider than the box that lays it out. A
      link sits flush against its cell's leading edge, and the global ring is
      drawn `--z-focus-offset` clear of it: without this the clip started at
      the link's own edge and a keyboard user saw three sides of a rectangle.
      Padding and margin cancel, so nothing moves and the ellipsis still
      lands where the column ends.
    */
    --z-cell-ring: calc(var(--z-focus-offset) + var(--z-focus-width));
    margin: calc(-1 * var(--z-cell-ring));
    padding: var(--z-cell-ring);
  }
  .cell-body.wrap {
    white-space: normal;
    overflow-wrap: anywhere;
  }
  .cell-body.loose {
    overflow: visible;
  }
  .plain {
    display: block;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  tbody tr:last-child td {
    border-bottom: 0;
  }
  tbody tr.clickable {
    cursor: pointer;
  }
  tbody tr:hover td {
    background: var(--z-surface-hover);
  }
  tbody tr.selected td {
    background: var(--z-accent-subtle);
  }
  tbody tr:focus-visible {
    outline: var(--z-focus-width) solid var(--z-focus-colour);
    outline-offset: calc(-1 * var(--z-focus-offset));
  }
  .skeleton-row td {
    padding: var(--z-space-3) var(--z-space-4);
  }

  /*
    Read by a finger. Both controls are laid out for a mouse: a 12px edge to
    pull and a 20px grip are fine for a cursor that lands where it is pointed,
    and are most of a fingertip's width apart from each other. Under a coarse
    pointer the heading takes the touch height the rest of the product uses and
    both controls grow into it. The handle's line is drawn at rest on every
    pointer, so there is nothing for a finger to be missing.
  */
  @media (pointer: coarse) {
    .heading {
      min-height: var(--z-control-touch);
    }
    .move {
      width: var(--z-space-6);
      height: var(--z-control-touch);
    }
    .resizer {
      right: calc(-1 * var(--z-space-3));
      width: var(--z-space-6);
    }
  }

  /*
    On a phone a dozen columns in 360 pixels is not a table, whatever is done
    to it: every repository is "acme/pl..." and indistinguishable from the next,
    and the figure reached by scrolling belongs to a row that can no longer be
    named. So each row becomes a card and each cell carries its own heading,
    which is what the usage report and the Hosts page already do with the same
    problem. Nothing is dropped and nothing is truncated -- the grid reads down
    instead of across.

    A card that gave every value a line of its own, the tick and the actions
    included, was four hundred pixels of a six hundred pixel screen for one
    runner. So a card opens on one line: the tick, the first column with no
    heading (a status or a name says what it is) and the row's actions. Names
    keep a line each, and the short figures a table sets to the right stand two
    to a line.
  */
  @media (max-width: 768px) {
    .chooser-move button {
      width: var(--z-control-touch);
      height: var(--z-control-touch);
    }
    .grid:not(.rows) table {
      display: block;
      table-layout: auto;
    }
    /*
      The headings have moved onto the cells, so most of the row of them is
      noise -- but not all of it. What is left is the two things a heading row
      does that a card cannot: the tick that selects every row on the page, and
      the sort, which is the whole of "which of these is slowest?" and the one
      question a phone is as good at asking as a desktop. They become a strip of
      small controls above the cards.

      The rest are taken out of the layout rather than out of the document: a
      screen reader still needs a column header to associate a cell with, and
      removing them outright would leave the grid with rows and no columns.
    */
    /* Cards flow and the page scrolls them. In a window of their own two of them
       showed at a time, with a page to scroll above it and another below. */
    .grid:not(.rows) .scroll {
      max-height: none;
    }
    .grid:not(.rows) thead {
      display: block;
    }
    /* One line that scrolls sideways, as the chips over it are: a sort cut at the
       edge says there is more, and a second line is a card off the first screen. */
    .grid:not(.rows) thead tr {
      position: relative;
      display: flex;
      align-items: center;
      gap: var(--z-space-2);
      padding: 0 var(--z-space-3);
      overflow-x: auto;
      scrollbar-width: none;
    }
    .grid:not(.rows) thead tr::-webkit-scrollbar {
      display: none;
    }
    .grid:not(.rows) thead th {
      position: absolute;
      width: var(--z-nudge-1);
      height: var(--z-nudge-1);
      padding: 0;
      border: 0;
      overflow: hidden;
      clip-path: inset(50%);
    }
    .grid:not(.rows) thead th .move,
    .grid:not(.rows) thead th .resizer {
      display: none;
    }
    .grid:not(.rows) thead th.pick,
    .grid:not(.rows) thead th.sortable {
      position: static;
      display: flex;
      flex: none;
      align-items: center;
      width: auto;
      height: auto;
      padding: var(--z-space-2) 0;
      overflow: visible;
      background: none;
      clip-path: none;
    }
    /* Each sort reads as the small control it now is, rather than as the
       heading of a column that is no longer beside it. */
    .grid:not(.rows) thead th.sortable .sort {
      flex-direction: row;
      height: var(--z-control-touch);
      padding: 0 var(--z-space-3);
      border: var(--z-border-width) solid var(--z-border);
      border-radius: var(--z-radius-sm);
      background: var(--z-surface-sunken);
    }
    .grid:not(.rows) thead th[aria-sort] .sort {
      border-color: var(--z-accent-border);
      background: var(--z-accent-subtle);
      color: var(--z-accent);
    }
    .grid:not(.rows) tbody {
      display: flex;
      flex-direction: column;
      gap: var(--z-space-2);
      padding: var(--z-space-3);
      border-top: var(--z-border-width) solid var(--z-border);
    }
    .grid:not(.rows) tbody tr {
      display: flex;
      flex-wrap: wrap;
      align-items: baseline;
      column-gap: var(--z-space-4);
      padding-block: var(--z-space-1);
      border: var(--z-border-width) solid var(--z-border);
      border-radius: var(--z-radius-md);
      background: var(--z-surface);
    }
    .grid:not(.rows) tbody tr.selected {
      border-color: var(--z-accent-border);
      background: var(--z-accent-subtle);
    }
    /* The hover and selection tints belong to the card now, not to its cells. */
    .grid:not(.rows) tbody tr:hover td,
    .grid:not(.rows) tbody tr.selected td {
      background: none;
    }
    .grid:not(.rows) tbody tr:last-child td {
      border-bottom: 0;
    }
    .grid:not(.rows) tbody td {
      display: flex;
      flex: 0 0 100%;
      box-sizing: border-box;
      align-items: baseline;
      justify-content: space-between;
      gap: var(--z-space-4);
      min-width: 0;
      padding: var(--z-space-1) var(--z-space-3);
      border: 0;
      overflow: visible;
      text-align: right;
    }
    /* Two short figures to a line; a third starts the next, and one alone has the
       line. A figure longer than its half ("15m 10s so far") takes a line rather
       than run off the card. */
    .grid:not(.rows) tbody td.end {
      flex: 1 1 40%;
      min-width: fit-content;
    }
    .grid:not(.rows) td.end {
      text-align: right;
    }
    .grid:not(.rows) tbody td::before {
      content: attr(data-label);
      flex: none;
      color: var(--z-text-muted);
      font-size: var(--z-text-xs);
      font-weight: var(--z-weight-medium);
      text-align: left;
    }
    /*
      The card's first line: the tick, the chevron where a row opens, the first
      column, then the actions. They are ordered here and not in the document,
      where the actions are still the last thing in the row. The tick and the
      menu are named by their own labels, so neither needs a word beside it.
    */
    .grid:not(.rows) tbody td.pick,
    .grid:not(.rows) tbody td.expand,
    .grid:not(.rows) tbody td.lead,
    .grid:not(.rows) tbody td.acts {
      align-self: center;
    }
    .grid:not(.rows) tbody td.pick {
      order: -4;
      flex: none;
      width: auto;
      padding-inline-end: 0;
    }
    .grid:not(.rows) tbody td.expand {
      order: -3;
      flex: none;
      justify-content: flex-start;
      width: auto;
      gap: 0;
      padding-inline-end: 0;
    }
    .grid:not(.rows) .chevron {
      width: var(--z-control-touch);
      height: var(--z-control-touch);
    }
    .grid:not(.rows) tbody td.lead {
      order: -2;
      flex: 1 1 8rem;
      justify-content: flex-start;
      font-weight: var(--z-weight-medium);
      text-align: left;
    }
    .grid:not(.rows) tbody td.acts {
      order: -1;
      flex: none;
      /* A row of four does not leave the status room for its word, so it goes under. */
      margin-inline-start: auto;
      padding-inline-start: 0;
    }
    .grid:not(.rows) tbody td.pick::before,
    .grid:not(.rows) tbody td.lead::before,
    .grid:not(.rows) tbody td.acts::before {
      content: none;
    }
    /* The card it opened, continued: joined to the card above rather than a card of its own. */
    .grid:not(.rows) tbody tr.expansion {
      display: block;
      margin-top: calc(-1 * var(--z-space-2));
      padding-block: 0;
      border-top: 0;
      border-top-left-radius: 0;
      border-top-right-radius: 0;
    }
    .grid:not(.rows) tbody tr.expansion td {
      /* Match the hover rule so nested controls do not move mid-click. */
      padding: 0;
      display: block;
      text-align: left;
    }
    .grid:not(.rows) tbody tr.expansion td::before {
      content: none;
    }
    /*
      A value has the width of a card now, so it wraps rather than truncating:
      a name cut short is the thing this layout exists to stop. Both renderers,
      because a cell drawn by a snippet is no less a value than a plain one --
      leaving `.cell-body` clipped here would have kept every badge, label and
      link on one cut-off line while the plain cells beside them wrapped.
    */
    .grid:not(.rows) .plain,
    .grid:not(.rows) .cell-body {
      overflow: visible;
      white-space: normal;
      overflow-wrap: anywhere;
      /*
        Shrinkable, or the value does not wrap at all: these are flex items of
        the card's row, and a flex item refuses to go below the width its
        content wants unless told it may. While the cell clipped, that width
        was nothing and the question never arose; now that it wraps, a runner
        name would otherwise push the whole card wider than the screen.
      */
      min-width: 0;
    }

    /*
      The other phone layout: the table, kept. The columns take the widths they
      declare and the frame scrolls to the ones past the edge -- which the rest
      of this product refuses to do, and does here because it is what the
      operator asked for by pressing Rows. The scrolling is the frame's alone:
      it clips, so the page behind it is the width of the window either way.
    */
    .grid.rows .scroll {
      overflow-x: auto;
      /*
        A size container, so the run detail below can be given the frame's
        own width in `cqw` rather than the window's: `100vw` overshoots by
        whatever margin sits outside this frame, and that sliver is exactly
        the one a `left: 0` sticky element can never scroll to.
      */
      container-type: inline-size;
    }
    /*
      A run's own detail is not one more column of that scrolling table: its
      `<td>` still spans every column laid end to end, so without this a
      job's label sits at that row's left edge and its value at its right --
      sometimes a thousand pixels apart on a screen that shows three hundred
      at a time, each visible only once the operator has scrolled to it and
      lost the other. Pinned to the frame instead, at the frame's own width,
      so the two stay together wherever the table underneath is scrolled to.
    */
    .grid.rows tbody tr.expansion td {
      position: sticky;
      left: 0;
    }
    .grid.rows tbody tr.expansion .expansion-body {
      width: 100cqw;
    }
    /*
      Three controls where there were one or two, and a phone has no room for
      them side by side once rows are selected. They wrap instead of pushing
      the Columns button off the edge.
    */
    .toolbar,
    .tools {
      flex-wrap: wrap;
    }
    /* The layout choice and both buttons fill a phone's line already. */
    .sorted-by {
      order: 1;
      flex-basis: 100%;
      text-align: right;
    }
    /*
      A phone in focus: the card's search, menus and chips take most of a
      screen, so a frame that scrolled by itself would be a slot a few cards
      tall. The rows flow instead and the page scrolls them, under the bar.
    */
    .grid.in-focus .scroll {
      flex: none;
      min-height: 0;
      overflow-y: visible;
    }
  }
  /*
    A card on an upright tablet is twice a phone's width. The value stands
    beside its name there: at the far edge, the eye loses the line between them.
  */
  @media (min-width: 600px) and (max-width: 768px) {
    .grid:not(.rows) tbody tr[data-row] td:not(.lead, .acts, .pick, .expand) {
      justify-content: flex-start;
      text-align: left;
    }
    .grid:not(.rows) tbody tr[data-row] td:not(.lead, .acts, .pick, .expand)::before {
      flex: 0 0 8rem;
    }
  }
</style>
