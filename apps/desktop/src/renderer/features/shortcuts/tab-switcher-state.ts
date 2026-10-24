import { create } from 'zustand';
import type { DetachedTabState, WorkspaceSession } from '@hearth/contracts';
import { useAppStore } from '../../store/app-store';
import { useDetachedTabs } from '../detached-tabs/detached-tab-state';
import { navigateWorkspace } from '../detached-tabs/workspace-navigation';
import {
  cycleSwitcherIndex,
  orderSwitcherTabs,
  pruneSwitcherTabs,
  switcherTabKey,
  type SwitcherTab,
} from './tab-switcher-model';
import type { ShortcutKeyboardEvent } from './shortcut-registry';
import { toast } from '@hearth/ui/components/sonner';
import { userErrorMessage } from '../../user-error-message';

interface SwitcherSession {
  owner: Window;
  entries: SwitcherTab[];
  selected: number;
  releaseKey?: string;
  originalFocus: HTMLElement | null;
}
export const useTabSwitcher = create<{ session: SwitcherSession | null }>(() => ({
  session: null,
}));
const recent: string[] = [];
const metadata = new Map<string, WorkspaceSession>();
let refresh: Promise<void> | undefined;
let generation = 0;
let pendingCommit: number | undefined;

/** Intermediate workspace defaults are not user visits during a confirmed navigation. */
export const tabSwitchNavigationPending = () => pendingCommit !== undefined;

/** Collects metadata only: other workspaces are never selected or hydrated for this menu. */
export function switcherCandidates(): SwitcherTab[] {
  const state = useAppStore.getState();
  return state.projects.flatMap((project) =>
    project.workspaces.flatMap((workspace) => {
      if (workspace.availability !== 'available') return [];
      const session = state.workspaceSessions[workspace.id] ?? metadata.get(workspace.id);
      return (session?.tabs ?? [])
        .filter((tab) => !state.pendingTabClosures[tab.id])
        .map((tab) => ({
          workspaceId: workspace.id,
          projectName: project.project.name,
          workspaceName:
            workspace.displayName ||
            workspace.branch ||
            workspace.path.split(/[\\/]/).at(-1) ||
            workspace.path,
          tab,
        }));
    }),
  );
}

export function recordSwitcherVisit(workspaceId: string, tabId: string): void {
  const key = `${workspaceId}\0${tabId}`;
  const old = recent.indexOf(key);
  if (old >= 0) recent.splice(old, 1);
  recent.unshift(key);
}

export function refreshSwitcherMetadata(): void {
  if (refresh) return;
  const workspaces = useAppStore
    .getState()
    .projects.flatMap((project) => project.workspaces)
    .filter(
      (workspace) =>
        workspace.availability === 'available' &&
        !useAppStore.getState().workspaceSessions[workspace.id],
    );
  const valid = new Set(workspaces.map((workspace) => workspace.id as string));
  for (const id of metadata.keys()) if (!valid.has(id)) metadata.delete(id);
  let index = 0;
  refresh = Promise.all(
    Array.from({ length: 2 }, async () => {
      while (index < workspaces.length) {
        const workspace = workspaces[index++]!;
        try {
          const session = await window.hearth.getWorkspaceSession(workspace.id);
          metadata.set(workspace.id, session);
        } catch {
          // One unavailable host must not prevent local or already-loaded tabs from switching.
        }
      }
    }),
  )
    .then(() => undefined)
    .finally(() => {
      refresh = undefined;
    });
}

/** Starts one frozen MRU traversal; it never updates visit history during preview. */
export function beginTabSwitch(
  owner: Window,
  direction: number,
  event: ShortcutKeyboardEvent,
  sourceTabId?: string,
  detached?: Pick<DetachedTabState, 'workspaceId' | 'tabId'>,
): boolean {
  if (useTabSwitcher.getState().session) return true;
  const state = useAppStore.getState();
  const workspaceId = detached?.workspaceId ?? state.workspaceSession?.workspaceId;
  const tabId = detached?.tabId ?? sourceTabId ?? state.workspaceSession?.activeTabId;
  if (workspaceId && tabId) recordSwitcherVisit(workspaceId, tabId);
  const candidates = switcherCandidates();
  const liveKeys = new Set(candidates.map(switcherTabKey));
  for (let index = recent.length - 1; index >= 0; index--)
    if (!liveKeys.has(recent[index]!)) recent.splice(index, 1);
  const entries = orderSwitcherTabs(candidates, recent);
  refreshSwitcherMetadata();
  if (entries.length < 2) return true;
  ++generation;
  const current = entries.findIndex(
    (entry) => entry.workspaceId === workspaceId && entry.tab.id === tabId,
  );
  useTabSwitcher.setState({
    session: {
      owner,
      entries,
      selected: cycleSwitcherIndex(Math.max(0, current), direction, entries.length),
      releaseKey: event.ctrlKey
        ? 'Control'
        : event.metaKey
          ? 'Meta'
          : event.altKey
            ? 'Alt'
            : undefined,
      originalFocus: owner.document.activeElement as HTMLElement | null,
    },
  });
  return true;
}

export function moveTabSwitch(direction: number): void {
  const session = useTabSwitcher.getState().session;
  if (session)
    useTabSwitcher.setState({
      session: {
        ...session,
        selected: cycleSwitcherIndex(session.selected, direction, session.entries.length),
      },
    });
}

export function cancelTabSwitch(restoreFocus = true): void {
  ++generation;
  pendingCommit = undefined;
  const session = useTabSwitcher.getState().session;
  useTabSwitcher.setState({ session: null });
  if (restoreFocus && session?.originalFocus?.isConnected) session.originalFocus.focus();
}

export async function commitTabSwitch(index?: number): Promise<void> {
  const session = useTabSwitcher.getState().session;
  if (!session) return;
  const target = session.entries[index ?? session.selected];
  const ticket = ++generation;
  useTabSwitcher.setState({ session: null });
  // Preserve the source window's input target before native focus moves elsewhere.
  // Focusing a native window later does not restore the input displaced by this menu.
  if (session.originalFocus?.isConnected) session.originalFocus.focus({ preventScroll: true });
  if (
    !target ||
    !switcherCandidates().some((entry) => switcherTabKey(entry) === switcherTabKey(target))
  )
    return;
  pendingCommit = ticket;
  try {
    const detached = useDetachedTabs
      .getState()
      .states.find(
        (entry) => entry.workspaceId === target.workspaceId && entry.tabId === target.tab.id,
      );
    if (detached) {
      if (detached.phase !== 'detached') return;
      await window.hearth.detachedTabs.focus(detached);
    } else {
      let activated = false;
      const navigated = await navigateWorkspace(
        target.workspaceId,
        async () => {
          if (ticket !== generation) return;
          const state = useAppStore.getState();
          if (
            !state.workspaceSession?.tabs.some((tab) => tab.id === target.tab.id) ||
            state.pendingTabClosures[target.tab.id]
          )
            return;
          await state.activateTab(target.tab.id);
          activated = true;
          if (ticket !== generation) return;
          requestAnimationFrame(() => {
            if (ticket !== generation) return;
            const anchor = Array.from(
              document.querySelectorAll<HTMLElement>('[data-workspace-tab-anchor]'),
            ).find(
              (element) =>
                element.dataset.workspaceTabAnchor === target.tab.id && !element.closest('[inert]'),
            );
            anchor
              ?.querySelector<HTMLElement>(
                'webview,.xterm-helper-textarea,.native-edit-context,textarea,input,[contenteditable="true"]',
              )
              ?.focus();
          });
        },
        () => ticket === generation,
      );
      if (!navigated || !activated) return;
    }
    if (ticket === generation) recordSwitcherVisit(target.workspaceId, target.tab.id);
  } catch (error) {
    toast.error(userErrorMessage(error, 'userErrors.project'));
  } finally {
    if (pendingCommit === ticket) pendingCommit = undefined;
  }
}

/** One subscription in the main Renderer covers all Portal windows and session mutations. */
export function initializeTabSwitcher(): () => void {
  refreshSwitcherMetadata();
  let active = useAppStore.getState().workspaceSession;
  if (active?.activeTabId) recordSwitcherVisit(active.workspaceId, active.activeTabId);
  let projects = useAppStore.getState().projects;
  return useAppStore.subscribe((state) => {
    if (state.projects !== projects) {
      projects = state.projects;
      refreshSwitcherMetadata();
    }
    const next = state.workspaceSession;
    if (
      (next?.workspaceId !== active?.workspaceId || next?.activeTabId !== active?.activeTabId) &&
      document.hasFocus() &&
      !tabSwitchNavigationPending() &&
      !useTabSwitcher.getState().session
    ) {
      if (next?.activeTabId) recordSwitcherVisit(next.workspaceId, next.activeTabId);
    }
    active = next;
    const session = useTabSwitcher.getState().session;
    if (session) {
      const pruned = pruneSwitcherTabs(session.entries, session.selected, switcherCandidates());
      if (!pruned.entries.length) cancelTabSwitch();
      else if (
        pruned.selected !== session.selected ||
        pruned.entries.length !== session.entries.length ||
        pruned.entries.some((entry, index) => entry.tab !== session.entries[index]?.tab)
      )
        useTabSwitcher.setState({ session: { ...session, ...pruned } });
    }
  });
}
