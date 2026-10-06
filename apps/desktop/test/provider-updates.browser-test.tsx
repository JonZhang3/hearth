import '../src/renderer/index.css';
import { flushSync } from 'react-dom';
import { createRoot } from 'react-dom/client';
import type { ProviderKind, ProviderSettingsEntry } from '@hearth/contracts';
import { ProviderUpdatesNotice } from '../src/renderer/features/shell/provider-updates-notice';
import { useAppStore } from '../src/renderer/store/app-store';
import { initializeI18n, desktopI18n } from '../src/renderer/i18n';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { Button } from '@hearth/ui/components/button';

const wait = (ms = 30) => new Promise((resolve) => setTimeout(resolve, ms));
function assert(condition: unknown, message: string): asserts condition {
  if (!condition) throw new Error(message);
}
async function until(predicate: () => boolean) {
  const deadline = Date.now() + 5000;
  while (!predicate()) {
    if (Date.now() > deadline) throw new Error('Provider UI timeout');
    await wait();
  }
}
function entry(kind: ProviderKind, displayName: string, direct = true): ProviderSettingsEntry {
  return {
    config: { instanceId: kind, kind, enabled: true, displayName },
    snapshot: { installed: true, version: '1.0.0' },
    maintenance: {
      updateAvailable: true,
      latestVersion: '2.0.0',
      methods: [{ id: 'native', actions: ['update'], direct }],
      checking: false,
    },
  } as ProviderSettingsEntry;
}

async function run() {
  await initializeI18n(['en']);
  await desktopI18n.changeLanguage('en');
  const providers = [
    entry('codex', 'Codex'),
    entry('claude', 'Claude Code'),
    entry('opencode', 'OpenCode', false),
  ];
  const calls: string[] = [];
  let complete: ((value: object | null) => void) | undefined;
  Object.defineProperty(window, 'hearth', {
    configurable: true,
    value: {
      providers: {
        maintain: (input: { instanceId: string }) => {
          calls.push(input.instanceId);
          return new Promise<object | null>((resolve) => {
            complete = resolve;
          });
        },
        refresh: async (id: string) => {
          const provider = providers.find((item) => item.config.instanceId === id)!;
          provider.maintenance = { ...provider.maintenance, updateAvailable: false };
          provider.snapshot = { ...provider.snapshot!, version: '2.0.0' };
          return [...providers];
        },
      },
    },
  });
  useAppStore.setState({
    providerEntries: [],
    providerMaintainingIds: [],
    providersUpdatingAll: false,
  });
  const root = createRoot(document.getElementById('root')!);
  flushSync(() =>
    root.render(
      <TooltipProvider>
        <div className="flex h-screen bg-background text-foreground">
          <aside id="fixture-sidebar" className="flex w-[260px] shrink-0 flex-col bg-sidebar p-2">
            <div className="flex-1 px-2 py-3">Hearth</div>
            <div className="flex flex-col gap-2">
              <ProviderUpdatesNotice />
              <Button variant="ghost" className="justify-start font-normal">
                Settings
              </Button>
            </div>
          </aside>
          <main className="flex-1 p-8">Provider updates verification</main>
        </div>
      </TooltipProvider>,
    ),
  );
  assert(!document.querySelector('[data-provider-updates]'), 'Empty notice must be hidden');
  flushSync(() => useAppStore.setState({ providerEntries: providers }));
  const trigger = () =>
    document.querySelector<HTMLButtonElement>(
      '[data-provider-updates] [data-slot="collapsible-trigger"]',
    )!;
  assert(trigger().getAttribute('aria-expanded') === 'false', 'Notice must start collapsed');
  assert(
    trigger().querySelectorAll('span.inline-flex').length === 3,
    'Collapsed Provider icons missing',
  );
  trigger().focus();
  trigger().click();
  await until(() => document.querySelectorAll('[data-provider-update]').length === 3);
  const rowButton = (id: string) =>
    document.querySelector<HTMLButtonElement>(`[data-provider-update="${id}"] button`)!;
  flushSync(() =>
    useAppStore.setState({ providerMaintainingIds: [providers[0]!.config.instanceId] }),
  );
  assert(
    rowButton('codex').disabled && rowButton('codex').getAttribute('aria-busy') === 'true',
    'Global maintenance state must drive row loading',
  );
  assert(
    Boolean(rowButton('codex').querySelector('[data-slot="spinner"]')),
    'Loading spinner missing',
  );
  flushSync(() => useAppStore.setState({ providerMaintainingIds: [] }));
  rowButton('codex').click();
  await until(() => calls.length === 1);
  assert(
    calls[0] === 'codex' &&
      useAppStore.getState().providerMaintainingIds.includes(providers[0]!.config.instanceId),
    'Individual update must use shared action',
  );
  complete!(null);
  await until(() => !useAppStore.getState().providerMaintainingIds.length);
  const all = [
    ...document.querySelectorAll<HTMLButtonElement>('[data-provider-updates] button'),
  ].find((button) => button.textContent?.includes('Update all'))!;
  all.click();
  await until(() => calls.length === 2);
  assert(
    useAppStore.getState().providersUpdatingAll && rowButton('claude').disabled,
    'Batch loading must be global',
  );
  complete!({});
  await until(() => calls.length === 3);
  assert(calls[2] === 'claude', 'Batch must update the second direct Provider serially');
  complete!({});
  await until(() => !useAppStore.getState().providersUpdatingAll);
  assert(
    !document.querySelector('[data-provider-update="codex"]'),
    'Updated Provider must disappear',
  );
  assert(calls.length === 3, 'Manual Provider must not be executed automatically');
  rowButton('opencode').click();
  assert(
    useAppStore.getState().settingsSection === 'providers' &&
      useAppStore.getState().activeView === 'settings',
    'Manual update must open Provider Settings',
  );

  // Restore representative updates for theme, font-size and narrow-sidebar visual verification.
  for (const provider of providers) {
    provider.maintenance = { ...provider.maintenance, updateAvailable: true };
    provider.snapshot = { ...provider.snapshot!, version: '1.0.0' };
  }
  flushSync(() => useAppStore.setState({ providerEntries: [...providers] }));
  const sidebar = document.getElementById('fixture-sidebar')!;
  for (const dark of [false, true]) {
    document.documentElement.classList.toggle('dark', dark);
    for (const fontSize of [11, 16]) {
      document.documentElement.style.setProperty('--ui-font-size', `${fontSize}px`);
      for (const width of [180, 320]) {
        sidebar.style.width = `${width}px`;
        await wait();
        const notice = document.querySelector<HTMLElement>('[data-provider-updates]')!;
        assert(
          getComputedStyle(notice).fontSize === `${fontSize}px`,
          'Notice must follow UI font size',
        );
        assert(notice.scrollWidth <= notice.clientWidth, 'Notice overflowed at narrow width');
      }
    }
  }
  await desktopI18n.changeLanguage('zh-CN');
  document.documentElement.style.setProperty('--ui-font-size', '14px');
  sidebar.style.width = '260px';
  await wait();
  assert(
    document.querySelector('[data-provider-updates]')?.textContent?.includes('更新全部'),
    'Translated update-all action missing',
  );
  console.log('PROVIDER_UPDATES_UI: READY');
}
void run().catch((error) => console.error(`PROVIDER_UPDATES_UI: FAIL ${error.stack ?? error}`));
