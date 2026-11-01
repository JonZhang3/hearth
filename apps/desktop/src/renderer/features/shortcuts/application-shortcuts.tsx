import { useGitHubState } from '../github/github-state';
import { TabSwitcher } from './tab-switcher';
import {
  beginTabSwitch,
  cancelTabSwitch,
  commitTabSwitch,
  initializeTabSwitcher,
  moveTabSwitch,
  recordSwitcherVisit,
  useTabSwitcher,
  tabSwitchNavigationPending,
} from './tab-switcher-state';
import { navigateWorkspace } from '../detached-tabs/workspace-navigation';
import { userErrorMessage } from '../../user-error-message';
import { toast } from '@hearth/ui/components/toast';
import { shortcutTabTarget, adjacentShortcutGroup } from './shortcut-targets';
import { useEffect } from 'react';
import { WorkspaceTabGroupIdSchema, type DetachedTabState } from '@hearth/contracts';
import { useAppStore } from '../../store/app-store';
import { runAgentDeparture } from '../shell/sidebar-fx';
import {
  ShortcutMatcher,
  commandAllowed,
  resolveShortcutContext,
  runShortcut,
  type ShortcutContext,
} from './shortcut-dispatch';
import {
  getShortcutChord,
  shortcutIndex,
  SHORTCUT_COMMANDS,
  type ShortcutCommandId,
  type ShortcutKeyboardEvent,
} from './shortcut-registry';
import {
  initializeShortcutPreferences,
  shortcutRecording,
  subscribeShortcuts,
} from './shortcut-preferences';

function activeTab(context: ShortcutContext) {
  const session = useAppStore.getState().workspaceSession;
  return shortcutTabTarget(session, context.tabId, context.groupId);
}

/** Executes domain actions against fresh state rather than captured workspace snapshots. */
function perform(
  id: ShortcutCommandId,
  context: ShortcutContext,
  event: ShortcutKeyboardEvent,
): boolean {
  const view = useAppStore.getState().activeView;
  if (
    view !== 'workbench' &&
    !['settings.toggle', 'settings.shortcuts', 'theme.cycle', 'navigation.quickOpen'].includes(id)
  )
    return false;
  if (runShortcut(id, context, event)) return true;
  const state = useAppStore.getState();
  const session = state.workspaceSession;
  const tab = activeTab(context);
  const group =
    session?.tabGroups.find((group) => group.tabIds.includes(tab?.id ?? '')) ??
    session?.tabGroups.find((group) => group.id === session.focusedGroupId);
  if (id === 'project.open') {
    state.setAddProjectOpen(true);
    return true;
  }
  if (id === 'settings.toggle') {
    if (state.activeView === 'settings') state.closeSettings();
    else state.openSettings();
    return true;
  }
  if (id === 'settings.shortcuts') {
    state.openSettings('shortcuts');
    return true;
  }
  if (id === 'theme.cycle') {
    const themes = ['system', 'light', 'dark'] as const;
    state.setTheme(themes[(themes.indexOf(state.theme) + 1) % 3]!);
    return true;
  }
  if (useGitHubState.getState().tasksOpen) {
    if (id === 'tab.close') {
      useGitHubState.getState().setTasksOpen(false);
      return true;
    }
    return false;
  }
  if (state.activeView !== 'workbench' || !session) return false;
  if (id === 'file.saveAll') {
    void state.saveDirtyWorkingCopies();
    return true;
  }
  if (id === 'file.save' && tab && (tab.kind === 'file' || tab.kind === 'git-diff')) {
    void state.saveFileTab(tab.id);
    return true;
  }
  if (id === 'tab.close' && tab) {
    void state.closeTab(tab.id);
    return true;
  }
  if (id === 'tab.pin' && tab) {
    void state.pinTab(tab.id);
    return true;
  }
  if (id === 'tab.chat' || id === 'tab.terminal' || id === 'tab.browser') {
    void state.createTab(id.slice(4) as 'chat' | 'terminal' | 'browser', group?.id);
    return true;
  }
  if (id === 'view.toggleRightSidebar' || id === 'view.toggleRightSidebarAlt') {
    void state.setWorkspaceSidebarVisible(!session.sidebar.visible);
    return true;
  }
  if (id === 'view.files' || id === 'view.sourceControl') {
    void (async () => {
      await state.setWorkspaceSidebarTool(id === 'view.files' ? 'file-explorer' : 'source-control');
      await state.setWorkspaceSidebarVisible(true);
    })();
    return true;
  }
  if (id.startsWith('tab.') && ['tab.previous', 'tab.next', 'tab.index'].includes(id)) {
    const ids =
      tab && session.sidebar.tabIds.includes(tab.id)
        ? session.sidebar.tabIds
        : (group?.tabIds ?? []);
    const current = ids.indexOf(tab?.id ?? '');
    const index =
      id === 'tab.index'
        ? shortcutIndex(event)
        : (current + (id === 'tab.next' ? 1 : -1) + ids.length) % ids.length;
    if (ids[index]) void state.activateTab(ids[index]);
    return true;
  }
  if (id.startsWith('workspace.') && id !== 'workspace.new') {
    const workspaces = state.projects.flatMap((project) => project.workspaces);
    const current = workspaces.findIndex((workspace) => workspace.id === session.workspaceId);
    const index =
      id === 'workspace.index'
        ? shortcutIndex(event)
        : (current + (id === 'workspace.next' ? 1 : -1) + workspaces.length) % workspaces.length;
    if (workspaces[index]) void state.selectWorkspace(workspaces[index]);
    return true;
  }
  if (id.startsWith('group.') && tab && group) {
    if (id === 'group.splitRight' || id === 'group.splitDown') {
      void state.moveTab(tab.id, {
        kind: 'split',
        groupId: group.id,
        direction: id === 'group.splitRight' ? 'right' : 'down',
        groupIdHint: WorkspaceTabGroupIdSchema.parse(crypto.randomUUID()),
      });
      return true;
    }
    const direction = id.replace(/^group\.(focus|move)/, '').toLowerCase();
    const panels = Array.from(document.querySelectorAll<HTMLElement>('[data-workspace-tab-group]'));
    const targetId = adjacentShortcutGroup(
      panels.map((panel) => ({
        id: panel.dataset.workspaceTabGroup!,
        ...(() => {
          const rect = panel.getBoundingClientRect();
          return { left: rect.left, right: rect.right, top: rect.top, bottom: rect.bottom };
        })(),
      })),
      group.id,
      direction,
    );
    const targetGroup = session.tabGroups.find((group) => group.id === targetId);
    if (!targetGroup) return true;
    if (id.startsWith('group.move'))
      void state.moveTab(tab.id, { kind: 'group', groupId: targetGroup.id });
    else if (targetGroup.activeTabId) {
      const tabId = targetGroup.activeTabId;
      void state.activateTab(tabId).then(() =>
        requestAnimationFrame(() => {
          const anchors = Array.from(
            document.querySelectorAll<HTMLElement>('[data-workspace-tab-anchor]'),
          ).filter(
            (anchor) => anchor.dataset.workspaceTabAnchor === tabId && !anchor.closest('[inert]'),
          );
          for (const anchor of anchors) {
            const input = anchor.querySelector<HTMLElement>(
              'webview,.xterm-helper-textarea,.native-edit-context,textarea,input,[contenteditable="true"]',
            );
            if (input && input.getBoundingClientRect().width > 0) {
              input.focus();
              break;
            }
          }
        }),
      );
    }
    return true;
  }
  if (id === 'chat.archive' && tab?.kind === 'chat' && tab.status === 'ready') {
    const summary = state.workspaceAgentSummaries.find(
      (agent) => agent.kind === 'chat' && agent.threadId === tab.threadId,
    );
    if (summary)
      void runAgentDeparture(summary, 'archive', () => state.manageAgent(summary, 'archive')).catch(
        (error) => toast.error(userErrorMessage(error, 'userErrors.chat')),
      );
    return !!summary;
  }
  return false;
}

export function ApplicationShortcuts({
  detachedTab,
  hostWindow,
}: {
  detachedTab?: Pick<DetachedTabState, 'workspaceId' | 'tabId' | 'kind'>;
  hostWindow?: Window;
} = {}) {
  const domWindow = hostWindow ?? window;
  const document = domWindow.document;
  const detachedTabId = detachedTab?.tabId;
  const detachedKind = detachedTab?.kind;
  useEffect(() => {
    const detachPreferences = detachedTabId ? () => {} : initializeShortcutPreferences();
    const detachSwitcher = detachedTabId ? () => {} : initializeTabSwitcher();
    const matcher = new ShortcutMatcher();
    const platform = window.hearth.getPlatform();
    const policy = () => {
      if (detachedTabId) return;
      void window.hearth.browser.setShortcutPolicy({
        recording: shortcutRecording,
        tabSwitcherActive: useTabSwitcher.getState().session?.owner === domWindow,
        bindings: SHORTCUT_COMMANDS.filter((command) => command.editable).flatMap(({ id }) => {
          const chord = getShortcutChord(id, platform);
          return chord?.length
            ? [
                {
                  id,
                  guest: commandAllowed(
                    id,
                    { scope: 'browser', editable: false, target: null },
                    platform,
                  ),
                  chord: [...chord].map((b) => ({ key: b.key, modifiers: [...b.modifiers] })),
                },
              ]
            : [];
        }),
      });
    };
    const handle = (event: ShortcutKeyboardEvent, context: ShortcutContext): boolean => {
      const switching = useTabSwitcher.getState().session;
      if (switching?.owner === domWindow) {
        if (event.key === 'Escape') cancelTabSwitch();
        else if (event.key === 'Enter') void commitTabSwitch();
        else if (event.key === 'ArrowDown' || event.key === 'ArrowRight') moveTabSwitch(1);
        else if (event.key === 'ArrowUp' || event.key === 'ArrowLeft') moveTabSwitch(-1);
        else {
          const match = matcher.match(
            event,
            { ...context, allowedCommands: ['tab.recentNext', 'tab.recentPrevious'] },
            platform,
          );
          if (match.id) moveTabSwitch(match.id === 'tab.recentPrevious' ? -1 : 1);
          else if (event.key === 'Tab') moveTabSwitch(event.shiftKey ? -1 : 1);
        }
        return true;
      }
      if (shortcutRecording) {
        return false;
      }
      const overlays = Array.from(
        document.querySelectorAll<HTMLElement>(
          '[role="dialog"],[role="alertdialog"],[role="menu"],[role="listbox"],[data-chat-composer-menu]',
        ),
      ).filter((element) => {
        const bounds = element.getBoundingClientRect();
        return (
          bounds.width > 0 &&
          bounds.height > 0 &&
          !element.closest('[inert],[aria-hidden="true"]') &&
          getComputedStyle(element).visibility !== 'hidden'
        );
      });
      if (overlays.length) {
        if (detachedTabId) return false;
        // Local Escape keeps precedence over application commands.
        if (
          event.key === 'Escape' ||
          overlays.some(
            (element) =>
              !element.closest('[data-shortcut-search]') &&
              !element.querySelector('[data-shortcut-search]'),
          )
        ) {
          return false;
        }
        context.allowedCommands = ['navigation.quickOpen'];
      }
      context.workbench =
        Boolean(detachedTabId) || useAppStore.getState().activeView === 'workbench';
      const match = matcher.match(event, context, platform);
      if (match.id === 'tab.recentNext' || match.id === 'tab.recentPrevious')
        return beginTabSwitch(
          domWindow,
          match.id === 'tab.recentPrevious' ? -1 : 1,
          event,
          context.tabId,
          detachedTab,
        );
      if (detachedTab && match.id) {
        if (runShortcut(match.id, context, event)) return true;
        if (match.id === 'tab.close') {
          void window.hearth.detachedTabs.restore(detachedTab, false);
          return true;
        }
        void navigateWorkspace(detachedTab.workspaceId, () => {
          perform(match.id!, context, event);
        });
        return true;
      }
      return match.id ? perform(match.id, context, event) : match.consumed;
    };
    const keydown = (event: KeyboardEvent) => {
      if (document.querySelector<HTMLElement>('#root,[data-tab-host]')?.inert) {
        event.preventDefault();
        event.stopImmediatePropagation();
        return;
      }
      const context = resolveShortcutContext(
        event.target && 'closest' in event.target ? (event.target as Element) : null,
      );
      if (detachedTabId) {
        context.tabId = detachedTabId;
        if (context.scope === 'other') context.scope = detachedKind ?? 'other';
      }
      if (!context.tabId) context.tabId = activeTab(context)?.id;
      const tab = activeTab(context);
      if (context.scope === 'other' && tab)
        context.scope =
          tab.kind === 'file' || tab.kind === 'git-diff'
            ? 'editor'
            : tab.kind === 'chat' || tab.kind === 'browser' || tab.kind === 'terminal'
              ? tab.kind
              : 'other';
      if (handle(event, context)) {
        event.preventDefault();
        event.stopImmediatePropagation();
      }
    };
    const detachGuest = detachedTabId
      ? () => undefined
      : window.hearth.browser.onShortcut((event) => {
          const tab = useAppStore
            .getState()
            .workspaceSession?.tabs.find((tab) => tab.id === event.tabId);
          if (tab?.kind !== 'browser') return;
          const webviews = document.querySelectorAll<Electron.WebviewTag>(
            `[data-workspace-tab-anchor="${CSS.escape(event.tabId)}"] webview`,
          );
          const currentGuest = Array.from(webviews).some((webview) => {
            try {
              return webview.getWebContentsId() === event.webContentsId;
            } catch {
              return false;
            }
          });
          if (!currentGuest) return;
          if (event.input.type === 'keyUp') {
            const switching = useTabSwitcher.getState().session;
            if (switching?.owner === domWindow && switching.releaseKey === event.input.key)
              void commitTabSwitch();
            return;
          }
          handle(event.input, {
            scope: 'browser',
            editable: false,
            tabId: event.tabId,
            target: null,
          });
          if (!useTabSwitcher.getState().session) policy();
        });
    const keyup = (event: KeyboardEvent) => {
      const switching = useTabSwitcher.getState().session;
      if (switching?.owner !== domWindow) return;
      event.preventDefault();
      event.stopImmediatePropagation();
      if (switching.releaseKey === event.key) void commitTabSwitch();
    };
    const focus = () => {
      if (useTabSwitcher.getState().session || tabSwitchNavigationPending()) return;
      const session = useAppStore.getState().workspaceSession;
      const workspaceId = detachedTab?.workspaceId ?? session?.workspaceId;
      const tabId = detachedTabId ?? session?.activeTabId;
      if (workspaceId && tabId) recordSwitcherVisit(workspaceId, tabId);
    };
    let blurTimer: ReturnType<typeof setTimeout> | undefined;
    const blur = () => {
      blurTimer = setTimeout(() => {
        if (
          !domWindow.document.hasFocus() &&
          useTabSwitcher.getState().session?.owner === domWindow
        )
          cancelTabSwitch(false);
      }, 0);
    };
    const detachSwitcherPolicy = useTabSwitcher.subscribe((next, previous) => {
      if (
        Boolean(next.session?.owner === domWindow) !==
        Boolean(previous.session?.owner === domWindow)
      )
        policy();
    });
    policy();
    const detachChanges = subscribeShortcuts(policy);
    domWindow.addEventListener('keydown', keydown, true);
    domWindow.addEventListener('keyup', keyup, true);
    domWindow.addEventListener('focus', focus);
    domWindow.addEventListener('blur', blur);
    domWindow.addEventListener('hearth-shortcut-context', policy);
    let lastWorkspace = useAppStore.getState().workspaceSession?.workspaceId;
    let lastView = useAppStore.getState().activeView;
    const detachState = useAppStore.subscribe((state) => {
      if (state.activeView !== lastView) {
        lastView = state.activeView;
        policy();
      }
      if (state.workspaceSession?.workspaceId !== lastWorkspace) {
        lastWorkspace = state.workspaceSession?.workspaceId;
        policy();
      }
    });
    return () => {
      detachSwitcher();
      detachSwitcherPolicy();
      if (blurTimer) clearTimeout(blurTimer);
      if (useTabSwitcher.getState().session?.owner === domWindow) cancelTabSwitch(false);
      domWindow.removeEventListener('keyup', keyup, true);
      domWindow.removeEventListener('focus', focus);
      domWindow.removeEventListener('blur', blur);
      detachPreferences();
      detachChanges();
      detachGuest();
      detachState();
      domWindow.removeEventListener('keydown', keydown, true);
      domWindow.removeEventListener('hearth-shortcut-context', policy);
    };
  }, [detachedTabId, detachedKind, detachedTab?.workspaceId, domWindow]);
  return <TabSwitcher hostWindow={domWindow} />;
}
