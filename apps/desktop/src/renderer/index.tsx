import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { I18nextProvider } from 'react-i18next';
import { TooltipProvider } from '@hearth/ui/components/tooltip';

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
window.hearth.files.onChanged((event) => invalidateSourceControlData(event.workspaceId, event.overflow ? 'full' : 'files'));
window.hearth.git.onChanged((event) => {
  if (event.origin === 'mutation') invalidateInactiveSourceControlData(event.workspaceId, 'full');
  else invalidateSourceControlData(event.workspaceId, 'full');
});
// Prune removed workspaces even when their Source Control panel is unmounted.
useAppStore.subscribe((state, previous) => {
  if (state.projects !== previous.projects) clearSourceControlData(new Set(state.projects.flatMap((project) => project.workspaces.map((workspace) => workspace.id))));
});
window.hearth.lifecycle.onRuntimeRestart(() => clearSourceControlData());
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
