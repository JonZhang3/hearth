import { initializeAppUpdates } from './features/app-updates/app-update-state';
import { tabWindows } from './features/detached-tabs/tab-hosts';
import { initializeDetachedTabs } from './features/detached-tabs/detached-tab-state';
import { toast } from '@hearth/ui/components/sonner';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { I18nextProvider } from 'react-i18next';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { ThreadIdSchema, WorkspaceIdSchema, type WorkspaceAgentSummary } from '@hearth/contracts';

import { App } from './App';
import {
  clearSourceControlData,
  invalidateInactiveSourceControlData,
  invalidateSourceControlData,
} from './features/source-control/source-control-data';
import {
  clearFileExplorerGitData,
  invalidateFileExplorerGitData,
} from './features/files/file-explorer-git-data';
import './index.css';
import { ThemeProvider } from './theme/theme-provider';
import { ScrollbarProvider } from './theme/scrollbar-provider';
import { scheduleGpuEffectWarmup } from './gpu-effect-warmup';
import { desktopI18n, initializeI18n, readPreferredLanguages } from './i18n';
import { resolveLanguagePreference, useAppStore } from './store/app-store';
import { useSshWorkspaceState } from './store/ssh-workspace-state';
import {
  agentKey,
  agentNavigation,
  useAgentNavigation,
  workspaceAgentNavigationSummaries,
} from './store/agent-navigation';
import {
  buildAgentNotification,
  buildAgentNotificationId,
  buildChatAgentNotification,
  buildChatAgentNotificationId,
  resolveNotificationWorkspaceName,
  createAgentNotificationLabels,
  chatNotificationInteractionMessage,
  resolveChatAgentNotificationSummary,
} from './features/agent-notification';
import { dispatchConfiguredSystemNotification } from './features/notification-sound';

const disposeAppUpdates = initializeAppUpdates();
import.meta.hot?.dispose(disposeAppUpdates);
initializeDetachedTabs();
useAppStore.getState().initializeTheme();
useAppStore.getState().initializeTypography();
useAppStore.getState().initializePointerCursor();

const PROVIDER_ACTIVITY_REPORT_INTERVAL_MS = 25_000;
const PROVIDER_ACTIVITY_TTL_MS = 45_000;
const PROVIDER_RECENT_INTERACTION_MS = 45_000;
let lastProviderInteractionAt = Date.now();
// Runtime enrichment normally spends up to 1s on retries, leaving additional
// time for transcript reads and IPC without delaying the deadline when another
// snapshot enriches the same completed turn.
const AGENT_COMPLETION_NOTIFICATION_DELAY_MS = 1_500;
const pendingAgentCompletionNotifications = new Map<string, ReturnType<typeof setTimeout>>();

function isNotifiableChatActivity(
  activity: WorkspaceAgentSummary['activity'],
): activity is 'done' | 'waiting-input' | 'waiting-permission' {
  return activity === 'done' || activity === 'waiting-input' || activity === 'waiting-permission';
}

/** Dispatches notification copy for a Chat Thread transition surfaced by Agent navigation. */
async function dispatchChatAgentStatusNotification(
  observed: Extract<WorkspaceAgentSummary, { kind: 'chat' }>,
): Promise<void> {
  const summary = await resolveChatAgentNotificationSummary(observed, chatNotificationReady, () =>
    workspaceAgentNavigationSummaries(useAgentNavigation.getState().workspaces).find(
      (item) => agentKey(item) === agentKey(observed),
    ),
  );
  if (!summary) return;
  const activity = summary.activity as 'done' | 'waiting-input' | 'waiting-permission';
  const state = useAppStore.getState();
  const preferences = state.notificationPreferences;
  const isPermission = activity === 'waiting-permission';
  const isQuestion = activity === 'waiting-input';
  if (
    (isPermission && !preferences.permissionEnabled) ||
    (isQuestion && !preferences.questionEnabled)
  )
    return;
  const owner = state.projects.find(({ workspaces }) =>
    workspaces.some(({ id }) => id === summary.workspaceId),
  );
  const workspace = owner?.workspaces.find(({ id }) => id === summary.workspaceId);
  const snapshot = state.chatThreads[summary.threadId]?.snapshot;
  const lastAssistantMessage = snapshot?.messages.findLast(
    (message) => message.role === 'assistant' && message.status === 'done',
  )?.content;
  const pendingInteraction = snapshot?.pendingInteractions?.find((item) =>
    isPermission ? item.kind === 'approval' : isQuestion ? item.kind === 'user-input' : false,
  );
  const labels = createAgentNotificationLabels(desktopI18n.getFixedT(state.locale));
  const content = buildChatAgentNotification({
    activity,
    providerKind: summary.providerKind,
    chatTitle: summary.title,
    projectName: owner?.project.name,
    workspaceName: workspace
      ? resolveNotificationWorkspaceName(workspace.branch, workspace.path, labels.workspace)
      : undefined,
    lastAssistantMessage,
    interactionMessage: chatNotificationInteractionMessage(pendingInteraction?.interaction),
    labels,
  });
  void dispatchConfiguredSystemNotification(
    {
      id: buildChatAgentNotificationId(summary.threadId, summary.sequence, activity),
      category: 'chat-status',
      ...content,
      timing: preferences.timing,
      target: { kind: 'chat-thread', workspaceId: summary.workspaceId, threadId: summary.threadId },
    },
    preferences,
  ).catch(() => undefined);
}

/** Dispatches notification copy from the newest matching Agent snapshot after transcript enrichment. */
async function dispatchAgentStatusNotification(
  sessionId: string,
  generation: number,
  notificationSequence: number,
  activity: 'done' | 'waiting-input' | 'waiting-permission',
): Promise<void> {
  await applicationReady;
  const state = useAppStore.getState();
  const session = state.terminalSessions[sessionId];
  const agent = session?.agent;
  if (!session || !agent || agent.generation !== generation || agent.activity !== activity) return;
  const owner = state.projects.find(({ workspaces }) =>
    workspaces.some(({ id }) => id === session.workspaceId),
  );
  const workspace = owner?.workspaces.find(({ id }) => id === session.workspaceId);
  const labels = createAgentNotificationLabels(desktopI18n.getFixedT(state.locale));
  const content = buildAgentNotification({
    agent,
    projectName: owner?.project.name,
    workspaceName: workspace
      ? resolveNotificationWorkspaceName(workspace.branch, workspace.path, labels.workspace)
      : undefined,
    labels,
  });
  if (!content) return;
  const preferences = state.notificationPreferences;
  void dispatchConfiguredSystemNotification(
    {
      id: buildAgentNotificationId(session.id, agent.generation, notificationSequence, activity),
      category: 'agent-status',
      ...content,
      timing: preferences.timing,
      target: {
        kind: 'terminal-pane',
        workspaceId: session.workspaceId,
        tabId: session.tabId,
        paneId: session.paneId,
      },
    },
    preferences,
  ).catch(() => undefined);
}

/** Renews the background Provider lease only while this Renderer represents active user demand. */
function reportProviderBackgroundActivity(): void {
  const now = Date.now();
  void window.hearth.providers
    .reportBackgroundActivity({
      visible:
        document.visibilityState === 'visible' ||
        [...tabWindows.values()].some((host) => !host.document.hidden),
      focused:
        document.hasFocus() || [...tabWindows.values()].some((host) => host.document.hasFocus()),
      recentlyInteracted: now - lastProviderInteractionAt <= PROVIDER_RECENT_INTERACTION_MS,
      scope: 'provider-status',
      ttlMs: PROVIDER_ACTIVITY_TTL_MS,
      observedAt: new Date(now).toISOString(),
    })
    .catch(() => null);
}

for (const eventName of ['pointerdown', 'keydown'] as const) {
  window.addEventListener(
    eventName,
    () => {
      lastProviderInteractionAt = Date.now();
      reportProviderBackgroundActivity();
    },
    { passive: true },
  );
}
window.addEventListener('focus', reportProviderBackgroundActivity);
window.addEventListener('hearth-host-interaction', () => {
  lastProviderInteractionAt = Date.now();
  reportProviderBackgroundActivity();
});
document.addEventListener('visibilitychange', reportProviderBackgroundActivity);
setInterval(reportProviderBackgroundActivity, PROVIDER_ACTIVITY_REPORT_INTERVAL_MS);
reportProviderBackgroundActivity();

window.addEventListener('blur', () => {
  const state = useAppStore.getState();
  if (state.autoSaveMode === 'on-window-change') void state.saveDirtyWorkingCopies();
});

window.hearth.lifecycle.onBeforeClose((request) => {
  void useAppStore.getState().requestApplicationClose(request);
});
window.hearth.providers.onChanged((event) => useAppStore.getState().applyProviderChanged(event));
window.hearth.providers.onAccountUsageUpdated((event) =>
  useAppStore.getState().applyProviderAccountUsageUpdated(event),
);
window.hearth.chat.onUpdated((event) => useAppStore.getState().applyChatUpdated(event));
agentNavigation.setHistoryLoadPolicy((workspaceId) => {
  const state = useAppStore.getState();
  const project = state.projects.find((entry) =>
    entry.workspaces.some((workspace) => workspace.id === workspaceId),
  );
  const workspace = project?.workspaces.find((entry) => entry.id === workspaceId);
  if (!workspace) return false;
  const host = project?.hostBindings?.find((entry) => entry.id === workspace.bindingId)?.host;
  if (host?.kind !== 'ssh') return true;
  const selected =
    state.selectingWorkspaceId ??
    (state.application?.currentView === 'workspace'
      ? state.application.currentWorkspaceId
      : undefined);
  return workspaceId === selected;
});
useAppStore.subscribe((state, previous) => {
  if (
    state.projects !== previous.projects ||
    state.selectingWorkspaceId !== previous.selectingWorkspaceId ||
    state.application?.currentWorkspaceId !== previous.application?.currentWorkspaceId ||
    state.application?.currentView !== previous.application?.currentView
  )
    agentNavigation.resumeHistoryLoads();
});
window.hearth.sshTargets.onConnectionEvent((event) =>
  useSshWorkspaceState.getState().receive(event),
);
// Subscribe before hydration so a newer connection event always wins over its initial snapshot.
void window.hearth.sshTargets
  .connections()
  .then((states) => {
    for (const state of states)
      if (!useSshWorkspaceState.getState().connections[state.connectionProfileId])
        useSshWorkspaceState.getState().receive({ type: 'ssh.connection', state });
  })
  .catch(() => undefined);
window.hearth.onAgentNavigation((event) => {
  const previousByKey = new Map(
    workspaceAgentNavigationSummaries(useAgentNavigation.getState().workspaces).map((summary) => [
      agentKey(summary),
      summary,
    ]),
  );
  agentNavigation.receive(event);
  for (const change of event.event.changes) {
    if (change.operation === 'invalidate' && change.refreshChats)
      useAppStore.getState().invalidateWorkspaceChatSnapshots(change.workspaceId);
    if (change.operation !== 'upsert' || !change.active || change.summary.kind !== 'chat') continue;
    if (!isNotifiableChatActivity(change.summary.activity)) continue;
    const previous = previousByKey.get(agentKey(change.summary));
    if (previous?.activity === change.summary.activity) continue;
    void dispatchChatAgentStatusNotification(change.summary).catch(() => undefined);
  }
});
window.hearth.terminal.onEvent((event) => {
  const previous =
    event.type === 'terminal.sessionChanged'
      ? useAppStore.getState().terminalSessions[event.session.id]
      : undefined;
  useAppStore.getState().applyTerminalEvent(event);
  if (event.type !== 'terminal.sessionChanged') return;
  const existingTimer = pendingAgentCompletionNotifications.get(event.session.id);
  if ((!event.session.agent || event.session.agent.activity !== 'done') && existingTimer) {
    clearTimeout(existingTimer);
    pendingAgentCompletionNotifications.delete(event.session.id);
  }
  if (!event.session.agent || event.session.agent.replayed) return;
  const agent = event.session.agent;
  if (
    previous?.agent?.statusSequence === agent.statusSequence &&
    previous.agent.generation === agent.generation
  )
    return;
  const preferences = useAppStore.getState().notificationPreferences;
  const isPermission = agent.activity === 'waiting-permission';
  const isQuestion = agent.activity === 'waiting-input';
  if (agent.activity !== 'done' && !isPermission && !isQuestion) return;
  if (previous?.agent?.activity === agent.activity) return;
  if (
    (isPermission && !preferences.permissionEnabled) ||
    (isQuestion && !preferences.questionEnabled)
  )
    return;
  const activity = agent.activity as 'done' | 'waiting-input' | 'waiting-permission';
  if (activity === 'done') {
    if (existingTimer) clearTimeout(existingTimer);
    const timer = setTimeout(() => {
      pendingAgentCompletionNotifications.delete(event.session.id);
      void dispatchAgentStatusNotification(
        event.session.id,
        agent.generation,
        agent.statusSequence,
        activity,
      ).catch(() => undefined);
    }, AGENT_COMPLETION_NOTIFICATION_DELAY_MS);
    pendingAgentCompletionNotifications.set(event.session.id, timer);
    return;
  }
  void dispatchAgentStatusNotification(
    event.session.id,
    agent.generation,
    agent.statusSequence,
    activity,
  ).catch(() => undefined);
});
window.hearth.scripts.onRunsChanged((event) =>
  useAppStore.getState().applyScriptRunsChanged(event),
);
window.hearth.notifications.onActivated((target) => {
  const state = useAppStore.getState();
  if (target.kind === 'terminal-pane') {
    void state.activateTerminalPane(
      WorkspaceIdSchema.parse(target.workspaceId),
      target.tabId,
      target.paneId,
    );
    return;
  }
  const owner = state.projects.find(({ workspaces }) =>
    workspaces.some(({ id }) => id === target.workspaceId),
  );
  const workspace = owner?.workspaces.find(({ id }) => id === target.workspaceId);
  if (workspace) void state.openChatThread(workspace, ThreadIdSchema.parse(target.threadId));
});
void useAppStore
  .getState()
  .loadTerminalSessions()
  .catch(() => undefined);
window.hearth.files.onChanged((event) => {
  invalidateSourceControlData(event.workspaceId, event.overflow ? 'full' : 'files');
  invalidateFileExplorerGitData(event.workspaceId);
});
window.hearth.git.onChanged((event) => {
  invalidateFileExplorerGitData(event.workspaceId);
  if (event.origin === 'mutation') invalidateInactiveSourceControlData(event.workspaceId, 'full');
  else invalidateSourceControlData(event.workspaceId, 'full');
});
// Prune removed workspaces even when their Source Control panel is unmounted.
useAppStore.subscribe((state, previous) => {
  if (state.projects !== previous.projects) {
    const liveWorkspaces = new Set(
      state.projects.flatMap((project) => project.workspaces.map((workspace) => workspace.id)),
    );
    clearSourceControlData(liveWorkspaces);
    clearFileExplorerGitData(liveWorkspaces);
  }
});
window.hearth.lifecycle.onRuntimeRestart(() => {
  useAppStore.getState().restartChatSnapshots();
  void useAppStore.getState().restartWorkspaceAgentSummaries();
  clearSourceControlData();
  clearFileExplorerGitData();
  useAppStore.getState().resetTerminalSessions();
  useAppStore.getState().resetScriptRuns();
  void useAppStore
    .getState()
    .loadTerminalSessions()
    .catch(() => undefined);
  void useAppStore.getState().loadProviders();
});
/** Clears completion markers when Renderer navigation or native visibility reveals their pane. */
const clearVisibleAgentUnread = () => useAppStore.getState().clearVisibleAgentUnread();
window.addEventListener('focus', clearVisibleAgentUnread);
window.addEventListener('hearth-host-interaction', clearVisibleAgentUnread);
document.addEventListener('visibilitychange', clearVisibleAgentUnread);
useAppStore.subscribe((state, previous) => {
  if (
    state.activeView !== previous.activeView ||
    state.application !== previous.application ||
    state.workspaceSession !== previous.workspaceSession
  )
    state.clearVisibleAgentUnread();
});
window.hearth.providers.onMcpChanged(({ managedId, state, name }) => {
  if (state !== 'required') {
    toast.dismiss(`mcp-authorization-${managedId}`);
    return;
  }
  toast.error(desktopI18n.t('settings.mcp.authNeeded', { name: name ?? 'MCP' }), {
    id: `mcp-authorization-${managedId}`,
    action: {
      label: desktopI18n.t('settings.mcp.openSettings'),
      onClick: () => useAppStore.getState().openSettings('mcp'),
    },
  });
});
window.hearth.lifecycle.notifyReady();

const root = document.getElementById('root');

if (!root) {
  throw new Error('Renderer root element was not found.');
}

/** Mounts React only after the initial locale is ready, preventing a language flash. */
async function renderApplication(container: HTMLElement): Promise<void> {
  const preferredLanguages = await readPreferredLanguages(
    () => window.hearth.getPreferredSystemLanguages(),
    navigator.languages,
  );
  const locale = resolveLanguagePreference(
    useAppStore.getState().languagePreference,
    preferredLanguages,
  );
  await initializeI18n([locale]);
  await window.hearth.setLocale(locale).catch(() => null);
  useAppStore.getState().initializeLanguage(preferredLanguages, locale);

  createRoot(container).render(
    <StrictMode>
      <I18nextProvider i18n={desktopI18n}>
        <ThemeProvider>
          <ScrollbarProvider>
            <TooltipProvider>
              <App />
            </TooltipProvider>
          </ScrollbarProvider>
        </ThemeProvider>
      </I18nextProvider>
    </StrictMode>,
  );
  // Proxy startup stays outside the initial paint, including restored Chat sessions.
  requestAnimationFrame(() =>
    requestAnimationFrame(() => window.hearth.lifecycle.notifyPaintReady()),
  );
  scheduleGpuEffectWarmup();
}

// Native status events can arrive before React mounts; wait for the saved locale first.
const applicationReady = renderApplication(root);
// Replay buffered navigation events before deciding whether a startup notification is still valid.
const chatNotificationReady = applicationReady
  .then(() => agentNavigation.refresh())
  .catch(() => undefined);
