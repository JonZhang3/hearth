import { create } from 'zustand';
import { cssFont, rasterizeElement } from './sidebar-dissolve';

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

export type SidebarFxSlot = 'hold' | 'collapse';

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
  slots: ReadonlyMap<string, SidebarFxSlot>;
  mounted: number;
}

export const useSidebarFx = create<SidebarFxState>(() => ({
  leaving: new Set(),
  ghosts: [],
  binPulses: 0,
  layoutAnimating: false,
  slots: new Map(),
  mounted: 0,
}));

export const SIDEBAR_AGENT_ROW_ATTRIBUTE = 'data-sidebar-agent-row';
export const SIDEBAR_AGENT_VISUAL_ATTRIBUTE = 'data-sidebar-agent-visual';
/** Marks trailing row metadata that a flying capsule drops to keep the title readable. */
export const SIDEBAR_AGENT_META_ATTRIBUTE = 'data-sidebar-agent-meta';

/** Keeps a removed key hidden until its navigation update has unmounted the real row. */
const LEAVING_RELEASE_DELAY = 1600;
const LAYOUT_SETTLE_DELAY = 700;
/** Matches the reserved-slot height transition in SidebarVirtualList. */
export const SLOT_COLLAPSE_DURATION = 260;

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

function setSlot(key: string, slot: SidebarFxSlot | undefined): void {
  useSidebarFx.setState((state) => {
    if (state.slots.get(key) === slot) return state;
    const next = new Map(state.slots);
    if (slot) next.set(key, slot);
    else next.delete(key);
    return { slots: next };
  });
}

/** Starts closing a removed row's reserved slot once its dissolve has cleared the row. */
export function collapseSidebarFxSlot(key: string): void {
  if (!useSidebarFx.getState().slots.has(key)) return;
  setSlot(key, 'collapse');
  setTimeout(() => {
    if (useSidebarFx.getState().slots.get(key) === 'collapse') setSlot(key, undefined);
  }, SLOT_COLLAPSE_DURATION + 40);
}

function startLayoutAnimation(): void {
  clearTimeout(layoutTimer);
  if (!useSidebarFx.getState().layoutAnimating) useSidebarFx.setState({ layoutAnimating: true });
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
  useSidebarFx.setState((state) => ({
    ghosts: state.ghosts.filter((entry) => entry.id !== ghost.id),
  }));
  if (restore) {
    setSlot(ghost.key, undefined);
    setLeaving(ghost.key, false);
  } else {
    collapseSidebarFxSlot(ghost.key);
    setTimeout(() => {
      // A newer departure of the same row owns visibility from here on.
      if (!useSidebarFx.getState().ghosts.some((entry) => entry.key === ghost.key))
        setLeaving(ghost.key, false);
    }, LEAVING_RELEASE_DELAY);
  }
  scheduleLayoutSettle();
}

/** Returns the Sidebar viewport when it is on screen, otherwise undefined. */
export function visibleSidebarElement(): HTMLElement | undefined {
  const sidebar = document.querySelector<HTMLElement>(
    '.workspace-sidebar-container [data-sidebar="sidebar"]',
  );
  if (!sidebar) return undefined;
  const rect = sidebar.getBoundingClientRect();
  if (rect.width < 40 || rect.right <= 0 || rect.left >= window.innerWidth) return undefined;
  return sidebar;
}

function findVisibleRow(sidebar: HTMLElement, key: string): HTMLElement | undefined {
  const row = sidebar.querySelector<HTMLElement>(
    `[${SIDEBAR_AGENT_ROW_ATTRIBUTE}="${CSS.escape(key)}"] [${SIDEBAR_AGENT_VISUAL_ATTRIBUTE}]`,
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
    element.removeAttribute(SIDEBAR_AGENT_VISUAL_ATTRIBUTE);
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
  const sidebar = useSidebarFx.getState().mounted > 0 ? visibleSidebarElement() : undefined;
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
    raster: kind === 'remove' ? rasterizeElement(row, window.devicePixelRatio || 1) : undefined,
    outcome: new Promise<boolean>((resolve) => {
      settle = resolve;
    }),
  };
  startLayoutAnimation();
  setLeaving(input.key, true);
  if (kind === 'remove') setSlot(input.key, 'hold');
  useSidebarFx.setState((state) => ({ ghosts: [...state.ghosts, ghost] }));
  try {
    await run();
    settle(true);
  } catch (error) {
    settle(false);
    throw error;
  }
}
