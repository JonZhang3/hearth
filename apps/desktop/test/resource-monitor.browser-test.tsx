import '../src/renderer/index.css';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { useState } from 'react';
import { createRoot } from 'react-dom/client';
import { flushSync } from 'react-dom';
import { ResourceUsageStatus } from '../src/renderer/features/resources/resource-usage-status';
import { desktopI18n, initializeI18n } from '../src/renderer/i18n';
import { ProjectWithWorkspacesSchema, WorkspaceIdSchema } from '@hearth/contracts';
import { createTerminalTab, createWorkspaceSession, insertWorkspaceTab } from '@hearth/core';
import { RetainedTerminalLayer } from '../src/renderer/features/terminal/retained-terminal-layer';
import { useAppStore } from '../src/renderer/store/app-store';

function RetainedFixture() {
  const projects = useAppStore((state) => state.projects);
  const currentSession = useAppStore((state) => state.workspaceSession);
  return (
    <RetainedTerminalLayer
      projects={projects}
      currentSession={currentSession}
      foregroundActive={false}
      workbenchVisible={true}
      onDefaultTitleResolved={() => {}}
      onTitleChange={async () => {}}
    />
  );
}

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
  let showRetained!: () => void;
  function Fixture() {
    const [workspace, setWorkspace] = useState('resource-a');
    const [retained, setRetained] = useState(false);
    showRetained = () => setRetained(true);
    switchWorkspace = setWorkspace;
    return (
      <div className="fixed inset-0 flex flex-col bg-background text-foreground">
        <main className="relative flex-1 p-6">
          Resource Monitor verification
          {retained && <RetainedFixture />}
        </main>
        <footer className="flex h-8 justify-end">
          <ResourceUsageStatus workspaceId={workspace} />
        </footer>
      </div>
    );
  }
  flushSync(() =>
    root.render(
      <TooltipProvider>
        <Fixture />
      </TooltipProvider>,
    ),
  );
  Object.assign(window, {
    prepareHiddenTerminalTest: async () => {
      const workspaceId = WorkspaceIdSchema.parse('resource-b');
      const tab = createTerminalTab({
        id: 'retained-hidden-tab',
        paneId: 'retained-hidden-pane',
        title: 'Retained terminal',
      });
      const created = await window.hearth.terminal.create({
        workspaceId,
        tabId: tab.id,
        paneId: tab.activePaneId,
        target: { kind: 'local' },
        cwd: { kind: 'workspace' },
        cols: 80,
        rows: 24,
      });
      const timestamp = new Date().toISOString();
      const project = ProjectWithWorkspacesSchema.parse({
        project: {
          id: 'resource-project',
          name: 'Resource verification',
          rootPath: created.session.cwd,
          vcs: 'none',
          createdAt: timestamp,
          updatedAt: timestamp,
        },
        workspaces: ['resource-a', 'resource-b'].map((id) => ({
          id,
          projectId: 'resource-project',
          path: created.session.cwd,
          branch: null,
          head: null,
          isMainWorktree: id === 'resource-a',
          availability: 'available',
        })),
      });
      const style = document.createElement('style');
      style.textContent = '[data-terminal-view-key] { width: 800px; height: 400px; }';
      document.head.append(style);
      flushSync(() => {
        useAppStore.setState({
          projects: [project],
          workspaceSession: insertWorkspaceTab(createWorkspaceSession(workspaceId), tab),
        });
        showRetained();
      });
      await until(() => Boolean(document.querySelector('[data-terminal-view-key] .xterm-screen')));
      await wait(800);
      flushSync(() =>
        useAppStore.setState({
          workspaceSession: createWorkspaceSession(WorkspaceIdSchema.parse('resource-a')),
        }),
      );
      assert(
        Boolean(document.querySelector('[data-terminal-view-key]')),
        'Hidden terminal was not retained',
      );
    },
  });
  await until(() =>
    Boolean(
      document.querySelector('[data-resource-monitor-trigger]')?.textContent?.match(/(?:MiB|GiB)/),
    ),
  );
  (document.querySelector('[data-resource-monitor-trigger]') as HTMLButtonElement).click();
  await until(() => document.querySelectorAll('[data-resource-source]').length > 0);
  await wait(200);
  assert(
    document.activeElement?.matches('[data-resource-monitor]'),
    'Opening must focus the panel',
  );
  assert(
    !document.querySelector('[data-slot="tooltip-content"]'),
    'Opening unexpectedly displayed an action tooltip',
  );
  assert(
    document.querySelector('[data-resource-monitor]')?.textContent?.includes('Workspace A'),
    'Workspace A missing',
  );
  assert(
    document.querySelector('[data-resource-monitor]')?.textContent?.includes('Workspace B'),
    'Workspace B missing',
  );
  assert(
    !document.querySelector('[data-resource-process]'),
    'System process rows must stay hidden',
  );
  assert(
    document.querySelectorAll('[data-resource-project]').length === 1,
    'Single project must retain its group',
  );
  assert(
    !document.querySelector('[data-resource-monitor]')?.textContent?.includes('PID'),
    'PID column should be removed',
  );
  assert(
    [...document.querySelectorAll('[data-resource-source]')].every(
      (row) => !row.querySelector('button'),
    ),
    'Session rows must not expose another disclosure',
  );
  const snapshot = await window.hearth.resources.getSnapshot();
  const currentSources = snapshot.workspaces.find(
    (workspace) => workspace.workspaceId === 'resource-a',
  )!.sources;
  assert(currentSources[0]!.processes.length > 1, 'Expected a session with descendants');
  assert(
    document.querySelectorAll('[data-resource-source]').length === currentSources.length,
    'Each session should render exactly one row regardless of descendants',
  );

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
  for (const label of ['Workspace B', 'Hearth']) {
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
    await wait(100);
    assert(
      getComputedStyle(content).animationName === 'resource-disclosure-close',
      'Missing close animation',
    );
    assert(
      content.getBoundingClientRect().height > 0 && content.getBoundingClientRect().height < height,
      `Close did not animate height: ${label} before=${height} after=${content.getBoundingClientRect().height} variable=${getComputedStyle(content).getPropertyValue('--radix-collapsible-content-height')} play=${getComputedStyle(content).animationPlayState}`,
    );
    await wait(300);
    assert(
      content.getBoundingClientRect().height === 0,
      `Closed ${label} retained height: ${content.getBoundingClientRect().height}; hidden=${content.hidden}; animation=${getComputedStyle(content).animationName}; state=${content.dataset.state}`,
    );
    flushSync(() => button.click());
    await wait(100);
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
  console.log('RESOURCE_UI: MULTI_PROJECT');
  await until(() => document.querySelectorAll('[data-resource-project]').length === 2);
  const project = document.querySelector<HTMLElement>('[data-resource-project]')!;
  const projectButton = project.querySelector<HTMLButtonElement>('button')!;
  const projectContent = document.getElementById(projectButton.getAttribute('aria-controls')!)!;
  await wait(300);
  flushSync(() => projectButton.click());
  await wait(100);
  assert(
    getComputedStyle(projectContent).animationName === 'resource-disclosure-close',
    'Project close animation missing',
  );
  await wait(300);
  assert(projectContent.getBoundingClientRect().height === 0, 'Collapsed project retained content');
  flushSync(() => projectButton.click());
  await wait(300);
  assert(projectContent.getBoundingClientRect().height > 0, 'Project did not expand');
  console.log('RESOURCE_UI: SINGLE_PROJECT');
  await until(() => document.querySelectorAll('[data-resource-project]').length === 1);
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
