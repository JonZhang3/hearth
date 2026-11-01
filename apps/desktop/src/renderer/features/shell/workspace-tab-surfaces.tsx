import type { WorkspaceSession } from '@hearth/contracts';
import { memo, useLayoutEffect, useRef, type ReactNode, type RefObject } from 'react';

export interface WorkspaceSurfaceGeometry {
  height: number;
  left: number;
  top: number;
  width: number;
}

export interface WorkspaceSurfacePlacement {
  geometry: WorkspaceSurfaceGeometry;
  tabId: string;
}

/** Defines the stable stacking order shared by retained surfaces and Workspace interactions. */
export const WORKSPACE_SURFACE_LAYERS = Object.freeze({
  retained: 10,
  resizeHandle: 30,
  floatingSurface: 40,
  floatingChrome: 41,
  dropPreview: 10_001,
  dragOverlay: 10_002,
});

interface WorkspaceSurfacePlaneProps {
  hidden?: boolean;
  anchorRevision: string;
  floatingTabId?: string;
  floatingClosing?: boolean;
  children?: ReactNode;
  layoutRootRef: RefObject<HTMLDivElement | null>;
  tabIds: readonly string[];
}

/** Returns every content Tab whose surface is currently visible in the split layout or Sidebar. */
export function visibleWorkspaceTabIds(
  session: WorkspaceSession | undefined,
  enabled: boolean,
  hiddenTabIds?: ReadonlySet<string>,
): string[] {
  if (!session || !enabled) return [];
  const visible = session.tabGroups.flatMap((group) =>
    group.activeTabId && !hiddenTabIds?.has(group.activeTabId) ? [group.activeTabId] : [],
  );
  if (
    session.sidebar.visible &&
    session.sidebar.activeTabId &&
    !hiddenTabIds?.has(session.sidebar.activeTabId)
  )
    visible.push(session.sidebar.activeTabId);
  return visible;
}

/** Normalizes sub-pixel measurements so insignificant layout jitter does not cause DOM writes. */
export function normalizeWorkspaceSurfaceGeometry(
  geometry: WorkspaceSurfaceGeometry,
): WorkspaceSurfaceGeometry {
  const normalize = (value: number): number => Math.round(value * 100) / 100;
  return {
    height: normalize(geometry.height),
    left: normalize(geometry.left),
    top: normalize(geometry.top),
    width: normalize(geometry.width),
  };
}

/** Converts one viewport anchor rectangle into coordinates local to the Workspace layout root. */
export function resolveWorkspaceSurfaceGeometry(
  rootRect: WorkspaceSurfaceGeometry,
  anchorRect: WorkspaceSurfaceGeometry,
): WorkspaceSurfaceGeometry {
  return normalizeWorkspaceSurfaceGeometry({
    height: anchorRect.height,
    left: anchorRect.left - rootRect.left,
    top: anchorRect.top - rootRect.top,
    width: anchorRect.width,
  });
}

/** Compares cached placement values without allocating React state. */
export function workspaceSurfaceGeometryEqual(
  left: WorkspaceSurfaceGeometry | undefined,
  right: WorkspaceSurfaceGeometry,
): boolean {
  return Boolean(
    left &&
    left.height === right.height &&
    left.left === right.left &&
    left.top === right.top &&
    left.width === right.width,
  );
}

/** Selects only placements that require a DOM style update. */
export function selectWorkspaceSurfaceUpdates(
  cached: ReadonlyMap<string, WorkspaceSurfaceGeometry>,
  placements: readonly WorkspaceSurfacePlacement[],
): WorkspaceSurfacePlacement[] {
  return placements.filter(
    ({ geometry, tabId }) => !workspaceSurfaceGeometryEqual(cached.get(tabId), geometry),
  );
}

/** Owns retained surface stacking and placement without scheduling Workspace React renders. */
function WorkspaceSurfacePlaneComponent({
  hidden = false,
  anchorRevision,
  floatingTabId,
  floatingClosing,
  children,
  layoutRootRef,
  tabIds,
}: WorkspaceSurfacePlaneProps) {
  const planeRef = useRef<HTMLDivElement>(null);
  const identity = tabIds.join('\u0001');

  useLayoutEffect(() => {
    const plane = planeRef.current;
    // Child layout effects run before the parent's host ref is attached on
    // first mount. The committed DOM already identifies the owning root.
    const root =
      layoutRootRef.current ??
      plane?.closest<HTMLElement>(
        '[data-workspace-surface-root], [data-workspace-tab-layout-root]',
      );
    if (!root || !plane || tabIds.length === 0) return;

    const cached = new Map<string, WorkspaceSurfaceGeometry>();
    const cachedSurfaces = new Map<string, HTMLElement>();
    const observedAnchors = new Set<HTMLElement>();
    const anchorMutationObservers = new Map<HTMLElement, MutationObserver>();
    let frame: number | undefined;

    /** Resolves the current DOM nodes because retained surfaces may mount after the plane effect. */
    const collectEntries = () =>
      tabIds.flatMap((tabId) => {
        const escapedId = CSS.escape(tabId);
        const anchor =
          root.querySelector<HTMLElement>(
            `[data-workspace-browser-floating-anchor="${escapedId}"]`,
          ) ??
          [...root.querySelectorAll<HTMLElement>(`[data-workspace-tab-anchor="${escapedId}"]`)]
            // Retained content also identifies its Tab; it must not anchor itself.
            .find((candidate) => !plane.contains(candidate));
        const surface = plane.querySelector<HTMLElement>(
          `[data-workspace-retained-surface="${escapedId}"]`,
        );
        return anchor && surface ? [{ anchor, surface, tabId }] : [];
      });

    /** Reads all geometry before writing styles so one surface cannot invalidate another measurement. */
    const update = (): void => {
      frame = undefined;
      const entries = collectEntries();
      const rootRect = root.getBoundingClientRect();
      for (const { anchor, surface, tabId } of entries) {
        if (!observedAnchors.has(anchor)) {
          observedAnchors.add(anchor);
          resizeObserver.observe(anchor);
          const observer = new MutationObserver(scheduleUpdate);
          observer.observe(anchor.parentElement ?? anchor, {
            attributes: true,
            attributeFilter: ['style'],
          });
          anchorMutationObservers.set(anchor, observer);
        }
        if (cachedSurfaces.get(tabId) !== surface) {
          cachedSurfaces.set(tabId, surface);
          cached.delete(tabId);
        }
      }
      const placements = entries.map(({ anchor, surface, tabId }) => {
        const rect = anchor.getBoundingClientRect();
        const boundary = anchor.closest<HTMLElement>('[data-workspace-content-clip]');
        let clipPath = '';
        if (boundary && tabId !== floatingTabId) {
          resizeObserver.observe(boundary);
          const bounds = boundary.getBoundingClientRect();
          const style = getComputedStyle(boundary);
          // Project the original shell's rounded clip into each retained surface. Negative
          // insets keep internal split edges square while preserving the shell's outer corners.
          clipPath = `inset(${bounds.top - rect.top}px ${rect.right - bounds.right}px ${rect.bottom - bounds.bottom}px ${bounds.left - rect.left}px round ${style.borderTopLeftRadius} ${style.borderTopRightRadius} ${style.borderBottomRightRadius} ${style.borderBottomLeftRadius})`;
        }
        return {
          tabId,
          surface,
          clipPath,
          geometry: resolveWorkspaceSurfaceGeometry(rootRect, rect),
        };
      });
      for (const { surface, clipPath } of placements) surface.style.clipPath = clipPath;
      // Each retained surface owns its layer so a floating guest can rise above application chrome.
      for (const { surface, tabId } of entries) {
        surface.toggleAttribute('data-workspace-floating-surface', tabId === floatingTabId);
        surface.toggleAttribute(
          'data-floating-closing',
          tabId === floatingTabId && Boolean(floatingClosing),
        );
        surface.style.zIndex = String(
          tabId === floatingTabId
            ? WORKSPACE_SURFACE_LAYERS.floatingSurface
            : WORKSPACE_SURFACE_LAYERS.retained,
        );
      }
      const updates = selectWorkspaceSurfaceUpdates(cached, placements);
      for (const { geometry, tabId } of updates) cached.set(tabId, geometry);
      for (const { geometry, tabId } of updates) {
        const surface = cachedSurfaces.get(tabId);
        if (!surface) continue;
        surface.style.transform = `translate3d(${geometry.left}px, ${geometry.top}px, 0)`;
        surface.style.width = `${geometry.width}px`;
        surface.style.height = `${geometry.height}px`;
        surface.setAttribute('data-workspace-surface-placed', '');
      }
    };

    /** Coalesces ResizeObserver bursts into one layout read/write pass per frame. */
    const scheduleUpdate = (): void => {
      if (frame !== undefined) return;
      frame = window.requestAnimationFrame(update);
    };

    const resizeObserver = new ResizeObserver(scheduleUpdate);
    const mutationObserver = new MutationObserver(scheduleUpdate);
    resizeObserver.observe(root);
    mutationObserver.observe(plane, { childList: true });
    window.addEventListener('resize', scheduleUpdate);
    update();
    return () => {
      resizeObserver.disconnect();
      for (const observer of anchorMutationObservers.values()) observer.disconnect();
      mutationObserver.disconnect();
      window.removeEventListener('resize', scheduleUpdate);
      if (frame !== undefined) window.cancelAnimationFrame(frame);
    };
  }, [anchorRevision, floatingTabId, floatingClosing, identity, layoutRootRef]);

  // Leave the plane without a stacking context so each surface shares the application's layer order.
  return (
    <div
      ref={planeRef}
      className="pointer-events-none absolute inset-0"
      style={hidden ? { opacity: 0 } : undefined}
      inert={hidden}
      aria-hidden={hidden}
      data-workspace-surface-plane
    >
      {children}
    </div>
  );
}

/** Skips retained surface work when only transient Workspace drag state changes. */
export const WorkspaceSurfacePlane = memo(
  WorkspaceSurfacePlaneComponent,
  (previous, next) =>
    previous.hidden === next.hidden &&
    previous.anchorRevision === next.anchorRevision &&
    previous.floatingTabId === next.floatingTabId &&
    previous.floatingClosing === next.floatingClosing &&
    previous.children === next.children &&
    previous.layoutRootRef === next.layoutRootRef &&
    previous.tabIds === next.tabIds,
);
