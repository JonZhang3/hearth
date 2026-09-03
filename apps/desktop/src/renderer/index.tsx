import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { I18nextProvider } from 'react-i18next';
import { TooltipProvider } from '@hearth/ui/components/tooltip';

import { App } from './App';
import './index.css';
import { ThemeProvider } from './theme/theme-provider';
import { ScrollbarProvider } from './theme/scrollbar-provider';
import { desktopI18n, initializeI18n, readPreferredLanguages } from './i18n';
import { resolveLanguagePreference, useAppStore } from './store/app-store';

useAppStore.getState().initializeTheme();
useAppStore.getState().initializeTypography();

window.addEventListener('blur', () => {
  const state = useAppStore.getState();
  if (state.autoSaveMode === 'on-window-change') void state.saveDirtyWorkingCopies();
});

window.hearth.lifecycle.onBeforeClose((request) => {
  void useAppStore.getState().requestApplicationClose(request);
});
window.hearth.providers.onChanged((event) => useAppStore.getState().applyProviderChanged(event));
window.hearth.chat.onUpdated((event) => useAppStore.getState().applyChatUpdated(event));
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
