import { createRoot } from 'react-dom/client';
import { flushSync } from 'react-dom';
import { I18nextProvider } from 'react-i18next';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { SidebarSettingsActions } from '../src/renderer/features/app-updates/app-update-button';
import { AppUpdateSettings } from '../src/renderer/features/app-updates/app-update-settings';
import { useAppUpdates } from '../src/renderer/features/app-updates/app-update-state';
import { desktopI18n, initializeI18n } from '../src/renderer/i18n';
import type { AppUpdateSnapshot } from '@hearth/contracts';
import '../src/renderer/index.css';

window.addEventListener('error', (event) =>
  console.log(`APP_UPDATES:FAIL ${event.error?.stack ?? event.message}`),
);
let downloads = 0,
  installs = 0,
  settings = 0;
Object.assign(window, {
  hearth: {
    updates: {
      download: async () => {
        downloads++;
      },
      install: async () => {
        installs++;
      },
      check: async () => {},
    },
  },
});
const snapshot: AppUpdateSnapshot = {
  sequence: 1,
  currentVersion: '0.2.0',
  mode: 'automatic',
  phase: 'available',
  version: '0.3.0',
  releaseUrl: 'https://github.com/JonZhang3/hearth/releases/tag/v0.3.0',
  progress: null,
  error: null,
  lastCheckedAt: null,
};
function assert(value: unknown, message: string): asserts value {
  if (!value) throw new Error(message);
}
function update(patch: Partial<AppUpdateSnapshot>) {
  flushSync(() => useAppUpdates.setState({ snapshot: { ...snapshot, ...patch } }));
}
function button() {
  return document.querySelector<HTMLButtonElement>('[data-app-update-phase]')!;
}
function geometry() {
  assert(button(), `Missing update button: ${document.body.textContent}`);
  const { x, y, width, height } = button().getBoundingClientRect();
  return [x, y, width, height];
}
async function run() {
  await initializeI18n(['zh-CN']);
  const root = createRoot(document.getElementById('root')!);
  update({});
  flushSync(() =>
    root.render(
      <I18nextProvider i18n={desktopI18n}>
        <TooltipProvider delayDuration={0}>
          <div className="m-8 w-64">
            <SidebarSettingsActions
              onOpenSettings={() => {
                settings++;
              }}
            />
          </div>
          <div className="m-8 max-w-2xl">
            <AppUpdateSettings />
          </div>
        </TooltipProvider>
      </I18nextProvider>,
    ),
  );
  const initial = geometry();
  assert(initial[2] === 32 && initial[3] === 32, 'Update button must be 32px');
  button().click();
  assert(
    downloads === 1 && installs === 0 && settings === 0,
    'Update click must download directly',
  );
  const settingsButton = document.querySelector<HTMLButtonElement>('button')!;
  settingsButton.click();
  assert(settings === 1 && downloads === 1, 'Settings must have its own hit target');
  for (const phase of ['downloading', 'preparing', 'ready', 'installing', 'error'] as const) {
    update({
      phase,
      progress:
        phase === 'downloading'
          ? { percent: 42, total: 1000, transferred: 420, bytesPerSecond: 100 }
          : null,
      error:
        phase === 'error'
          ? { code: 'download', message: 'Disconnected', retryAction: 'download' }
          : null,
    });
    assert(JSON.stringify(geometry()) === JSON.stringify(initial), `${phase} moved the button`);
    button().focus();
    assert(document.activeElement === button(), `${phase} lost keyboard focusability`);
    if (phase === 'downloading') {
      assert(
        button().querySelector('[role="progressbar"]')?.getAttribute('aria-valuenow') === '42',
        'Progress must expose actual percentage',
      );
      assert(button().textContent?.trim() === '42%', 'Progress must display its percentage');
      const ring = button().querySelector('[role="progressbar"]')!.getBoundingClientRect();
      const bounds = button().getBoundingClientRect();
      assert(
        Math.abs(ring.x + ring.width / 2 - bounds.x - bounds.width / 2) < 0.5 &&
          Math.abs(ring.y + ring.height / 2 - bounds.y - bounds.height / 2) < 0.5,
        'Progress ring must be centered inside the button',
      );
      button().click();
      assert(downloads === 1, 'Repeated download clicks must be ignored');
    }
    if (phase === 'ready') {
      button().click();
      assert(installs === 1, 'Ready button must request installation');
    }
    if (phase === 'error') {
      button().click();
      assert(downloads === 2, 'Failure button must retry download');
    }
  }
  update({ phase: 'up-to-date', version: null });
  assert(!button(), 'No update button when already current');
  const settingsBounds = settingsButton.getBoundingClientRect();
  const rowBounds = settingsButton.parentElement!.getBoundingClientRect();
  assert(
    settingsBounds.width === rowBounds.width,
    'Settings must fill the row when no update is available',
  );
  update({ phase: 'ready' });
  document.documentElement.style.setProperty('--ui-font-size', '16px');
  assert(
    JSON.stringify(geometry()) === JSON.stringify(initial),
    'Font preference moved the update button',
  );
  update({
    phase: 'downloading',
    progress: {
      percent: 42,
      total: 100_000_000,
      transferred: 42_000_000,
      bytesPerSecond: 2_000_000,
    },
  });
  console.log(
    'APP_UPDATES:PASS direct download, independent settings, progress, retry, ready action and stable geometry',
  );
}
void run().catch((error) => console.log(`APP_UPDATES:FAIL ${error.stack ?? error}`));
