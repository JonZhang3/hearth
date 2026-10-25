import '../src/renderer/index.css';
import { flushSync } from 'react-dom';
import { createRoot } from 'react-dom/client';
import {
  ProviderApplicationSettingsSchema,
  ProviderSettingsEntrySchema,
  type ProviderApplicationSettingsPatch,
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
      throw new Error('Title settings timed out: ' + document.body.textContent);
    await new Promise((resolve) => setTimeout(resolve, 30));
  }
}
const entries = ['codex', 'claude'].map((kind) =>
  ProviderSettingsEntrySchema.parse({
    config: {
      instanceId: kind,
      kind,
      displayName: kind,
      enabled: true,
      binaryPath: kind,
      environmentBindings: [],
    },
    snapshot: {
      instanceId: kind,
      kind,
      displayName: kind,
      status: 'ready',
      installed: true,
      auth: { status: 'authenticated' },
      version: '1',
      models: [
        {
          id: 'small',
          name: kind + ' Small',
          isDefault: true,
          reasoningEfforts: ['low', 'high'],
          defaultReasoningEffort: 'low',
          serviceTiers: [],
          availability: 'available',
        },
      ],
      capabilities: { provider: kind, resume: true, features: [] },
      checkedAt: new Date(0).toISOString(),
    },
    terminalLaunchable: true,
    isDefault: true,
    maintenance: { methods: [], latestVersion: null, updateAvailable: false, checking: false },
  }),
);
let settings = ProviderApplicationSettingsSchema.parse({});
const saved: ProviderApplicationSettingsPatch[] = [];
async function run() {
  await initializeI18n(['zh-CN']);
  await desktopI18n.changeLanguage('zh-CN');
  useAppStore.setState({
    providerEntries: entries,
    providersLoading: false,
    providerApplicationSettings: settings,
    updateProviderApplicationSettings: async (patch) => {
      saved.push(patch);
      settings = ProviderApplicationSettingsSchema.parse({ ...settings, ...patch });
      useAppStore.setState({ providerApplicationSettings: settings });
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
  const label = desktopI18n.t('settings.providers.chatTitleModel');
  const defaultLabel = desktopI18n.t('settings.providers.chatTitleModelDefault');
  const trigger = () =>
    document.querySelector<HTMLButtonElement>('#provider-chat-title-model button')!;
  assert(trigger()?.textContent?.includes(defaultLabel), 'Default title model must be visible');
  const adjacent = document
    .querySelector('#provider-default-chat-model button')!
    .getBoundingClientRect();
  const bounds = trigger().getBoundingClientRect();
  assert(
    bounds.width === adjacent.width && bounds.x === adjacent.x,
    'Settings controls must align',
  );
  trigger().click();
  await until(() => document.querySelectorAll('button[aria-label="' + label + '"]').length === 2);
  const initialRows = [...document.querySelectorAll<HTMLButtonElement>('[role="dialog"] button')];
  assert(
    initialRows.filter((row) => row.textContent === defaultLabel).length === 1,
    'Default label must appear only once in the popover',
  );
  assert(initialRows.length === 2, 'Default popover must have two clear actions');
  const [defaultBounds, chooseBounds] = initialRows.map((row) => row.getBoundingClientRect());
  assert(
    defaultBounds!.x === chooseBounds!.x &&
      defaultBounds!.width === chooseBounds!.width &&
      defaultBounds!.height === chooseBounds!.height,
    'Default actions must share row geometry',
  );
  [...document.querySelectorAll<HTMLButtonElement>('button[aria-label="' + label + '"]')]
    .at(-1)!
    .click();
  await until(() => Boolean(document.querySelector('#picker-provider-listbox')));
  const providers = document.querySelector('#picker-provider-listbox')!;
  providers.dispatchEvent(new KeyboardEvent('keydown', { key: 'End', bubbles: true }));
  await until(() => providers.getAttribute('aria-activedescendant')?.endsWith('-1') === true);
  providers.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
  await until(() => Boolean(document.querySelector('#picker-model-listbox')));
  const models = document.querySelector('#picker-model-listbox')!;
  models.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
  await until(() => settings.chatTitleModel?.instanceId === 'claude');
  assert(settings.chatTitleModel?.model === 'small', 'Cross-Provider selection must persist');
  await until(() =>
    Boolean([...document.querySelectorAll('button')].find((b) => b.textContent === defaultLabel)),
  );
  [...document.querySelectorAll<HTMLButtonElement>('button')]
    .find((b) => b.textContent === defaultLabel)!
    .click();
  await until(() => settings.chatTitleModel === null);
  assert(saved.length === 2, 'Selecting and resetting must write exactly once each');
  // Model removal must remain visible and resetting must work with an empty catalog.
  settings = ProviderApplicationSettingsSchema.parse({
    ...settings,
    chatTitleModel: { instanceId: 'removed', model: 'old-model' },
  });
  flushSync(() =>
    useAppStore.setState({ providerEntries: [], providerApplicationSettings: settings }),
  );
  assert(
    trigger().textContent?.includes('old-model'),
    'Unavailable model must remain identifiable',
  );
  trigger().click();
  await until(() =>
    Boolean([...document.querySelectorAll('button')].find((b) => b.textContent === defaultLabel)),
  );
  [...document.querySelectorAll<HTMLButtonElement>('button')]
    .find((b) => b.textContent === defaultLabel)!
    .click();
  await until(() => settings.chatTitleModel === null);
  flushSync(() => useAppStore.setState({ providerEntries: entries }));
  await until(() => !document.querySelector('[role=dialog]'));
  await desktopI18n.changeLanguage('en');
  trigger().click();
  await until(() => Boolean(document.querySelector('[role="dialog"]')));
  await new Promise((resolve) => setTimeout(resolve, 600));
  console.log(
    'CHAT_TITLE_SETTINGS:PASS aligned settings, keyboard cross-Provider selection, reset, unavailable model',
  );
}
void run().catch((error) => console.error('CHAT_TITLE_SETTINGS:FAIL ' + String(error)));
