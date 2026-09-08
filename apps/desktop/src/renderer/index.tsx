import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { I18nextProvider } from 'react-i18next';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { WorkspaceIdSchema } from '@hearth/contracts';

import { App } from './App';
import { clearSourceControlData, invalidateInactiveSourceControlData, invalidateSourceControlData } from './features/source-control/source-control-data';
import './index.css';
import { ThemeProvider } from './theme/theme-provider';
import { ScrollbarProvider } from './theme/scrollbar-provider';
import { desktopI18n, initializeI18n, readPreferredLanguages } from './i18n';
import { resolveLanguagePreference, useAppStore } from './store/app-store';

useAppStore.getState().initializeTheme();
useAppStore.getState().initializeTypography();

const PROVIDER_ACTIVITY_REPORT_INTERVAL_MS = 25_000;
const PROVIDER_ACTIVITY_TTL_MS = 45_000;
const PROVIDER_RECENT_INTERACTION_MS = 45_000;
let lastProviderInteractionAt = Date.now();

/** Renews the background Provider lease only while this Renderer represents active user demand. */
function reportProviderBackgroundActivity(): void {
  const now = Date.now();
  void window.hearth.providers.reportBackgroundActivity({
    visible: document.visibilityState === 'visible',
    focused: document.hasFocus(),
    recentlyInteracted: now - lastProviderInteractionAt <= PROVIDER_RECENT_INTERACTION_MS,
    scope: 'provider-status',
    ttlMs: PROVIDER_ACTIVITY_TTL_MS,
    observedAt: new Date(now).toISOString(),
  }).catch(() => null);
}

for (const eventName of ['pointerdown', 'keydown'] as const) {
  window.addEventListener(eventName, () => {
    lastProviderInteractionAt = Date.now();
    reportProviderBackgroundActivity();
  }, { passive: true });
}
window.addEventListener('focus', reportProviderBackgroundActivity);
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
window.hearth.chat.onUpdated((event) => useAppStore.getState().applyChatUpdated(event));
window.hearth.terminal.onEvent((event) => {
  const previous = event.type === 'terminal.sessionChanged'
    ? useAppStore.getState().terminalSessions[event.session.id]
    : undefined;
  useAppStore.getState().applyTerminalEvent(event);
  if (event.type !== 'terminal.sessionChanged' || !event.session.agent || event.session.agent.replayed) return;
  const agent = event.session.agent;
  if (previous?.agent?.statusSequence === agent.statusSequence && previous.agent.generation === agent.generation) return;
  const preferences = useAppStore.getState().notificationPreferences;
  const isPermission = agent.activity === 'waiting-permission';
  const isQuestion = agent.activity === 'waiting-input';
  if (agent.activity !== 'done' && !isPermission && !isQuestion) return;
  if (previous?.agent?.activity === agent.activity) return;
  if ((isPermission && !preferences.permissionEnabled) || (isQuestion && !preferences.questionEnabled)) return;
  const provider = agent.kind === 'claude' ? 'Claude Code' : agent.kind === 'opencode' ? 'OpenCode' : agent.kind === 'pi' ? 'Pi' : 'Codex';
  const workspace = useAppStore.getState().projects.flatMap(({ workspaces }) => workspaces).find(({ id }) => id === event.session.workspaceId);
  const bodyKey = agent.activity === 'done' ? 'notifications.agent.done' : isPermission ? 'notifications.agent.permission' : 'notifications.agent.question';
  void window.hearth.notifications.dispatch({
    id: `${event.session.id}:${agent.generation}:${agent.statusSequence}:${agent.activity}`,
    category: 'agent-status',
    title: `${provider} · ${workspace?.branch ?? desktopI18n.t('notifications.agent.workspace')}`,
    body: desktopI18n.t(bodyKey),
    timing: preferences.timing,
    target: {
      kind: 'terminal-pane',
      workspaceId: event.session.workspaceId,
      tabId: event.session.tabId,
      paneId: event.session.paneId,
    },
  }).catch(() => undefined);
});
window.hearth.notifications.onActivated((target) => {
  if (target.kind === 'terminal-pane') void useAppStore.getState().activateTerminalPane(WorkspaceIdSchema.parse(target.workspaceId), target.tabId, target.paneId);
});
void useAppStore.getState().loadTerminalSessions().catch(() => undefined);
window.hearth.files.onChanged((event) => invalidateSourceControlData(event.workspaceId, event.overflow ? 'full' : 'files'));
window.hearth.git.onChanged((event) => {
  if (event.origin === 'mutation') invalidateInactiveSourceControlData(event.workspaceId, 'full');
  else invalidateSourceControlData(event.workspaceId, 'full');
});
// Prune removed workspaces even when their Source Control panel is unmounted.
useAppStore.subscribe((state, previous) => {
  if (state.projects !== previous.projects) clearSourceControlData(new Set(state.projects.flatMap((project) => project.workspaces.map((workspace) => workspace.id))));
});
window.hearth.lifecycle.onRuntimeRestart(() => {
  clearSourceControlData();
  useAppStore.getState().resetTerminalSessions();
  void useAppStore.getState().loadTerminalSessions().catch(() => undefined);
});
/** Clears completion markers when Renderer navigation or native visibility reveals their pane. */
const clearVisibleAgentUnread = () => useAppStore.getState().clearVisibleAgentUnread();
window.addEventListener('focus', clearVisibleAgentUnread);
document.addEventListener('visibilitychange', clearVisibleAgentUnread);
useAppStore.subscribe((state, previous) => {
  if (
    state.activeView !== previous.activeView
    || state.application !== previous.application
    || state.workspaceSession !== previous.workspaceSession
  ) state.clearVisibleAgentUnread();
});
window.hearth.lifecycle.notifyReady();

const root = document.getElementById('root');

if (!root) {
  throw new Error('Renderer root element was not found.');
}

/** Mounts React only after the initial locale is ready, preventing a language flash. */
async function renderApplication(container: HTMLElement): Promise<void> {
  const [preferredLanguages, systemScrollbarVisibility] = await Promise.all([
    readPreferredLanguages(() => window.hearth.getPreferredSystemLanguages(), navigator.languages),
    window.hearth.system.getScrollbarVisibility().catch(() => 'transient' as const),
  ]);
  const locale = resolveLanguagePreference(useAppStore.getState().languagePreference, preferredLanguages);
  await initializeI18n([locale]);
  await window.hearth.setLocale(locale).catch(() => null);
  useAppStore.getState().initializeLanguage(preferredLanguages, locale);
  useAppStore.getState().initializeScrollbarPreference(systemScrollbarVisibility);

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
}

void renderApplication(root);
