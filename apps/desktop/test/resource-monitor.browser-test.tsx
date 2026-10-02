import '../src/renderer/index.css';
import { useState } from 'react';
import { createRoot } from 'react-dom/client';
import { flushSync } from 'react-dom';
import { ResourceUsageStatus } from '../src/renderer/features/resources/resource-usage-status';
import { desktopI18n, initializeI18n } from '../src/renderer/i18n';

const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
async function until(predicate: () => boolean) {
  const deadline = Date.now() + 10_000;
  while (!predicate()) {
    if (Date.now() > deadline) throw new Error('Resource UI assertion timed out');
    await wait(100);
  }
}
function assert(condition: unknown, message: string): asserts condition {
  if (!condition) throw new Error(message);
}

async function run() {
  await initializeI18n(['en']);
  const root = createRoot(document.getElementById('root')!);
  let switchWorkspace!: (id: string) => void;
  function Fixture() {
    const [workspace, setWorkspace] = useState('resource-a');
    switchWorkspace = setWorkspace;
    return (
      <div className="fixed inset-0 flex flex-col bg-background text-foreground">
        <main className="flex-1 p-6">Resource Monitor verification</main>
        <footer className="flex h-8 justify-end">
          <ResourceUsageStatus workspaceId={workspace} />
        </footer>
      </div>
    );
  }
  flushSync(() => root.render(<Fixture />));
  await until(() =>
    Boolean(
      document.querySelector('[data-resource-monitor-trigger]')?.textContent?.includes('MiB'),
    ),
  );
  (document.querySelector('[data-resource-monitor-trigger]') as HTMLButtonElement).click();
  await until(() => document.querySelectorAll('[data-resource-process]').length >= 2);
  assert(
    document.querySelector('[data-resource-monitor]')?.textContent?.includes('Workspace A'),
    'Workspace A missing',
  );
  assert(
    document.querySelector('[data-resource-monitor]')?.textContent?.includes('Workspace B'),
    'Workspace B missing',
  );
  const snapshot = await window.hearth.resources.getSnapshot();
  assert(
    snapshot.shared.some((group) => group.kind === 'main' && group.memory! > 0),
    'Main process metrics missing',
  );
  assert(
    snapshot.shared.some((group) => group.kind === 'renderer' && group.memory! > 0),
    'Renderer metrics missing',
  );
  assert(
    snapshot.shared.some((group) => group.kind === 'other' && group.memory! > 0),
    'Other metrics missing',
  );
  assert(
    document.querySelectorAll('[data-resource-category]').length === 3,
    'Expected three application categories',
  );
  assert(
    document.querySelector('[data-resource-application]')?.textContent?.includes('Hearth'),
    'Application group missing',
  );
  const workspacePids = new Set(
    snapshot.workspaces.flatMap((workspace) =>
      workspace.sources.flatMap((source) => source.processes.map((process) => process.pid)),
    ),
  );
  assert(
    snapshot.shared.every((group) =>
      group.processes.every((process) => !workspacePids.has(process.pid)),
    ),
    'Application totals included workspace processes',
  );
  assert(snapshot.workspaces.length === 4, 'Expected two active and two empty workspaces');
  const activeWorkspaces = snapshot.workspaces.filter((workspace) => workspace.sources.length > 0);
  assert(activeWorkspaces.length === 2, 'Expected two active workspaces');
  const popoverText = document.querySelector('[data-resource-monitor]')!.textContent!;
  assert(
    !popoverText.includes('Empty workspace') && !popoverText.includes('Empty project'),
    'Empty groups should be hidden',
  );
  assert(
    activeWorkspaces.every((workspace) =>
      workspace.sources[0]?.processes.some((process) => process.name === 'sleep'),
    ),
    'Real PTY descendants missing',
  );
  assert(
    activeWorkspaces[0]!.sources[0]!.processes.every(
      (process) =>
        !activeWorkspaces[1]!.sources[0]!.processes.some((other) => other.pid === process.pid),
    ),
    'Process counted in both workspaces',
  );
  assert(
    !document.querySelector('[data-resource-monitor] button[aria-pressed]'),
    'Resource columns must not expose sorting controls',
  );
  flushSync(() => switchWorkspace('resource-b'));
  await wait(100);
  assert(
    document
      .querySelector('[data-resource-monitor] button[aria-expanded=true]')
      ?.textContent?.includes('Workspace B'),
    'Switching workspace did not expand the current group',
  );
  for (const label of ['Workspace B', 'zsh', 'Hearth']) {
    const button = [
      ...document.querySelectorAll<HTMLButtonElement>(
        '[data-resource-monitor] button[aria-expanded=true]',
      ),
    ].find((entry) => entry.textContent?.includes(label))!;
    assert(button, `Missing disclosure: ${label}`);
    const content = document.getElementById(button.getAttribute('aria-controls')!)!;
    await wait(300);
    const height = content.getBoundingClientRect().height;
    flushSync(() => button.click());
    await wait(60);
    assert(
      getComputedStyle(content).animationName === 'resource-disclosure-close',
      'Missing close animation',
    );
    assert(
      content.getBoundingClientRect().height > 0 && content.getBoundingClientRect().height < height,
      'Close did not animate height',
    );
    await wait(300);
    assert(
      content.getBoundingClientRect().height === 0,
      `Closed ${label} retained height: ${content.getBoundingClientRect().height}; hidden=${content.hidden}; animation=${getComputedStyle(content).animationName}; state=${content.dataset.state}`,
    );
    flushSync(() => button.click());
    await wait(60);
    assert(
      getComputedStyle(content).animationName === 'resource-disclosure-open',
      'Missing open animation',
    );
    assert(
      content.getBoundingClientRect().height > 0 && content.getBoundingClientRect().height < height,
      'Open did not animate height',
    );
    await wait(300);
    assert(
      Math.abs(content.getBoundingClientRect().height - height) < 1,
      'Open content was clipped',
    );
    flushSync(() => button.click());
    await wait(50);
    flushSync(() => button.click());
    await wait(300);
    assert(
      button.getAttribute('aria-expanded') === 'true' && content.getBoundingClientRect().height > 0,
      'Interrupted animation lost its expanded state',
    );
  }
  for (const fontSize of [11, 16]) {
    document.documentElement.style.setProperty('--ui-font-size', `${fontSize}px`);
    document.documentElement.classList.toggle('dark', fontSize === 16);
    await wait(150);
    const popover = document.querySelector<HTMLElement>('[data-resource-monitor]')!;
    assert(
      getComputedStyle(popover).fontSize === `${fontSize}px`,
      'Popover did not follow UI font size',
    );
    const rect = popover.getBoundingClientRect();
    assert(rect.width <= 481, 'Popover exceeded compact width');
    assert(rect.left >= 0 && rect.right <= innerWidth, 'Popover escaped viewport');
    assert(popover.scrollWidth <= popover.clientWidth, 'Popover content overflowed horizontally');
  }
  await desktopI18n.changeLanguage('zh-CN');
  await wait(100);
  assert(
    document.querySelector('[data-resource-monitor]')?.textContent?.includes('资源管理器'),
    'Chinese copy missing',
  );
  console.log('RESOURCE_UI: READY');
}
void run().catch((error) => console.error(`RESOURCE_UI: FAIL ${error.stack ?? error}`));
