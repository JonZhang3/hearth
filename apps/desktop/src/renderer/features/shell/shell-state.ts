export const SIDEBAR_OPEN_STORAGE_KEY = 'hearth-shell-sidebar-open';
export const SIDEBAR_WIDTH_STORAGE_KEY = 'hearth-shell-sidebar-width';
export const DEFAULT_SIDEBAR_WIDTH = 256;
export const MIN_SIDEBAR_WIDTH = 208;
export const MAX_SIDEBAR_WIDTH = 420;
export const SIDEBAR_KEYBOARD_RESIZE_STEP = 8;
export const MIN_WORKSPACE_MAIN_WIDTH = 360;
export const MIN_WORKSPACE_SIDEBAR_WIDTH = 240;
export const WORKSPACE_SIDEBAR_KEYBOARD_RESIZE_STEP = 8;
export const WORKSPACE_SHELL_START_PADDING = 8;
export const WORKSPACE_SHELL_END_PADDING = 8;

/** Keeps the macOS Sidebar control clear of traffic lights unless full screen hides them. */
export function macSidebarTriggerPositionClass(fullScreen: boolean): string {
  return fullScreen ? 'left-2' : 'left-21';
}

/** Reserves only the visible macOS title-bar controls before the first Tab. */
export function macTitlebarStartContentClass(fullScreen: boolean): string {
  return fullScreen ? 'w-10' : 'w-28';
}

interface ResolveWorkspaceLayoutWidthsInput {
  containerWidth: number;
  shellSidebarOpen: boolean;
  shellSidebarWidth: number;
  workspaceSidebarVisible: boolean;
  workspaceSidebarWidth: number;
}

export interface WorkspaceLayoutWidths {
  maxShellSidebarWidth: number;
  maxWorkspaceSidebarWidth: number;
  shellSidebarWidth: number;
  workspaceSidebarWidth: number;
}

/** Resolves foreground Terminal activity without changing retained layout visibility. */
export function isTerminalForegroundActive(
  layoutVisible: boolean,
  workbenchActive: boolean,
): boolean {
  return layoutVisible && workbenchActive;
}

type ShellStorage = Pick<Storage, 'getItem' | 'setItem'>;

/** Restricts a persisted or interactive sidebar width to the supported range. */
export function clampSidebarWidth(
  width: number,
  maximum = MAX_SIDEBAR_WIDTH,
): number {
  if (!Number.isFinite(width)) return DEFAULT_SIDEBAR_WIDTH;
  const constrainedMaximum = Math.max(
    MIN_SIDEBAR_WIDTH,
    Math.min(MAX_SIDEBAR_WIDTH, maximum),
  );
  return Math.min(constrainedMaximum, Math.max(MIN_SIDEBAR_WIDTH, width));
}

/** Restricts a Workspace tools sidebar width to its schema and current layout limits. */
export function clampWorkspaceSidebarWidth(
  width: number,
  maximum: number,
): number {
  const constrainedMaximum = Math.max(MIN_WORKSPACE_SIDEBAR_WIDTH, maximum);
  if (!Number.isFinite(width)) return Math.min(320, constrainedMaximum);
  return Math.min(constrainedMaximum, Math.max(MIN_WORKSPACE_SIDEBAR_WIDTH, width));
}

/** Resolves visible sidebar widths while reserving the minimum Workspace content width. */
export function resolveWorkspaceLayoutWidths({
  containerWidth,
  shellSidebarOpen,
  shellSidebarWidth,
  workspaceSidebarVisible,
  workspaceSidebarWidth,
}: ResolveWorkspaceLayoutWidthsInput): WorkspaceLayoutWidths {
  const horizontalPadding =
    WORKSPACE_SHELL_END_PADDING +
    (shellSidebarOpen ? 0 : WORKSPACE_SHELL_START_PADDING);
  const availableWidth = Math.max(0, containerWidth - horizontalPadding);
  const workspaceSidebarMinimum = workspaceSidebarVisible
    ? MIN_WORKSPACE_SIDEBAR_WIDTH
    : 0;
  const initialMaxShellSidebarWidth = shellSidebarOpen
    ? Math.max(
        MIN_SIDEBAR_WIDTH,
        Math.min(
          MAX_SIDEBAR_WIDTH,
          availableWidth - MIN_WORKSPACE_MAIN_WIDTH - workspaceSidebarMinimum,
        ),
      )
    : 0;
  const resolvedShellSidebarWidth = shellSidebarOpen
    ? clampSidebarWidth(shellSidebarWidth, initialMaxShellSidebarWidth)
    : 0;
  const maxWorkspaceSidebarWidth = workspaceSidebarVisible
    ? Math.max(
        MIN_WORKSPACE_SIDEBAR_WIDTH,
        availableWidth - MIN_WORKSPACE_MAIN_WIDTH - resolvedShellSidebarWidth,
      )
    : 0;

  const resolvedWorkspaceSidebarWidth = workspaceSidebarVisible
    ? clampWorkspaceSidebarWidth(workspaceSidebarWidth, maxWorkspaceSidebarWidth)
    : 0;
  const maxShellSidebarWidth = shellSidebarOpen
    ? Math.max(
        MIN_SIDEBAR_WIDTH,
        Math.min(
          MAX_SIDEBAR_WIDTH,
          availableWidth - MIN_WORKSPACE_MAIN_WIDTH - resolvedWorkspaceSidebarWidth,
        ),
      )
    : 0;

  return {
    maxShellSidebarWidth,
    maxWorkspaceSidebarWidth,
    shellSidebarWidth: resolvedShellSidebarWidth,
    workspaceSidebarWidth: resolvedWorkspaceSidebarWidth,
  };
}

/** Reads the sidebar open state and falls back when storage is unavailable or invalid. */
export function readSidebarOpen(storage?: ShellStorage): boolean {
  try {
    const storedValue = (storage ?? window.localStorage).getItem(SIDEBAR_OPEN_STORAGE_KEY);
    if (storedValue === 'true') return true;
    if (storedValue === 'false') return false;
  } catch {
    // A locked-down renderer may reject localStorage access.
  }

  return true;
}

/** Reads and validates the persisted sidebar width. */
export function readSidebarWidth(storage?: ShellStorage): number {
  try {
    const storedValue = (storage ?? window.localStorage).getItem(SIDEBAR_WIDTH_STORAGE_KEY);
    if (storedValue?.trim()) return clampSidebarWidth(Number(storedValue));
  } catch {
    // A locked-down renderer may reject localStorage access.
  }

  return DEFAULT_SIDEBAR_WIDTH;
}

/** Persists a shell preference without making storage availability a UI requirement. */
export function writeShellPreference(
  storageKey: string,
  value: string,
  storage?: ShellStorage,
): void {
  try {
    (storage ?? window.localStorage).setItem(storageKey, value);
  } catch {
    // The in-memory shell state remains usable when persistence fails.
  }
}

/** Applies accessible keyboard resizing and leaves unrelated keys unchanged. */
export function resizeSidebarFromKey(
  width: number,
  key: string,
  maximum = MAX_SIDEBAR_WIDTH,
): number {
  if (key === 'ArrowLeft') {
    return clampSidebarWidth(width - SIDEBAR_KEYBOARD_RESIZE_STEP, maximum);
  }
  if (key === 'ArrowRight') {
    return clampSidebarWidth(width + SIDEBAR_KEYBOARD_RESIZE_STEP, maximum);
  }
  if (key === 'Home') return MIN_SIDEBAR_WIDTH;
  if (key === 'End') return Math.min(MAX_SIDEBAR_WIDTH, maximum);
  return width;
}

/** Applies accessible keyboard resizing for a right-anchored Workspace sidebar. */
export function resizeWorkspaceSidebarFromKey(
  width: number,
  key: string,
  maximum: number,
): number {
  if (key === 'ArrowLeft') {
    return clampWorkspaceSidebarWidth(
      width + WORKSPACE_SIDEBAR_KEYBOARD_RESIZE_STEP,
      maximum,
    );
  }
  if (key === 'ArrowRight') {
    return clampWorkspaceSidebarWidth(
      width - WORKSPACE_SIDEBAR_KEYBOARD_RESIZE_STEP,
      maximum,
    );
  }
  if (key === 'Home') return MIN_WORKSPACE_SIDEBAR_WIDTH;
  if (key === 'End') return maximum;
  return width;
}
