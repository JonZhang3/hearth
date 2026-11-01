import '../src/renderer/index.css';
import { createRoot } from 'react-dom/client';
import { lazy, Suspense, useState } from 'react';
import { AppViewSurfaces } from '../src/renderer/app-view-surfaces';
import { flushSync } from 'react-dom';
import type { ProviderSkillInventory } from '@hearth/contracts';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import {
  loadSettingsPage,
  scheduleSettingsPreload,
} from '../src/renderer/features/settings/settings-loader';
import { loadSettingsSkillInventory } from '../src/renderer/features/settings/settings-skill-inventory';
import { useAppStore } from '../src/renderer/store/app-store';
import { initializeI18n } from '../src/renderer/i18n';

const wait = () => new Promise((resolve) => setTimeout(resolve, 30));
function assert(value: unknown, message: string): asserts value {
  if (!value) throw new Error(message);
}
async function until(check: () => unknown, message: string) {
  const deadline = Date.now() + 10_000;
  while (!check()) {
    if (Date.now() > deadline) throw new Error(message);
    await wait();
  }
}
async function run() {
  await initializeI18n(['en']);
  let scans = 0;
  let resolveSkills!: (value: ProviderSkillInventory) => void;
  let rejectSkills!: (error: Error) => void;
  Object.defineProperty(window, 'hearth', {
    configurable: true,
    value: {
      getPlatform: () => 'darwin',
      power: { get: () => new Promise(() => {}), onChanged: () => () => {} },
      providers: {
        listSkills: () => {
          scans++;
          return new Promise<ProviderSkillInventory>((resolve, reject) => {
            resolveSkills = resolve;
            rejectSkills = reject;
          });
        },
      },
    },
  });
  const idle = new Map<number, IdleRequestCallback>();
  let idleId = 0;
  window.requestIdleCallback = (callback) => {
    idle.set(++idleId, callback);
    return idleId;
  };
  window.cancelIdleCallback = (id) => {
    idle.delete(id);
  };
  const flushIdle = () => {
    const callbacks = [...idle.values()];
    idle.clear();
    callbacks.forEach((callback) => callback({ didTimeout: false, timeRemaining: () => 50 }));
  };
  const cancel = scheduleSettingsPreload();
  assert(idle.size === 1, 'Preload did not wait for idle');
  cancel();
  assert(idle.size === 0, 'Cancelled preload still scheduled');
  scheduleSettingsPreload();
  flushIdle();
  const { SettingsPage } = await loadSettingsPage();
  assert(scans === 0, 'Preloading mounted Settings or scanned Skills');
  const sectionRequested = (name: string) =>
    performance
      .getEntriesByType('resource')
      .some((entry) => entry.name.includes(`/settings/${name}.tsx`));
  assert(
    !sectionRequested('general-settings') && !sectionRequested('skills-settings'),
    'Preloading loaded section modules',
  );
  useAppStore.setState({
    settingsSection: 'general',
    providerEntries: [],
    loadExternalApplications: async () => {},
  });
  const root = createRoot(document.getElementById('root')!, {
    onUncaughtError: (error) =>
      console.log(`SETTINGS_LOADING:FAIL ${error instanceof Error ? error.stack : String(error)}`),
  });
  let releaseSettings!: () => void;
  const DeferredSettings = lazy(
    () =>
      new Promise<{ default: typeof SettingsPage }>((resolve) => {
        releaseSettings = () => resolve({ default: SettingsPage });
      }),
  );
  let toggleSettings!: (open: boolean) => void;
  function Fixture() {
    const [open, setOpen] = useState(true);
    toggleSettings = setOpen;
    return (
      <TooltipProvider>
        <AppViewSurfaces
          settingsOpen={open}
          workbench={
            <div className="flex h-full">
              <aside data-home-sidebar>Projects</aside>
              <div data-home-chat style={{ visibility: 'visible' }}>
                <input data-home-draft defaultValue="retained draft" />
              </div>
            </div>
          }
          settings={(onReady) => (
            <Suspense fallback={null}>
              <DeferredSettings onReady={onReady} />
            </Suspense>
          )}
        />
      </TooltipProvider>
    );
  }
  flushSync(() => root.render(<Fixture />));
  const sidebar = document.querySelector<HTMLElement>('[data-home-sidebar]')!;
  const chat = document.querySelector<HTMLElement>('[data-home-chat]')!;
  const draft = document.querySelector<HTMLInputElement>('[data-home-draft]')!;
  const painted = (element: HTMLElement) =>
    element.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true });
  assert(painted(sidebar) && painted(chat), 'Loading Settings partially hid the Workbench');
  flushSync(() => toggleSettings(false));
  releaseSettings();
  await until(
    () => !document.querySelector('[data-app-surface="settings"]'),
    'Cancelled Settings opening reappeared after load',
  );
  flushSync(() => toggleSettings(true));
  await until(() => document.getElementById('general-language'), 'General section did not load');
  await until(
    () => document.querySelector('[data-app-surface="settings"][aria-hidden="false"]'),
    'Settings did not become ready',
  );
  await until(
    () => !painted(sidebar) && !painted(chat),
    'Retained Chat remained visible after the surface swap',
  );
  assert(
    document.querySelector('[data-home-draft]') === draft,
    'Settings remounted Workbench content',
  );
  assert(scans === 0 && idle.size === 0, 'Entering General started Skills discovery');
  assert(
    !sectionRequested('skills-settings') && !sectionRequested('appearance-settings'),
    'General loaded unrelated sections',
  );
  const main = document.querySelector<HTMLElement>('main.app-scrollbar')!;
  main.style.height = '220px';
  main.style.flex = 'none';
  main.scrollTop = 80;
  const previousScroll = main.scrollTop;
  assert(previousScroll > 0, 'Fixture cannot exercise scroll restoration');
  const search = document.querySelector<HTMLInputElement>('input[type="search"]')!;
  const type = (value: string) => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(search, value);
    search.dispatchEvent(new Event('input', { bubbles: true }));
  };
  type('diff');
  await until(() => idle.size > 0, 'Search did not schedule deferred discovery');
  assert(scans === 0, 'Search scanned before idle');
  type('');
  await until(() => idle.size === 0, 'Clearing search did not cancel idle discovery');
  type('diff');
  await until(() => idle.size > 0, 'Search did not reschedule discovery');
  flushIdle();
  await until(() => scans === 1, 'Discovery did not start');
  assert(document.querySelector('[cmdk-root] [role="status"]'), 'No search loading feedback');
  const shared = loadSettingsSkillInventory();
  assert(scans === 1, 'Concurrent inventory consumers duplicated discovery');
  rejectSkills(new Error('discovery unavailable'));
  await shared.catch(() => undefined);
  await until(
    () => document.querySelector('.text-destructive'),
    'Discovery failure has no feedback',
  );
  assert(document.querySelector('[cmdk-item]'), 'Skill failure removed ordinary settings results');
  type('');
  await wait();
  type('diff');
  await until(() => idle.size > 0, 'Search could not retry failed discovery');
  flushIdle();
  await until(() => scans === 2, 'Failed request remained cached');
  resolveSkills({
    skills: [],
    failures: [],
    checkedAt: new Date().toISOString(),
  } as ProviderSkillInventory);
  const result = Array.from(document.querySelectorAll<HTMLElement>('[cmdk-item]')).find((item) =>
    item.textContent?.includes('Default diff layout'),
  )!;
  assert(result, 'Diff search result missing');
  let revealed = false;
  window.addEventListener(
    'hearth:settings:reveal',
    () => {
      revealed = Boolean(document.getElementById('git-source-control-default-layout'));
    },
    { once: true },
  );
  result.click();
  await until(
    () => document.getElementById('git-source-control-default-layout'),
    'Search destination did not load',
  );
  await until(() => revealed, 'Search reveal ran before the lazy destination mounted');
  flushSync(() => useAppStore.getState().setSettingsSection('general'));
  await until(() => document.getElementById('general-language'), 'General did not remount');
  assert(main.scrollTop === previousScroll, 'Lazy navigation lost scroll position');
  flushSync(() => toggleSettings(false));
  const exiting = document.querySelector<HTMLElement>('[data-app-surface="settings"]');
  assert(exiting?.inert, 'Exiting Settings remained interactive');
  flushSync(() => toggleSettings(true));
  await until(
    () =>
      document.querySelector<HTMLElement>('[data-app-surface="settings"]')?.style.opacity === '1',
    'Rapid reopening did not restore Settings',
  );
  assert(
    document.querySelector('main.app-scrollbar') === main,
    'Reversing exit remounted Settings',
  );
  flushSync(() => toggleSettings(false));
  await until(
    () => !document.querySelector('[data-app-surface="settings"]'),
    'Settings did not unmount after exit',
  );
  await until(
    () =>
      document.querySelector<HTMLElement>('[data-app-surface="workbench"]')?.style.opacity === '1',
    'Workbench did not finish entering',
  );
  assert(painted(sidebar) && painted(chat), 'Returning from Settings partially restored Workbench');
  assert(
    document.querySelector('[data-home-draft]') === draft && draft.value === 'retained draft',
    'Returning from Settings lost retained content',
  );
  root.unmount();
  console.log(
    'SETTINGS_LOADING:PASS atomic surface switching, idle preload, lazy sections, deferred discovery and navigation',
  );
}
void run().catch((error) => console.log(`SETTINGS_LOADING:FAIL ${error.stack ?? error}`));
