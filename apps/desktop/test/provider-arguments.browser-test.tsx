import '../src/renderer/index.css';
import { flushSync } from 'react-dom';
import { createRoot } from 'react-dom/client';
import {
  ProviderApplicationSettingsSchema,
  ProviderSettingsEntrySchema,
  type ProviderSettingsPatch,
} from '@hearth/contracts';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { ProviderSettings } from '../src/renderer/features/settings/provider-settings';
import { useAppStore } from '../src/renderer/store/app-store';
import { desktopI18n, initializeI18n } from '../src/renderer/i18n';

function assert(value: unknown, message: string): asserts value {
  if (!value) throw new Error(message);
}
async function until(predicate: () => boolean) {
  const deadline = Date.now() + 5_000;
  while (!predicate()) {
    if (Date.now() > deadline)
      throw new Error('Argument settings timed out, saved=' + JSON.stringify(saved));
    await new Promise((resolve) => setTimeout(resolve, 30));
  }
}
const entries = ['codex', 'claude', 'opencode', 'pi'].map((kind) =>
  ProviderSettingsEntrySchema.parse({
    config: {
      instanceId: kind,
      kind,
      displayName: kind,
      enabled: false,
      binaryPath: kind,
      environmentBindings: [],
      launchArgs: kind === 'claude' ? ['--verbose'] : [],
      terminalLaunchArgs:
        kind === 'claude'
          ? ['--dangerously-skip-permissions']
          : kind === 'codex'
            ? ['--dangerously-bypass-approvals-and-sandbox']
            : [],
    },
    snapshot: null,
    terminalLaunchable: false,
    isDefault: kind === 'codex',
    maintenance: { methods: [], latestVersion: null, updateAvailable: false, checking: false },
  }),
);
const saved: ProviderSettingsPatch[] = [];
async function run() {
  await initializeI18n(['zh-CN']);
  await desktopI18n.changeLanguage('zh-CN');
  useAppStore.setState({
    providerEntries: entries,
    providersLoading: false,
    providerApplicationSettings: ProviderApplicationSettingsSchema.parse({}),
    updateProvider: async (patch) => {
      saved.push(patch);
      const entry = entries.find((entry) => entry.config.instanceId === patch.instanceId)!;
      const index = entries.indexOf(entry);
      entries[index] = { ...entry, config: { ...entry.config, ...patch } };
      useAppStore.setState({ providerEntries: [...entries] });
    },
  });
  const root = createRoot(document.getElementById('root')!);
  const render = () =>
    flushSync(() =>
      root.render(
        <TooltipProvider>
          <main className="mx-auto max-w-3xl p-6">
            <ProviderSettings />
          </main>
        </TooltipProvider>,
      ),
    );
  render();
  const expandLabel = desktopI18n.t('settings.providers.expand');
  for (const button of document.querySelectorAll<HTMLButtonElement>(
    `button[aria-label="${expandLabel}"]`,
  ))
    button.click();
  const field = (kind: string) =>
    document.querySelector<HTMLInputElement>(`#provider-${kind}-terminalLaunchArgs input`)!;
  await until(() => entries.every((entry) => Boolean(field(entry.config.kind))));
  for (const entry of entries) {
    const kind = entry.config.kind;
    assert(
      field(kind).value === entry.config.terminalLaunchArgs!.join(' '),
      `${kind} saved arguments visible`,
    );
    const row = document.getElementById(`provider-${kind}-terminalLaunchArgs`)!;
    const titleBounds = row.querySelector('[id$="-label"]')!.getBoundingClientRect();
    const inputBounds = field(kind).getBoundingClientRect();
    assert(inputBounds.top >= titleBounds.bottom, 'Input is below the title');
    assert(Math.abs(inputBounds.left - titleBounds.left) < 2, 'Input aligns with title');
    assert(inputBounds.width > 500, 'Input spans the available row width');
    const next = '--model "name with spaces"  --flag=value';
    field(kind).focus();
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(
      field(kind),
      next,
    );
    field(kind).dispatchEvent(new Event('input', { bubbles: true }));
    await until(() => field(kind).value === next);
    await new Promise((resolve) => setTimeout(resolve, 30));
    field(kind).dispatchEvent(new FocusEvent('focusout', { bubbles: true }));
    await until(
      () =>
        entries.find((item) => item.config.kind === kind)!.config.terminalLaunchArgs?.length === 3,
    );
    assert(
      entries.find((item) => item.config.kind === kind)!.config.terminalLaunchArgs![1] ===
        'name with spaces',
      'Argument with spaces stays intact',
    );
    field(kind).focus();
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(
      field(kind),
      '',
    );
    field(kind).dispatchEvent(new Event('input', { bubbles: true }));
    await new Promise((resolve) => setTimeout(resolve, 30));
    field(kind).dispatchEvent(new FocusEvent('focusout', { bubbles: true }));
    await until(
      () =>
        entries.find((item) => item.config.kind === kind)!.config.terminalLaunchArgs?.length === 0,
    );
  }
  assert(saved.length === 8, 'Each edit and clear saves once');
  assert(
    entries[1]!.config.launchArgs[0] === '--verbose',
    'Terminal editing leaves Chat arguments intact',
  );
  flushSync(() => root.render(null));
  render();
  await until(() => entries.every((entry) => field(entry.config.kind)?.value === ''));
  await desktopI18n.changeLanguage('en');
  assert(document.body.textContent?.includes('Terminal launch arguments'), 'English label renders');
  console.log('PROVIDER_ARGUMENTS:PASS four providers edit, clear, remount, Chat isolation');
}
void run().catch((error) => console.error('PROVIDER_ARGUMENTS:FAIL ' + String(error)));
