import '../src/renderer/index.css';
import { useState } from 'react';
import { createRoot } from 'react-dom/client';
import { flushSync } from 'react-dom';
import { SkillsSettings } from '../src/renderer/features/settings/skills-settings';
import { initializeI18n, desktopI18n } from '../src/renderer/i18n';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { DiscoveredProviderSkillSchema, type ProviderSkillInventory } from '@hearth/contracts';

function assert(condition: unknown, message: string): asserts condition {
  if (!condition) throw new Error(message);
}
async function until(predicate: () => boolean) {
  const deadline = Date.now() + 10000;
  while (!predicate()) {
    if (Date.now() > deadline)
      throw new Error(
        `Skill UI timeout: ${predicate.toString()} | ${document.body.textContent?.slice(-2000)}`,
      );
    await new Promise((resolve) => setTimeout(resolve, 30));
  }
}
async function run() {
  await initializeI18n(['zh-CN']);
  await desktopI18n.changeLanguage('zh-CN');
  let inventory: ProviderSkillInventory = {
    failures: [],
    skills: [
      DiscoveredProviderSkillSchema.parse({
        id: 'review',
        name: 'app-store-screenshots',
        description:
          'Use when building App Store screenshot pages, generating exportable marketing screenshots for iOS apps, or creating programmatic screenshot generators with Next.js. Triggers on app store, screenshots, marketing assets, html-to-image, phone mockup.',
        scope: 'personal',
        enabled: false,
        manageable: true,
        revealable: true,
        execution: { kind: 'file', invocation: 'review' },
        providers: [{ instanceId: 'codex', kind: 'codex', displayName: 'Codex', enabled: false }],
        sourceName: 'ParthJadhav/app-store-screenshots',
        source: {
          repository: 'ParthJadhav/app-store-screenshots',
          url: 'https://github.com/ParthJadhav/app-store-screenshots',
          installedAt: '2026-03-11T07:09:43.000Z',
          updatedAt: '2026-03-18T05:27:48.000Z',
        },
        update: { status: 'idle' },
      }),
      DiscoveredProviderSkillSchema.parse({
        id: 'manual',
        name: 'Manual',
        description: 'A local Skill',
        scope: 'personal',
        enabled: true,
        manageable: true,
        revealable: true,
        execution: { kind: 'file', invocation: 'manual' },
        providers: [{ instanceId: 'codex', kind: 'codex', displayName: 'Codex', enabled: true }],
        update: { status: 'unsupported', reason: 'unknownSource' },
      }),
    ],
  };
  const listeners = new Set<() => void>();
  const links: string[] = [];
  let checks = 0;
  let complete!: () => void;
  let delayAcknowledgment = false;
  let releaseAcknowledgment!: () => void;
  let acknowledgments = 0;
  const snapshot = () => structuredClone(inventory);
  Object.defineProperty(window, 'hearth', {
    configurable: true,
    value: {
      openExternal: async (url: string) => {
        links.push(url);
      },
      providers: {
        listSkills: async () => snapshot(),
        onSkillsChanged: (listener: () => void) => {
          listeners.add(listener);
          return () => listeners.delete(listener);
        },
        checkSkillUpdates: async () => {
          checks++;
          inventory.skills[0]!.update = {
            status: 'available',
            checkedAt: '2026-10-13T06:58:55.000Z',
          };
          return snapshot();
        },
        setSkillEnabled: async (id: string, enabled: boolean) => {
          const skill = inventory.skills.find((entry) => entry.id === id)!;
          skill.enabled = enabled;
          skill.providers = skill.providers.map((provider) => ({ ...provider, enabled }));
          return snapshot();
        },
        readSkill: async () => ({ markdown: '---\nname: review\n---\n# Review\nRead the diff.' }),
        updateSkill: async () => {
          inventory.skills[0]!.update = { status: 'updating' };
          for (const listener of listeners) listener();
          void new Promise<void>((resolve) => {
            complete = resolve;
          }).then(() => {
            inventory.skills[0]!.update = { status: 'current' };
            for (const listener of listeners) listener();
          });
          if (delayAcknowledgment)
            await new Promise<void>((resolve) => {
              releaseAcknowledgment = resolve;
            });
          acknowledgments++;
          return snapshot();
        },
      },
    },
  });
  const root = createRoot(document.getElementById('root')!);
  function Fixture() {
    const [value, setValue] = useState<ProviderSkillInventory>();
    return (
      <TooltipProvider>
        <main className="settings-ui-font-size min-h-screen bg-background p-8 text-foreground">
          <SkillsSettings inventory={value} onInventoryChange={setValue} />
        </main>
      </TooltipProvider>
    );
  }
  const button = (text: string) =>
    [...document.querySelectorAll<HTMLButtonElement>('button')].find(
      (item) => item.textContent?.trim() === text,
    );
  flushSync(() => root.render(<Fixture />));
  await until(() => document.body.textContent?.includes('有更新') ?? false);
  assert(checks === 1, 'Entering Skills must automatically check once');
  assert(
    document
      .getElementById('skill-review')
      ?.textContent?.includes('ParthJadhav/app-store-screenshots'),
    'Missing source',
  );
  assert(
    document.getElementById('skill-manual')?.textContent?.includes('来源未知'),
    'Unknown source must be explicit',
  );
  document.getElementById('skill-review')!.click();
  await until(() => !!document.querySelector('[data-slot="skill-metadata-summary"]'));
  assert(!document.querySelector('[data-slot="skill-metadata"]'), 'Details must start collapsed');
  const summary = document.querySelector('[data-slot="skill-metadata-summary"]')!;
  assert(
    summary.querySelectorAll('button').length === 2,
    'Available status must be one action plus disclosure',
  );
  summary.querySelector<HTMLButtonElement>('[data-slot="collapsible-trigger"]')!.click();
  await until(() => !!document.querySelector('[data-slot="skill-metadata"]'));
  assert(
    !document.querySelector('[data-slot="skill-metadata-summary"] a'),
    'Expanded summary must hide source',
  );
  assert(
    !document.querySelector('[data-slot="skill-metadata-summary"] [aria-live]'),
    'Expanded summary must hide status',
  );
  assert(
    document.querySelector('[data-slot="skill-metadata"] dd')?.textContent?.includes('ParthJadhav'),
    'Expanded source missing',
  );
  const originalMetadata = document.querySelector('[data-slot="skill-metadata"]')!.textContent;
  for (const checked of ['true', 'false']) {
    document.querySelector<HTMLButtonElement>('[role="switch"]')!.click();
    await until(
      () => document.querySelector('[role="switch"]')?.getAttribute('aria-checked') === checked,
    );
    assert(
      document.querySelector('[data-slot="skill-metadata"]')!.textContent === originalMetadata,
      'Toggling enablement must preserve source, dates, and update state',
    );
  }
  document.querySelector<HTMLAnchorElement>('[data-slot="skill-metadata"] a')!.click();
  await until(() => links.length === 1);
  assert(
    links[0] === 'https://github.com/ParthJadhav/app-store-screenshots',
    'Incorrect source link',
  );
  document.querySelector<HTMLButtonElement>('[data-slot="skill-metadata"] button')!.click();
  await until(() => document.body.textContent?.includes('更新中') ?? false);
  const updating = document.querySelector<HTMLButtonElement>(
    '[data-slot="skill-metadata"] button',
  )!;
  assert(
    updating.disabled && !!updating.querySelector('[data-slot="spinner"]'),
    'Updating action must be disabled with spinner',
  );
  document.querySelector<HTMLButtonElement>('[data-slot="collapsible-trigger"]')!.click();
  await until(() => !document.querySelector('[data-slot="skill-metadata"]'));
  assert(
    !!document.querySelector('[data-slot="skill-metadata-summary"] [data-slot="spinner"]'),
    'Collapsed summary must preserve loading',
  );
  complete();
  await until(() => document.body.textContent?.includes('已是最新') ?? false);
  const close = document.querySelector<HTMLButtonElement>('[data-slot="dialog-close"]');
  close?.click();
  await until(() => !document.querySelector('[role="dialog"]'));
  button('检查更新')!.click();
  await until(() => checks === 2);
  assert(inventory.skills[0]!.enabled === false, 'Updating must preserve disabled state');
  for (const selectAnother of [false, true]) {
    delayAcknowledgment = true;
    const previousAcknowledgments = acknowledgments;
    document.getElementById('skill-review')!.click();
    await until(
      () =>
        !!document.querySelector(
          '[data-slot="skill-metadata-summary"] button:not([data-slot="collapsible-trigger"])',
        ),
    );
    document
      .querySelector<HTMLButtonElement>(
        '[data-slot="skill-metadata-summary"] button:not([data-slot="collapsible-trigger"])',
      )!
      .click();
    await until(
      () =>
        !!releaseAcknowledgment &&
        !!document.querySelector('[data-slot="skill-metadata-summary"] [data-slot="spinner"]'),
    );
    document.querySelector<HTMLButtonElement>('[data-slot="dialog-close"]')!.click();
    await until(() => !document.querySelector('[role="dialog"]'));
    if (selectAnother) {
      document.getElementById('skill-manual')!.click();
      await until(
        () =>
          document.querySelector('[data-slot="dialog-title"]')?.textContent?.includes('Manual') ??
          false,
      );
    }
    releaseAcknowledgment();
    await until(() => acknowledgments > previousAcknowledgments);
    await new Promise((resolve) => setTimeout(resolve, 150));
    assert(
      selectAnother
        ? document.querySelector('[data-slot="dialog-title"]')?.textContent?.includes('Manual')
        : !document.querySelector('[role="dialog"]'),
      'Late update acknowledgment must preserve the current detail selection',
    );
    complete();
    await until(
      () => document.getElementById('skill-review')?.textContent?.includes('已是最新') ?? false,
    );
    if (selectAnother) {
      document.querySelector<HTMLButtonElement>('[data-slot="dialog-close"]')!.click();
      await until(() => !document.querySelector('[role="dialog"]'));
    }
    delayAcknowledgment = false;
    button('检查更新')!.click();
    await until(
      () => document.getElementById('skill-review')?.textContent?.includes('有更新') ?? false,
    );
  }
  console.log('SKILLS_SETTINGS_UI: READY');
}
void run().catch((error) => console.error(`SKILLS_SETTINGS_UI: FAIL ${error}`));
