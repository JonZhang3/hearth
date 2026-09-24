import type { BrowserAnnotation, ThreadId, WorkspaceId } from '@hearth/contracts';
import { create } from 'zustand';

export interface PendingBrowserAnnotation {
  id: string;
  workspaceId: WorkspaceId;
  tabId: string;
  tabTitle: string;
  annotation: BrowserAnnotation;
}

export interface FloatingBrowserPreview {
  tabId: string;
  position: { x: number; y: number } | null;
  size: { width: number; height: number };
}

export interface BrowserScreenshotFeedback {
  id: string;
  dataUrl: string;
  createdAt: string;
}

export interface BrowserAnnotationEditRequest {
  id: string;
  tabId: string;
  threadId: ThreadId;
  contextId: string;
  annotation: Omit<BrowserAnnotation, 'screenshot'>;
}

interface BrowserWorkspaceState {
  pendingByWorkspace: Record<string, readonly PendingBrowserAnnotation[]>;
  floatingByWorkspace: Record<string, FloatingBrowserPreview | undefined>;
  screenshotByWorkspace: Record<string, BrowserScreenshotFeedback | undefined>;
  annotationEditByWorkspace: Record<string, BrowserAnnotationEditRequest | undefined>;
  addPending(entry: PendingBrowserAnnotation): void;
  removePending(workspaceId: WorkspaceId, id: string): void;
  clearPending(workspaceId: WorkspaceId): void;
  showScreenshot(workspaceId: WorkspaceId, screenshot: BrowserScreenshotFeedback): void;
  clearScreenshot(workspaceId: WorkspaceId, id: string): void;
  requestAnnotationEdit(workspaceId: WorkspaceId, request: BrowserAnnotationEditRequest): void;
  clearAnnotationEdit(workspaceId: WorkspaceId, id: string): void;
  openFloating(workspaceId: WorkspaceId, tabId: string): void;
  closeFloating(workspaceId: WorkspaceId): void;
  moveFloating(workspaceId: WorkspaceId, tabId: string, position: { x: number; y: number }): void;
  resizeFloating(
    workspaceId: WorkspaceId,
    tabId: string,
    size: { width: number; height: number },
  ): void;
  removeTab(workspaceId: WorkspaceId, tabId: string): void;
}

const DEFAULT_FLOATING_SIZE = Object.freeze({ width: 384, height: 240 });

/** Owns run-scoped Browser UI that must survive Tab visibility changes without entering persisted Workspace state. */
export const useBrowserWorkspaceState = create<BrowserWorkspaceState>()((set) => ({
  pendingByWorkspace: {},
  floatingByWorkspace: {},
  screenshotByWorkspace: {},
  annotationEditByWorkspace: {},
  addPending: (entry) =>
    set((state) => {
      const pending = state.pendingByWorkspace[entry.workspaceId] ?? [];
      const exists = pending.some(({ id }) => id === entry.id);
      return {
        pendingByWorkspace: {
          ...state.pendingByWorkspace,
          [entry.workspaceId]: (exists
            ? pending.map((item) => (item.id === entry.id ? entry : item))
            : [...pending, entry]
          ).slice(-20),
        },
      };
    }),
  removePending: (workspaceId, id) =>
    set((state) => ({
      pendingByWorkspace: {
        ...state.pendingByWorkspace,
        [workspaceId]: (state.pendingByWorkspace[workspaceId] ?? []).filter(
          (entry) => entry.id !== id,
        ),
      },
    })),
  clearPending: (workspaceId) =>
    set((state) => ({
      pendingByWorkspace: { ...state.pendingByWorkspace, [workspaceId]: [] },
    })),
  showScreenshot: (workspaceId, screenshot) =>
    set((state) => ({
      screenshotByWorkspace: { ...state.screenshotByWorkspace, [workspaceId]: screenshot },
    })),
  clearScreenshot: (workspaceId, id) =>
    set((state) => ({
      screenshotByWorkspace: {
        ...state.screenshotByWorkspace,
        [workspaceId]:
          state.screenshotByWorkspace[workspaceId]?.id === id
            ? undefined
            : state.screenshotByWorkspace[workspaceId],
      },
    })),
  requestAnnotationEdit: (workspaceId, request) =>
    set((state) => ({
      annotationEditByWorkspace: { ...state.annotationEditByWorkspace, [workspaceId]: request },
    })),
  clearAnnotationEdit: (workspaceId, id) =>
    set((state) => ({
      annotationEditByWorkspace: {
        ...state.annotationEditByWorkspace,
        [workspaceId]:
          state.annotationEditByWorkspace[workspaceId]?.id === id
            ? undefined
            : state.annotationEditByWorkspace[workspaceId],
      },
    })),
  openFloating: (workspaceId, tabId) =>
    set((state) => {
      const current = state.floatingByWorkspace[workspaceId];
      return {
        floatingByWorkspace: {
          ...state.floatingByWorkspace,
          [workspaceId]: {
            tabId,
            position: current?.position ?? null,
            size: current?.size ?? DEFAULT_FLOATING_SIZE,
          },
        },
      };
    }),
  closeFloating: (workspaceId) =>
    set((state) => ({
      floatingByWorkspace: { ...state.floatingByWorkspace, [workspaceId]: undefined },
    })),
  moveFloating: (workspaceId, tabId, position) =>
    set((state) => {
      const current = state.floatingByWorkspace[workspaceId];
      if (
        !current ||
        current.tabId !== tabId ||
        (current.position?.x === position.x && current.position.y === position.y)
      )
        return state;
      return {
        floatingByWorkspace: {
          ...state.floatingByWorkspace,
          [workspaceId]: { ...current, position },
        },
      };
    }),
  resizeFloating: (workspaceId, tabId, size) =>
    set((state) => {
      const current = state.floatingByWorkspace[workspaceId];
      if (
        !current ||
        current.tabId !== tabId ||
        (current.size.width === size.width && current.size.height === size.height)
      )
        return state;
      return {
        floatingByWorkspace: { ...state.floatingByWorkspace, [workspaceId]: { ...current, size } },
      };
    }),
  removeTab: (workspaceId, tabId) =>
    set((state) => ({
      pendingByWorkspace: {
        ...state.pendingByWorkspace,
        [workspaceId]: (state.pendingByWorkspace[workspaceId] ?? []).filter(
          (entry) => entry.tabId !== tabId,
        ),
      },
      floatingByWorkspace: {
        ...state.floatingByWorkspace,
        [workspaceId]:
          state.floatingByWorkspace[workspaceId]?.tabId === tabId
            ? undefined
            : state.floatingByWorkspace[workspaceId],
      },
      annotationEditByWorkspace: {
        ...state.annotationEditByWorkspace,
        [workspaceId]:
          state.annotationEditByWorkspace[workspaceId]?.tabId === tabId
            ? undefined
            : state.annotationEditByWorkspace[workspaceId],
      },
    })),
}));

export function clampFloatingPreviewSize(
  size: { width: number; height: number },
  bounds: { width: number; height: number },
) {
  return {
    width: Math.min(Math.max(280, size.width), Math.max(280, bounds.width - 32)),
    height: Math.min(Math.max(180, size.height), Math.max(180, bounds.height - 32)),
  };
}

export function clampFloatingPreviewPosition(
  position: { x: number; y: number },
  size: { width: number; height: number },
  bounds: { width: number; height: number },
) {
  return {
    x: Math.min(Math.max(16, position.x), Math.max(16, bounds.width - size.width - 16)),
    y: Math.min(Math.max(16, position.y), Math.max(16, bounds.height - size.height - 16)),
  };
}
