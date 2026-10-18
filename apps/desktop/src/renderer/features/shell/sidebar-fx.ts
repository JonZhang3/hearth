import type { WorkspaceAgentSummary } from '@hearth/contracts';
import { create } from 'zustand';
import { useAgentNavigation } from '../../store/agent-navigation';
import { workspaceAgentSummaryKey } from '../../store/app-store';
import { cssFont, rasterizeElement } from './sidebar-dissolve';
import { RESERVED_SLOT_COLLAPSE_MS, type ReservedSlot } from './sidebar-virtual-list';

/** Visual departure effects for Sidebar Agent rows; actions still run exactly once through `run`. */
export type SidebarFxKind = 'archive' | 'remove';

export interface SidebarFxGhost {
  id: number;
  kind: SidebarFxKind;
  key: string;
  title: string;
  /** Viewport rectangle captured before the real row was hidden. */
  rect: { left: number; top: number; width: number; height: number };
  /** Static copy of the row visual; it never receives events or React state. */
  node: HTMLElement;
  typography: { color: string; font: string; lineHeight: string };
  /** Resolves a row snapshot for particle sampling; only present for removals. */
  raster?: Promise<HTMLCanvasElement>;
  /** Settles `true` when the action succeeded. */
  outcome: Promise<boolean>;
}

interface SidebarFxState {
  /** Rows whose real element stays laid out but invisible while a ghost represents it. */
  leaving: ReadonlySet<string>;
  ghosts: readonly SidebarFxGhost[];
  /** Ghostless archive acknowledgements, for example from keyboard shortcuts. */
  binPulses: number;
  /** Lets virtual rows ease into the gap left by departing rows. */
  layoutAnimating: boolean;
  /**
   * Removed rows whose slot stays reserved after navigation drops them, so neighbours do not
   * slide under the dissolve; `collapse` eases the reserved slot closed.
   */
  slots: ReadonlyMap<string, ReservedSlot>;
  /** Sidebar element registered by the mounted FX layer; effects are skipped without one. */
  sidebar: HTMLElement | null;
}

export const useSidebarFx = create<SidebarFxState>(() => ({
  leaving: new Set(),
  ghosts: [],
  binPulses: 0,
  layoutAnimating: false,
  slots: new Map(),
  sidebar: null,
}));

/** Carries the Agent key on the expanded row visual that departure effects copy and hide. */
export const SIDEBAR_AGENT_VISUAL_ATTRIBUTE = 'data-sidebar-agent-visual';
/** Marks trailing row metadata that a flying capsule drops to keep the title readable. */
export const SIDEBAR_AGENT_META_ATTRIBUTE = 'data-sidebar-agent-meta';

const LAYOUT_SETTLE_DELAY = 700;
/** Upper bound for waiting on navigation, e.g. when an archived Chat stays listed as active. */
const ROW_GONE_TIMEOUT = 5000;

let nextGhostId = 1;
let layoutTimer: ReturnType<typeof setTimeout> | undefined;

function setLeaving(key: string, leaving: boolean): void {
  useSidebarFx.setState((state) => {
    if (state.leaving.has(key) === leaving) return state;
    const next = new Set(state.leaving);
    if (leaving) next.add(key);
    else next.delete(key);
    return { leaving: next };
  });
}

function setSlot(key: string, slot: ReservedSlot | undefined): void {
  useSidebarFx.setState((state) => {
    if (state.slots.get(key) === slot) return state;
    const next = new Map(state.slots);
    if (slot) next.set(key, slot);
    else next.delete(key);
    return { slots: next };
  });
}

function navigationListsRow(key: string): boolean {
  return Object.values(useAgentNavigation.getState().workspaces).some((workspace) =>
    [...workspace.active, ...workspace.items].some(
      (summary) => workspaceAgentSummaryKey(summary) === key,
    ),
  );
}

/** Resolves once Agent navigation no longer lists the row, so its real element has unmounted. */
function whenRowGone(key: string): Promise<void> {
  if (!navigationListsRow(key)) return Promise.resolve();
  return new Promise((resolve) => {
    const finish = () => {
      clearTimeout(timer);
      unsubscribe();
      resolve();
    };
    const timer = setTimeout(finish, ROW_GONE_TIMEOUT);
    const unsubscribe = useAgentNavigation.subscribe(() => {
      if (!navigationListsRow(key)) finish();
    });
  });
}

/**
 * Closes a removed row's reserved slot once navigation has dropped the row; until then the
 * hidden row itself still holds the space.
 */
export function collapseSidebarFxSlot(key: string): void {
  void whenRowGone(key).then(() => {
    if (useSidebarFx.getState().slots.get(key) !== 'hold') return;
    setSlot(key, 'collapse');
    setTimeout(() => {
      if (useSidebarFx.getState().slots.get(key) === 'collapse') setSlot(key, undefined);
    }, RESERVED_SLOT_COLLAPSE_MS + 40);
  });
}

function scheduleLayoutSettle(): void {
  clearTimeout(layoutTimer);
  layoutTimer = setTimeout(() => {
    if (useSidebarFx.getState().ghosts.length === 0)
      useSidebarFx.setState({ layoutAnimating: false });
  }, LAYOUT_SETTLE_DELAY);
}

/** Called by the FX layer when a ghost has finished; `restore` reveals a row whose action failed. */
export function finishSidebarFxGhost(ghost: SidebarFxGhost, restore: boolean): void {
  const { id, key } = ghost;
  useSidebarFx.setState((state) => ({ ghosts: state.ghosts.filter((entry) => entry.id !== id) }));
  if (restore) {
    setSlot(key, undefined);
    setLeaving(key, false);
  } else {
    collapseSidebarFxSlot(key);
    void whenRowGone(key).then(() => {
      // A newer departure of the same row owns visibility from here on.
      if (!useSidebarFx.getState().ghosts.some((entry) => entry.key === key))
        setLeaving(key, false);
    });
  }
  scheduleLayoutSettle();
}

/** Registers the Sidebar the FX layer is mounted in; pass `null` on unmount. */
export function registerSidebarFxRoot(sidebar: HTMLElement | null): void {
  useSidebarFx.setState({ sidebar });
}

/** Returns the Sidebar viewport when it is on screen, otherwise undefined. */
export function visibleSidebarElement(): HTMLElement | undefined {
  const { sidebar } = useSidebarFx.getState();
  if (!sidebar) return undefined;
  const rect = sidebar.getBoundingClientRect();
  if (rect.width < 40 || rect.right <= 0 || rect.left >= window.innerWidth) return undefined;
  return sidebar;
}

function findVisibleRow(sidebar: HTMLElement, key: string): HTMLElement | undefined {
  const row = sidebar.querySelector<HTMLElement>(
    `[${SIDEBAR_AGENT_VISUAL_ATTRIBUTE}="${CSS.escape(key)}"]`,
  );
  if (!row) return undefined;
  const rect = row.getBoundingClientRect();
  const viewport = (
    sidebar.querySelector<HTMLElement>('[data-slot="sidebar-content"]') ?? sidebar
  ).getBoundingClientRect();
  const visible =
    rect.height > 0 && rect.bottom > viewport.top + 4 && rect.top < viewport.bottom - 4;
  return visible ? row : undefined;
}

/** Copies a row visual without identifiers, focus targets or accessibility duplicates. */
function cloneRowVisual(row: HTMLElement): HTMLElement {
  const copy = row.cloneNode(true) as HTMLElement;
  for (const element of [copy, ...copy.querySelectorAll<HTMLElement>('*')]) {
    element.removeAttribute('id');
    element.removeAttribute('tabindex');
    if (element instanceof HTMLButtonElement) element.tabIndex = -1;
  }
  copy.style.width = '100%';
  copy.style.height = '100%';
  return copy;
}

/**
 * Runs one Sidebar Agent action while a departure effect plays.
 * The action result is rethrown so callers keep their existing error reporting.
 */
export async function runSidebarAgentEffect(
  kind: SidebarFxKind,
  input: { key: string; title: string },
  run: () => Promise<void>,
): Promise<void> {
  const sidebar = visibleSidebarElement();
  const row = sidebar ? findVisibleRow(sidebar, input.key) : undefined;
  if (!row) {
    if (kind === 'archive' && sidebar) {
      const result = run();
      result.then(
        () => useSidebarFx.setState((state) => ({ binPulses: state.binPulses + 1 })),
        () => undefined,
      );
      return result;
    }
    return run();
  }
  const bounds = row.getBoundingClientRect();
  const computed = getComputedStyle(row);
  let settle!: (value: boolean) => void;
  const ghost: SidebarFxGhost = {
    id: nextGhostId++,
    kind,
    key: input.key,
    title: input.title,
    rect: { left: bounds.left, top: bounds.top, width: bounds.width, height: bounds.height },
    node: cloneRowVisual(row),
    typography: {
      color: computed.color,
      font: cssFont(computed),
      lineHeight: computed.lineHeight,
    },
    // Reduced motion fades the copy instead of dissolving it, so the snapshot would be wasted.
    raster:
      kind === 'remove' && !matchMedia('(prefers-reduced-motion: reduce)').matches
        ? rasterizeElement(row, window.devicePixelRatio || 1)
        : undefined,
    outcome: new Promise<boolean>((resolve) => {
      settle = resolve;
    }),
  };
  clearTimeout(layoutTimer);
  useSidebarFx.setState((state) => {
    const slots = new Map(state.slots);
    if (kind === 'remove') slots.set(input.key, 'hold');
    return {
      layoutAnimating: true,
      leaving: new Set(state.leaving).add(input.key),
      slots,
      ghosts: [...state.ghosts, ghost],
    };
  });
  try {
    await run();
    settle(true);
  } catch (error) {
    settle(false);
    throw error;
  }
}

/** Plays the departure effect for Chat archive and removal; other actions run unchanged. */
export function runAgentDeparture(
  summary: WorkspaceAgentSummary,
  action: string,
  run: () => Promise<void>,
): Promise<void> {
  if (summary.kind !== 'chat' || (action !== 'archive' && action !== 'remove')) return run();
  return runSidebarAgentEffect(
    action,
    { key: workspaceAgentSummaryKey(summary), title: summary.title },
    run,
  );
}
