import '../src/renderer/index.css';
import { createRoot } from 'react-dom/client';
import type { PowerStatus, PowerPreferencesPatch } from '@hearth/contracts';
import { initializeI18n, desktopI18n } from '../src/renderer/i18n';
import { SettingsSectionPanel } from '../src/renderer/features/settings/settings-section';
import { PowerSettings } from '../src/renderer/features/settings/power-settings';

let status: PowerStatus = {
  revision: 0,
  platform: 'linux',
  workingAgentCount: 0,
  preferences: { preventSleep: false, keepAwakeOnLidClose: false },
  sleep: { state: 'off', error: null },
  lid: { state: 'off', error: null },
};
let failure = new URLSearchParams(location.search).has('fail-load');
const listeners = new Set<(status: PowerStatus) => void>();
const publish = () => {
  status = { ...status, revision: status.revision + 1 };
  for (const listener of listeners) listener(structuredClone(status));
};
Object.defineProperty(window, 'hearth', {
  configurable: true,
  value: {
    power: {
      get: async () => {
        if (failure) throw new Error('read failed');
        return structuredClone(status);
      },
      update: async (patch: PowerPreferencesPatch) => {
        if (failure) throw new Error('write failed');
        status.preferences = { ...status.preferences, ...patch };
        status.sleep = { state: status.preferences.preventSleep ? 'waiting' : 'off', error: null };
        status.lid = {
          state:
            status.preferences.preventSleep && status.preferences.keepAwakeOnLidClose
              ? 'waiting'
              : 'off',
          error: null,
        };
        publish();
        return structuredClone(status);
      },
      onChanged: (listener: (value: PowerStatus) => void) => {
        listeners.add(listener);
        return () => listeners.delete(listener);
      },
    },
  },
});
Object.assign(window, {
  powerFixture: {
    platform: (platform: PowerStatus['platform']) => {
      status.platform = platform;
      publish();
    },
    fail: (value: boolean) => {
      failure = value;
    },
    status: () => structuredClone(status),
    language: (locale: string) => desktopI18n.changeLanguage(locale),
  },
});
await initializeI18n(['zh-CN']);
await desktopI18n.changeLanguage('zh-CN');
createRoot(document.getElementById('root')!).render(
  <main className="settings-ui-font-size min-h-screen bg-background p-8 text-foreground">
    <div className="mx-auto max-w-3xl">
      <SettingsSectionPanel>
        <PowerSettings />
      </SettingsSectionPanel>
    </div>
  </main>,
);
