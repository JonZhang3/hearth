import {
  runShortcut,
  resolveShortcutContext,
} from '../src/renderer/features/shortcuts/shortcut-dispatch';
import { WorkspaceSidebar } from '../src/renderer/features/shell/workspace-sidebar';
import { useAppStore } from '../src/renderer/store/app-store';
import { useAgentNavigation, EMPTY_AGENT_NAVIGATION } from '../src/renderer/store/agent-navigation';
import { createApplicationSession, createWorkspaceSession } from '@hearth/core';
import '../src/renderer/index.css';
import { createRoot } from 'react-dom/client';
import { useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Folder01Icon } from '@hugeicons/core-free-icons';
import {
  SidebarProvider,
  Sidebar,
  SidebarContent,
  SidebarMenuButton,
} from '@hearth/ui/components/sidebar';
import {
  ContextMenu,
  ContextMenuTrigger,
  ContextMenuContent,
} from '@hearth/ui/components/context-menu';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { Toaster } from '@hearth/ui/components/toast';
import {
  ProjectWithWorkspacesSchema,
  WorkspaceAgentSummarySchema,
  type SidebarState,
  type SidebarMoveInput,
  type SidebarTarget,
} from '@hearth/contracts';
import { desktopI18n, initializeI18n } from '../src/renderer/i18n';
import {
  SidebarPreferencesProvider,
  SidebarDragRow,
  SidebarOrderMenu,
  useSidebarPreferences,
  orderByIds,
} from '../src/renderer/features/shell/sidebar-preferences';
import { SidebarPins } from '../src/renderer/features/shell/sidebar-pins';
import { SidebarVirtualList } from '../src/renderer/features/shell/sidebar-virtual-list';

const at = '2026-01-01T00:00:00.000Z';
const projects = Array.from({ length: 35 }, (_, index) =>
  ProjectWithWorkspacesSchema.parse({
    project: {
      id: `p-${index}`,
      name: ['Tourvia', '文字有戏', 'Hearth', 'Memor'][index] ?? `Project ${index}`,
      rootPath: `/tmp/p-${index}`,
      vcs: 'git',
      createdAt: at,
      updatedAt: at,
    },
    workspaces: [
      {
        id: `w-${index}`,
        projectId: `p-${index}`,
        path: `/tmp/p-${index}`,
        branch: 'main',
        head: 'abc',
        isMainWorktree: true,
        availability: 'available',
      },
    ],
  }),
);
const summary = WorkspaceAgentSummarySchema.parse({
  kind: 'chat',
  threadId: 'old-chat',
  workspaceId: 'w-2',
  tabId: null,
  title: '在线更新功能',
  activity: 'idle',
  providerKind: 'codex',
  providerInstanceId: null,
  createdAt: at,
  updatedAt: at,
  sortAt: at,
  lastResponseAt: null,
  completionId: null,
  sequence: 1,
});
let state: SidebarState = {
  projectOrder: projects.map((entry) => entry.project.id),
  workspaceOrders: {},
  pins: [
    { target: { kind: 'project', id: projects[0]!.project.id } },
    { target: { kind: 'workspace', id: projects[2]!.workspaces[0]!.id } },
  ],
};
let listener = () => {};
let failMove = false;
let navigation = 0;
let actionClicks = 0;
const moves: SidebarMoveInput[] = [];
Object.assign(window, {
  hearth: {
    getSidebarState: async () => structuredClone(state),
    onSidebarChanged: (callback: () => void) => {
      listener = callback;
      return () => {};
    },
    lifecycle: { onRuntimeRestart: () => () => {} },
    moveSidebarItem: async (input: SidebarMoveInput) => {
      if (failMove) {
        failMove = false;
        throw new Error('Fixture write failed');
      }
      moves.push(input);
      if (input.region === 'pins') {
        const source = state.pins.find((pin) => pin.target.id === input.target.id)!;
        state.pins = state.pins.filter((pin) => pin !== source);
        const index = input.before
          ? state.pins.findIndex((pin) => pin.target.id === input.before!.id)
          : state.pins.length;
        state.pins.splice(index, 0, source);
      } else {
        state.projectOrder = state.projectOrder.filter((id) => id !== input.target.id);
        state.projectOrder.splice(
          input.before
            ? state.projectOrder.indexOf(input.before.id as never)
            : state.projectOrder.length,
          0,
          input.target.id as never,
        );
      }
      listener();
      return structuredClone(state);
    },
    pinSidebarItem: async ({ target, pinned }: { target: SidebarTarget; pinned: boolean }) => {
      state.pins = state.pins.filter((pin) => pin.target.id !== target.id);
      if (pinned) state.pins.unshift({ target });
      listener();
      return structuredClone(state);
    },
  },
});

function Tree() {
  const prefs = useSidebarPreferences();
  const ref = useRef<HTMLDivElement>(null);
  const [scrollTarget, setScrollTarget] = useState<{ key: string; nonce: number }>();
  const rows = orderByIds(projects, prefs.state.projectOrder, (item) => item.project.id);
  const renderProject = (
    project: (typeof projects)[number]['project'],
    region: 'tree' | 'pins',
  ) => (
    <SidebarDragRow
      region={region}
      target={{ kind: 'project', id: project.id }}
      title={project.name}
      icon={<HugeiconsIcon icon={Folder01Icon} className="size-4" />}
    >
      <ContextMenu>
        <ContextMenuTrigger asChild>
          <div className="flex">
            <SidebarMenuButton data-sidebar-drag-surface onClick={() => navigation++}>
              <HugeiconsIcon icon={Folder01Icon} />
              <span>{project.name}</span>
            </SidebarMenuButton>
            <button aria-label="Action" onClick={() => actionClicks++}>
              …
            </button>
          </div>
        </ContextMenuTrigger>
        <ContextMenuContent>
          <SidebarOrderMenu target={{ kind: 'project', id: project.id }} region={region} />
        </ContextMenuContent>
      </ContextMenu>
    </SidebarDragRow>
  );
  return (
    <SidebarContent ref={ref}>
      <SidebarPins
        projects={projects}
        renderProject={(entry) => renderProject(entry.project, 'pins')}
        renderWorkspace={(workspace, entry) => (
          <SidebarDragRow
            region="pins"
            target={{ kind: 'workspace', id: workspace.id }}
            title={workspace.branch ?? workspace.path}
            icon={<HugeiconsIcon icon={Folder01Icon} className="size-4" />}
          >
            <ContextMenu>
              <ContextMenuTrigger asChild>
                <SidebarMenuButton data-sidebar-drag-surface>
                  {workspace.branch}
                  <span>{entry.project.name}</span>
                </SidebarMenuButton>
              </ContextMenuTrigger>
              <ContextMenuContent>
                <SidebarOrderMenu region="pins" target={{ kind: 'workspace', id: workspace.id }} />
              </ContextMenuContent>
            </ContextMenu>
          </SidebarDragRow>
        )}
      />
      <button id="locate" onClick={() => setScrollTarget({ key: 'p-34', nonce: Date.now() })}>
        Locate last
      </button>
      <SidebarVirtualList
        rows={rows.filter(
          (entry) =>
            !prefs.state.pins.some(
              (pin) => pin.target.kind === 'project' && pin.target.id === entry.project.id,
            ),
        )}
        scrollRef={ref}
        scrollTarget={scrollTarget}
        getKey={(row) => row.project.id}
        estimateSize={() => 36}
        gap={2}
        protectedKeys={[
          ...(prefs.active?.region === 'tree' ? [prefs.active.target.id] : []),
          ...(scrollTarget ? [scrollTarget.key] : []),
        ]}
        renderRow={({ project }) => renderProject(project, 'tree')}
      />
    </SidebarContent>
  );
}
const wait = (ms = 60) => new Promise((resolve) => setTimeout(resolve, ms));
const assert = (condition: unknown, message: string) => {
  if (!condition) throw new Error(message);
};
const row = (key: string) => document.querySelector<HTMLElement>(`[data-sidebar-row="${key}"]`)!;
function pointer(target: EventTarget, type: string, x: number, y: number) {
  target.dispatchEvent(
    new PointerEvent(type, {
      bubbles: true,
      cancelable: true,
      pointerId: 1,
      pointerType: 'mouse',
      isPrimary: true,
      button: 0,
      buttons: type === 'pointerup' ? 0 : 1,
      clientX: x,
      clientY: y,
    }),
  );
}
async function drag(source: HTMLElement, target: HTMLElement, finish = true) {
  const start = source.getBoundingClientRect();
  const end = target.getBoundingClientRect();
  const x = start.left + 60;
  const y = start.top + start.height / 2;
  pointer(source.querySelector('[data-sidebar-drag-surface]') ?? source, 'pointerdown', x, y);
  pointer(document, 'pointermove', x, y + 8);
  await wait();
  pointer(document, 'pointermove', end.left + 70, end.top + 2);
  await wait();
  if (finish) {
    pointer(document, 'pointerup', end.left + 70, end.top + 2);
    await wait(160);
  }
}
async function run() {
  await initializeI18n(['zh-CN']);
  document.documentElement.classList.add('dark');
  const root = createRoot(document.getElementById('root')!);
  root.render(
    <TooltipProvider>
      <SidebarProvider style={{ '--sidebar-width': '300px' } as React.CSSProperties}>
        <SidebarPreferencesProvider projects={projects}>
          <Sidebar>
            <Tree />
          </Sidebar>
        </SidebarPreferencesProvider>
        <Toaster />
      </SidebarProvider>
    </TooltipProvider>,
  );
  await wait(400);
  await drag(row('pins:workspace:w-2'), row('pins:project:p-0'));
  assert(state.pins[0]?.target.kind === 'workspace', 'Mixed container pins reorder');
  assert(navigation === 0, 'Dragging must not navigate');
  assert(state.projectOrder[0] === 'p-0', 'Pins must not reorder tree');
  await drag(row('tree:project:p-2'), row('tree:project:p-1'));
  assert(state.projectOrder[1] === 'p-2', 'Tree reorder');
  const before = moves.length;
  await drag(row('pins:project:p-0'), row('tree:project:p-2'));
  assert(moves.length === before, 'Cross-region drop must cancel');
  await drag(row('tree:project:p-1'), row('tree:project:p-2'), false);
  document.dispatchEvent(
    new KeyboardEvent('keydown', { key: 'Escape', code: 'Escape', bubbles: true }),
  );
  await wait();
  assert(moves.length === before, 'Escape must cancel');
  const action = row('tree:project:p-1').querySelector<HTMLElement>('[aria-label="Action"]')!;
  const rect = action.getBoundingClientRect();
  pointer(action, 'pointerdown', rect.left + 2, rect.top + 2);
  pointer(document, 'pointermove', rect.left + 10, rect.top - 25);
  pointer(document, 'pointerup', rect.left + 10, rect.top - 25);
  action.click();
  await wait();
  assert(actionClicks === 1 && moves.length === before, 'Embedded action must not drag');
  failMove = true;
  await drag(row('pins:project:p-0'), row('pins:workspace:w-2'));
  assert(state.pins[0]?.target.kind === 'workspace', 'Failed write keeps original order');
  assert(document.querySelector('[data-toast]'), 'Failed write reports toast');
  const menuAction = async (key: string, label: string) => {
    const button = row(key).querySelector<HTMLElement>('[data-sidebar-drag-surface]')!;
    button.focus();
    button.dispatchEvent(
      new KeyboardEvent('keydown', { key: 'F10', shiftKey: true, bubbles: true }),
    );
    await wait(350);
    const item = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].find(
      (item) => item.textContent?.trim() === label,
    );
    assert(
      item && item.getAttribute('aria-disabled') !== 'true',
      `Menu action available: ${label}`,
    );
    item!.focus();
    item!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
    await wait(350);
  };
  await menuAction('pins:workspace:w-2', '下移');
  assert(state.pins[1]?.target.kind === 'workspace', 'Keyboard menu moves pinned Workspace down');
  await menuAction('pins:workspace:w-2', '上移');
  assert(state.pins[0]?.target.kind === 'workspace', 'Keyboard menu moves pinned Workspace up');
  await menuAction('tree:project:p-1', '下移');
  assert(state.projectOrder[3] === 'p-1', 'Menu moves tree item');
  await menuAction('tree:project:p-1', '上移');
  // Scrolling during a drag retains the source even outside the virtual viewport.
  const source = row('tree:project:p-2');
  const start = source.getBoundingClientRect();
  pointer(
    source.querySelector('[data-sidebar-drag-surface]')!,
    'pointerdown',
    start.left + 40,
    start.top + 12,
  );
  pointer(document, 'pointermove', start.left + 40, start.top + 20);
  await wait();
  pointer(document, 'pointermove', start.left + 40, window.innerHeight - 4);
  await wait(400);
  const scroll = document.querySelector<HTMLElement>('[data-sidebar="content"]')!;
  assert(scroll.scrollTop > 0 && source.isConnected, 'Auto-scroll retains virtualized drag source');
  const destination = [
    ...document.querySelectorAll<HTMLElement>('[data-sidebar-row^="tree:"]'),
  ].find(
    (item) =>
      item !== source &&
      item.getBoundingClientRect().top > window.innerHeight * 0.4 &&
      item.getBoundingClientRect().bottom < window.innerHeight * 0.7,
  )!;
  pointer(document, 'pointermove', start.left + 40, window.innerHeight / 2);
  await wait(120);
  const targetBounds = destination.getBoundingClientRect();
  pointer(document, 'pointermove', targetBounds.left + 40, targetBounds.top + 2);
  await wait();
  pointer(document, 'pointerup', targetBounds.left + 40, targetBounds.top + 2);
  await wait(200);
  assert(
    moves.at(-1)?.before?.id === destination.dataset.sidebarRow?.split(':').at(-1),
    `After auto-scroll the upper half inserts before the target: ${JSON.stringify(moves.at(-1))} expected ${destination.dataset.sidebarRow}`,
  );

  document.dispatchEvent(
    new KeyboardEvent('keydown', { key: 'Escape', code: 'Escape', bubbles: true }),
  );
  await wait();
  document.getElementById('locate')!.click();
  await wait(250);
  const last = row('tree:project:p-34').getBoundingClientRect();
  assert(last.top >= 0 && last.bottom <= window.innerHeight, 'Virtual list locates unmounted row');
  // Leave a compact representative view for screenshot inspection.
  document.querySelector<HTMLElement>('[data-sidebar="content"]')!.scrollTop = 0;
  await wait(150);
  const wrapper = document.querySelector<HTMLElement>('[data-slot="sidebar-wrapper"]')!;
  for (const dark of [false, true]) {
    document.documentElement.classList.toggle('dark', dark);
    for (const size of [11, 16]) {
      document.documentElement.style.setProperty('--ui-font-size', `${size}px`);
      wrapper.style.setProperty('--sidebar-width', '200px');
      await wait(250);
      for (const item of document.querySelectorAll<HTMLElement>('[data-sidebar-row^="pins:"]')) {
        assert(
          item.scrollWidth <= item.clientWidth + 1,
          'Pinned row must fit narrow Sidebar at both UI font limits',
        );
      }
    }
  }
  document.documentElement.style.setProperty('--ui-font-size', '14px');
  wrapper.style.setProperty('--sidebar-width', '300px');
  await wait(250);
  await drag(row('pins:project:p-0'), row('pins:workspace:w-2'), false);
  assert(document.querySelector('[aria-hidden="true"].bg-primary'), 'Insertion marker must render');
  document.dispatchEvent(
    new KeyboardEvent('keydown', { key: 'Escape', code: 'Escape', bubbles: true }),
  );
  await wait();
  // Verify the production tree, not a second shortcut approximation.
  const actualProjects = projects.slice(0, 3).map((entry, index) =>
    index === 2
      ? ProjectWithWorkspacesSchema.parse({
          ...entry,
          workspaces: [
            ...entry.workspaces,
            {
              ...entry.workspaces[0],
              id: 'w-extra',
              path: '/tmp/p-2-extra',
              branch: 'web',
              isMainWorktree: false,
            },
          ],
        })
      : entry,
  );
  const actualChat = {
    ...summary,
    workspaceId: actualProjects[0]!.workspaces[0]!.id,
    title: '项目内的聊天',
    sequence: 3,
  };
  state = {
    projectOrder: actualProjects.map((entry) => entry.project.id),
    workspaceOrders: {},
    pins: [{ target: { kind: 'project', id: actualProjects[0]!.project.id } }],
  };
  useAgentNavigation.setState({
    workspaces: Object.fromEntries(
      actualProjects.flatMap((entry, index) =>
        entry.workspaces.map((workspace) => [
          workspace.id,
          {
            ...EMPTY_AGENT_NAVIGATION,
            loaded: true,
            items: index === 0 ? [actualChat] : [],
            active: [],
          },
        ]),
      ),
    ),
  });
  const application = createApplicationSession();
  useAppStore.setState({
    projects: actualProjects,
    application,
    workspaceSession: createWorkspaceSession(actualProjects[0]!.workspaces[0]!.id),
    workspaceAgentSummariesLoading: false,
    workspaceAgentSummariesError: undefined,
  });
  Object.assign(window.hearth, { getPlatform: () => 'darwin' });
  localStorage.removeItem('hearth-sidebar-collapsed-projects');
  localStorage.removeItem('hearth-sidebar-collapsed-workspaces');
  let selectedChat = '';
  let selectedWorkspace = '';
  let searchOpens = 0;
  let settingsOpens = 0;
  const renderSidebar = (entries: typeof actualProjects) =>
    root.render(
      <TooltipProvider>
        <SidebarProvider style={{ '--sidebar-width': '300px' } as React.CSSProperties}>
          <WorkspaceSidebar
            isMac
            projects={entries}
            application={application}
            onOpenSearch={() => searchOpens++}
            onAddProject={() => {}}
            onSelectWorkspace={(workspace) => {
              navigation++;
              selectedWorkspace = workspace.id;
            }}
            onSelectChat={(_workspace, id) => {
              selectedChat = id;
            }}
            onShowStandaloneChat={() => {}}
            onOpenSettings={() => settingsOpens++}
          />
          <Toaster />
        </SidebarProvider>
      </TooltipProvider>,
    );
  renderSidebar(actualProjects);
  await wait(450);
  // Worktree identity is independent of the branch checked out in that directory.
  for (const scenario of [
    { branch: 'master', isMainWorktree: true, vcs: 'git' as const },
    { branch: 'personal-agent', isMainWorktree: true, vcs: 'git' as const },
    { branch: 'main', isMainWorktree: false, vcs: 'git' as const },
    { branch: null, isMainWorktree: true, vcs: 'git' as const },
    { branch: null, isMainWorktree: true, vcs: 'none' as const },
  ]) {
    useAppStore.setState({
      projects: actualProjects.map((entry, index) =>
        index === 0
          ? {
              ...entry,
              project: { ...entry.project, vcs: scenario.vcs },
              workspaces: entry.workspaces.map((workspace) => ({
                ...workspace,
                branch: scenario.branch,
                isMainWorktree: scenario.isMainWorktree,
              })),
            }
          : entry,
      ),
    });
    renderSidebar(useAppStore.getState().projects);
    await wait();
    const workspaceRow = row('tree:workspace:w-0');
    assert(!workspaceRow.querySelector('[data-slot="badge"]'), 'Workspace row has no main badge');
    const trigger = workspaceRow.querySelector<HTMLElement>('[data-slot="hover-card-trigger"]')!;
    trigger.dispatchEvent(new PointerEvent('pointerover', { bubbles: true, pointerType: 'mouse' }));
    await wait(400);
    const card = document.querySelector<HTMLElement>('[data-slot="hover-card-content"]');
    assert(card, 'Workspace hover details open');
    const details = [...card!.querySelectorAll('dt')];
    const worktree = card!.querySelector<HTMLElement>('[data-slot="badge"]');
    const branch = details.find(
      (term) => term.textContent === desktopI18n.t('navigation.branchName'),
    );
    if (scenario.vcs === 'git') {
      assert(
        worktree?.textContent ===
          desktopI18n.t(
            scenario.isMainWorktree ? 'navigation.mainWorktree' : 'navigation.linkedWorktree',
          ),
        'Hover badge describes worktree identity independently of branch name',
      );
      const header = card!.firstElementChild!;
      assert(header.contains(worktree!), 'Worktree badge belongs to the hover card header');
      const badgeBounds = worktree!.getBoundingClientRect();
      const titleBounds = header.firstElementChild!.getBoundingClientRect();
      assert(
        badgeBounds.left >= titleBounds.right && Math.abs(badgeBounds.top - titleBounds.top) < 1,
        'Worktree badge sits to the right of the title',
      );
      assert(
        branch?.nextElementSibling?.textContent ===
          (scenario.branch ?? desktopI18n.t('navigation.detachedHead')),
        `Hover details show the current branch or detached HEAD separately: ${JSON.stringify({ scenario, terms: details.map((term) => [term.textContent, term.nextElementSibling?.textContent]) })}`,
      );
    } else {
      assert(!worktree && !branch, 'Non-Git folders have no Git worktree or branch details');
    }
    for (const term of details) {
      const icon = term.querySelector('svg')!;
      const gap =
        term.nextElementSibling!.getBoundingClientRect().left - icon.getBoundingClientRect().right;
      const columnGap = Number.parseFloat(getComputedStyle(term.parentElement!).columnGap);
      assert(
        Math.abs(gap - columnGap) < 1,
        'Detail text follows its icon without a stretched label column',
      );
    }
    trigger.dispatchEvent(
      new PointerEvent('pointerout', {
        bubbles: true,
        pointerType: 'mouse',
        relatedTarget: document.body,
      }),
    );
    await wait(250);
  }
  useAppStore.setState({ projects: actualProjects });
  renderSidebar(actualProjects);
  await wait();
  // Full-width navigation actions must share list-row geometry even when built with Button.
  const searchButton = document.querySelector<HTMLButtonElement>('[data-sidebar="header"] button')!;
  const settingsButton = document.querySelector<HTMLButtonElement>(
    '[data-sidebar="footer"] button',
  )!;
  const navigationRow = row('pins:project:p-0').querySelector<HTMLElement>(
    '[data-sidebar="menu-button"]',
  )!;
  const rowRadius = getComputedStyle(navigationRow).borderRadius;
  for (const button of [searchButton, settingsButton]) {
    assert(
      getComputedStyle(button).borderRadius === rowRadius,
      'Sidebar navigation actions share the list-row radius',
    );
    button.focus();
    assert(
      document.activeElement === button,
      'Sidebar navigation action remains keyboard focusable',
    );
    assert(
      getComputedStyle(button).borderRadius === rowRadius,
      'Focused navigation action retains the list-row radius',
    );
    button.click();
  }
  assert(
    searchOpens === 1 && settingsOpens === 1,
    'Sidebar Search and Settings retain independent actions',
  );
  const pinnedGroup = () => row('pins:project:p-0')!.closest('[data-sidebar="group"]')!;
  assert(!row('tree:project:p-0'), 'Pinned Project is absent from Projects');
  assert(
    pinnedGroup().querySelector('[data-sidebar-row="tree:workspace:w-0"]'),
    'Workspace follows pinned Project',
  );
  assert(pinnedGroup().textContent?.includes(actualChat.title), 'Chat follows pinned Project');
  [...pinnedGroup().querySelectorAll('button')]
    .find((button) => button.textContent?.includes(actualChat.title))!
    .click();
  assert(selectedChat === actualChat.threadId, 'Pinned subtree Chat still navigates');
  row('pins:project:p-0').querySelector<HTMLElement>('[data-sidebar-drag-surface]')!.click();
  await wait(350);
  assert(
    !pinnedGroup().querySelector('[data-sidebar-row="tree:workspace:w-0"]'),
    'Pinned Project collapses its subtree',
  );
  row('pins:project:p-0').querySelector<HTMLElement>('[data-sidebar-drag-surface]')!.click();
  await wait(350);
  assert(
    pinnedGroup().textContent?.includes(actualChat.title),
    'Pinned Project expands its subtree',
  );
  const projectAction = async (region: string, label: string, projectId = 'p-0') => {
    row(`${region}:project:${projectId}`)
      .querySelector<HTMLButtonElement>('button[aria-label="项目操作"]')!
      .click();
    await wait(350);
    [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')]
      .find((item) => item.textContent?.trim() === label)!
      .click();
    await wait(400);
  };
  await projectAction('pins', '取消置顶');
  assert(
    !row('pins:project:p-0') && row('tree:project:p-0'),
    'Unpin returns Project to normal tree',
  );
  assert(state.projectOrder[0] === 'p-0', 'Unpin retains original position');
  assert(
    document.querySelector('[data-sidebar-row="tree:workspace:w-0"]'),
    'Unpinned Project retains its Workspace',
  );
  await projectAction('tree', '置顶');
  assert(
    !row('tree:project:p-0') && pinnedGroup().textContent?.includes(actualChat.title),
    'Repin moves the complete tree without duplication',
  );
  await menuAction('tree:workspace:w-0', '置顶');
  const workspaceRoot = () => row('pins:workspace:w-0')!.closest('li')!;
  assert(
    !row('tree:workspace:w-0'),
    'Pinned Workspace disappears from its Project, including a pinned Project',
  );
  assert(
    workspaceRoot().textContent?.includes(actualChat.title),
    'Pinned Workspace carries its Chat list',
  );
  assert(
    row('pins:workspace:w-0').querySelector('[title="Tourvia"]')?.textContent === 'Tourvia',
    'Pinned Workspace shows its Project name',
  );
  selectedChat = '';
  [...workspaceRoot().querySelectorAll('button')]
    .find((button) => button.textContent?.includes(actualChat.title))!
    .click();
  assert(selectedChat === actualChat.threadId, 'Chat inside pinned Workspace navigates');
  row('pins:workspace:w-0').querySelector<HTMLButtonElement>('button[aria-expanded]')!.click();
  await wait(350);
  assert(
    !workspaceRoot().textContent?.includes(actualChat.title),
    'Pinned Workspace collapses Chat history',
  );
  row('pins:workspace:w-0').querySelector<HTMLButtonElement>('button[aria-expanded]')!.click();
  await wait(350);
  assert(
    workspaceRoot().textContent?.includes(actualChat.title),
    'Pinned Workspace expands Chat history',
  );
  await menuAction('pins:workspace:w-0', '取消置顶');
  assert(
    !row('pins:workspace:w-0') && row('tree:workspace:w-0'),
    'Workspace returns to its pinned Project when unpinned',
  );
  await menuAction('tree:workspace:w-0', '置顶');
  await projectAction('pins', '取消置顶');
  assert(
    row('tree:project:p-0') && !row('tree:workspace:w-0') && row('pins:workspace:w-0'),
    'Unpinning parent does not duplicate or remove an independently pinned Workspace',
  );
  const widthRoot = document.querySelector<HTMLElement>('[data-slot="sidebar-wrapper"]')!;
  widthRoot.style.setProperty('--sidebar-width', '200px');
  document.documentElement.style.setProperty('--ui-font-size', '16px');
  await wait(250);
  assert(
    row('pins:workspace:w-0').scrollWidth <= row('pins:workspace:w-0').clientWidth + 1,
    'Pinned Workspace and Project label fit narrow Sidebar',
  );
  widthRoot.style.setProperty('--sidebar-width', '300px');
  document.documentElement.style.setProperty('--ui-font-size', '14px');
  await wait(250);
  const verifyChatMenu = async (container: Element) => {
    const button = [...container.querySelectorAll('button')].find((button) =>
      button.textContent?.includes(actualChat.title),
    )!;
    button.focus();
    button.dispatchEvent(
      new KeyboardEvent('keydown', { key: 'F10', shiftKey: true, bubbles: true }),
    );
    await wait(350);
    const labels = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].map((item) =>
      item.textContent?.trim(),
    );
    assert(
      !labels.includes('置顶') && !labels.includes('取消置顶'),
      'Chat menus must not offer pin actions',
    );
    assert(
      labels.some((label) => label?.includes('重命名')),
      'Chat management actions remain available',
    );
    document.dispatchEvent(
      new KeyboardEvent('keydown', { key: 'Escape', code: 'Escape', bubbles: true }),
    );
    await wait(200);
  };
  await verifyChatMenu(workspaceRoot());
  await menuAction('pins:workspace:w-0', '取消置顶');
  await verifyChatMenu(row('tree:workspace:w-0').closest('li')!);
  assert(
    !document.querySelector('[data-sidebar-row^="pins:chat:"]'),
    'Only containers can appear as pinned roots',
  );
  await menuAction('tree:workspace:w-0', '置顶');
  await projectAction('tree', '置顶');
  await menuAction('pins:workspace:w-0', '上移');
  const toggle =
    row('pins:workspace:w-0').querySelector<HTMLButtonElement>('button[aria-expanded]')!;
  if (toggle.getAttribute('aria-expanded') === 'true') toggle.click();
  await wait(350);
  const workspaceBounds = row('pins:workspace:w-0').closest('li')!.getBoundingClientRect();
  const gap = row('pins:project:p-0').getBoundingClientRect().top - workspaceBounds.bottom;
  assert(gap > 0 && gap < 5, 'Pinned containers retain the uniform gap');
  await projectAction('tree', '置顶', 'p-1');
  const childBounds = row('tree:workspace:w-1').closest('li')!.getBoundingClientRect();
  const expandedGap =
    row('pins:workspace:w-0').closest('li')!.getBoundingClientRect().top - childBounds.bottom;
  assert(Math.abs(expandedGap - gap) < 1, 'Expanded pinned Projects retain the same external gap');
  await projectAction('pins', '取消置顶', 'p-1');
  // Check painted bounds against every clipping ancestor, including the Project disclosure.
  const targetWorkspace = row('tree:workspace:w-2');
  targetWorkspace.scrollIntoView({ block: 'center' });
  await wait(250);
  await drag(row('tree:workspace:w-extra'), targetWorkspace, false);
  const assertMarkerVisible = () => {
    const marker = document.querySelector<HTMLElement>('[data-sidebar-insertion]');
    assert(marker, 'Workspace insertion marker renders');
    for (const part of [marker!, marker!.querySelector('span')!]) {
      const bounds = part.getBoundingClientRect();
      for (let ancestor = part.parentElement; ancestor; ancestor = ancestor.parentElement) {
        const style = getComputedStyle(ancestor);
        const clip = ancestor.getBoundingClientRect();
        if (['hidden', 'clip', 'auto', 'scroll'].includes(style.overflowY))
          assert(
            bounds.top >= clip.top - 0.5 && bounds.bottom <= clip.bottom + 0.5,
            `Workspace insertion marker is vertically clipped: ${bounds.top}/${bounds.bottom} outside ${clip.top}/${clip.bottom}`,
          );
        if (['hidden', 'clip', 'auto', 'scroll'].includes(style.overflowX))
          assert(
            bounds.left >= clip.left - 0.5 && bounds.right <= clip.right + 0.5,
            'Workspace insertion marker is horizontally clipped',
          );
      }
    }
  };
  assertMarkerVisible();
  const topMarker = document.querySelector('[data-sidebar-insertion]')!.getBoundingClientRect();
  assert(
    Math.abs(topMarker.top + 1 - targetWorkspace.closest('li')!.getBoundingClientRect().top) < 1,
    'Before marker follows the container top, outside the Header',
  );
  const movesBeforeNoop = moves.length;
  const workspaceTargetBounds = targetWorkspace.getBoundingClientRect();
  pointer(
    document,
    'pointermove',
    workspaceTargetBounds.left + 70,
    workspaceTargetBounds.bottom - 2,
  );
  await wait();
  assert(
    !document.querySelector('[data-sidebar-insertion]'),
    'Adjacent after edge hides a no-op marker',
  );
  pointer(document, 'pointerup', workspaceTargetBounds.left + 70, workspaceTargetBounds.bottom - 2);
  await wait(160);
  assert(moves.length === movesBeforeNoop, 'No-op drop does not persist a move');
  const expandedTarget = row('tree:workspace:w-extra');
  await drag(targetWorkspace, expandedTarget, false);
  assert(
    !document.querySelector('[data-sidebar-insertion]'),
    'Adjacent before edge hides a no-op marker',
  );
  const expandedHeader = expandedTarget.getBoundingClientRect();
  pointer(document, 'pointermove', expandedHeader.left + 70, expandedHeader.bottom - 2);
  await wait();
  assertMarkerVisible();
  const bottomMarker = document.querySelector('[data-sidebar-insertion]')!.getBoundingClientRect();
  const expandedContainer = expandedTarget.closest('li')!.getBoundingClientRect();
  assert(
    Math.abs(bottomMarker.top + 1 - expandedContainer.bottom) < 1 &&
      bottomMarker.top > expandedHeader.bottom,
    'After marker follows the entire expanded Workspace, not its Header',
  );
  pointer(document, 'pointermove', expandedHeader.left + 70, expandedContainer.bottom - 4);
  await wait();
  assertMarkerVisible();
  document.dispatchEvent(
    new KeyboardEvent('keydown', { key: 'Escape', code: 'Escape', bubbles: true }),
  );
  await wait();
  const cancelDrag = async () => {
    document.dispatchEvent(
      new KeyboardEvent('keydown', { key: 'Escape', code: 'Escape', bubbles: true }),
    );
    await wait();
  };
  const projectTarget = row('tree:project:p-2');
  projectTarget.scrollIntoView({ block: 'center' });
  await wait(200);
  const projectNoopMoves = moves.length;
  await drag(row('tree:project:p-1'), projectTarget);
  assert(
    moves.length === projectNoopMoves && !document.querySelector('[data-sidebar-insertion]'),
    'Adjacent Project before drop does not change order or persist',
  );
  await drag(row('tree:project:p-1'), projectTarget, false);
  const projectHeader = projectTarget.getBoundingClientRect();
  pointer(document, 'pointermove', projectHeader.left + 70, projectHeader.bottom - 2);
  await wait();
  const assertProjectBottom = (region: 'tree' | 'pins') => {
    const marker = document.querySelector<HTMLElement>(
      `[data-sidebar-insertion="${region}:project:p-2"]`,
    );
    const lastWorkspace = row('tree:workspace:w-extra').closest('li')!.getBoundingClientRect();
    assert(
      marker && marker.getBoundingClientRect().top >= lastWorkspace.bottom - 1,
      'Project after marker follows its last expanded Workspace',
    );
  };
  assertProjectBottom('tree');
  await cancelDrag();
  await projectAction('tree', '置顶', 'p-2');
  await drag(row('pins:project:p-0'), row('pins:project:p-2'), false);
  const pinnedHeader = row('pins:project:p-2').getBoundingClientRect();
  pointer(document, 'pointermove', pinnedHeader.left + 70, pinnedHeader.bottom - 2);
  await wait();
  assertProjectBottom('pins');
  const nestedWorkspace = row('tree:workspace:w-2').getBoundingClientRect();
  pointer(document, 'pointermove', nestedWorkspace.left + 70, nestedWorkspace.top + 4);
  await wait();
  assertProjectBottom('pins');
  await cancelDrag();
  const verifyWorkspaceShortcuts = () => {
    const visibleIds = [...document.querySelectorAll<HTMLElement>('[data-sidebar-row]')]
      .map((node) => node.dataset.sidebarRow!.split(':'))
      .filter(([, kind]) => kind === 'workspace')
      .map(([, , id]) => id!);
    const invoke = (
      id: 'workspace.index' | 'workspace.next' | 'workspace.previous',
      key = '1',
      code = 'Digit1',
    ) => {
      selectedWorkspace = '';
      assert(
        runShortcut(id, resolveShortcutContext(null), {
          key,
          code,
          ctrlKey: false,
          altKey: false,
          metaKey: false,
          shiftKey: false,
        }),
        'Sidebar handles Workspace shortcut',
      );
      return selectedWorkspace;
    };
    visibleIds.forEach((workspaceId, index) => {
      assert(
        invoke('workspace.index', String(index + 1), `Digit${index + 1}`) === workspaceId,
        'Workspace index follows mixed pinned containers and tree order',
      );
    });
    const previousApplication = useAppStore.getState().application!;
    visibleIds.forEach((workspaceId, index) => {
      useAppStore.setState({
        application: { ...previousApplication, currentWorkspaceId: workspaceId as never },
      });
      assert(
        invoke('workspace.next') === visibleIds[(index + 1) % visibleIds.length],
        'Next Workspace follows visible order',
      );
      assert(
        invoke('workspace.previous') ===
          visibleIds[(index - 1 + visibleIds.length) % visibleIds.length],
        'Previous Workspace follows visible order',
      );
    });
    useAppStore.setState({ application: previousApplication });
  };
  verifyWorkspaceShortcuts();
  await projectAction('pins', '下移', 'p-2');
  verifyWorkspaceShortcuts();
  row('pins:project:p-2').querySelector<HTMLElement>('[data-sidebar-drag-surface]')!.click();
  await wait(350);
  verifyWorkspaceShortcuts();
  row('pins:project:p-2').querySelector<HTMLElement>('[data-sidebar-drag-surface]')!.click();
  await wait(350);
  await projectAction('pins', '取消置顶', 'p-2');
  verifyWorkspaceShortcuts();

  // Force a short viewport so an expanded Project extends behind both fixed surfaces.
  const scrollContent = document.querySelector<HTMLElement>('[data-sidebar="content"]')!;
  scrollContent.style.flex = 'none';
  scrollContent.style.height = '100px';
  const clippedProject = row('tree:project:p-2');
  clippedProject.scrollIntoView({ block: 'start' });
  await wait(200);
  const viewportBounds = scrollContent.getBoundingClientRect();
  const targetGroup = [...document.querySelectorAll<HTMLElement>('[data-sidebar-group]')].find(
    (node) => node.dataset.sidebarGroup === 'p-2',
  )!;
  const probeOutside = async (edge: 'top' | 'bottom') => {
    // Start on a retained source header, then scroll the target through the clipping edge.
    await drag(row('tree:project:p-1'), clippedProject, false);
    pointer(document, 'pointermove', window.innerWidth - 10, viewportBounds.top + 50);
    await wait();
    const groupBounds = targetGroup.getBoundingClientRect();
    scrollContent.scrollTop +=
      edge === 'top'
        ? groupBounds.top - viewportBounds.top + 40
        : groupBounds.bottom - viewportBounds.bottom - 20;
    await wait(200);
    const bounds = targetGroup.getBoundingClientRect();
    const y = edge === 'top' ? viewportBounds.top - 5 : viewportBounds.bottom + 5;
    assert(
      y > bounds.top && y < bounds.bottom,
      `Clipped ${edge} target overlaps fixed surface: y=${y}, target=${bounds.top}/${bounds.bottom}, viewport=${viewportBounds.top}/${viewportBounds.bottom}`,
    );
    const count = moves.length;
    pointer(document, 'pointermove', bounds.left + 70, y);
    await wait();
    assert(
      !document.querySelector('[data-sidebar-insertion]'),
      'Outside viewport clears the insertion marker',
    );
    pointer(document, 'pointerup', bounds.left + 70, y);
    await wait(160);
    assert(moves.length === count, 'Dropping outside viewport must not persist a move');
  };
  await probeOutside('top');
  await probeOutside('bottom');
  console.log(
    'SIDEBAR_ORDERING:PASS mixed pins, tree, keyboard menus, unpin, cancellation, action isolation, persistence failure, auto-scroll, virtual navigation, full pinned Project and Workspace trees, Project label, Chat menus without pin actions, unpin restoration, uniform container gaps, viewport-clipped drops and visual-order Workspace shortcuts',
  );
}
run().catch((error) => console.error('SIDEBAR_ORDERING:FAIL', error.stack ?? error));
