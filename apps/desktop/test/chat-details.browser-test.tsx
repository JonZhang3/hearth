import { MorphingTabs } from '@hearth/ui/components/motion/morphing-tabs';
import { HeaderToolbar } from '../src/renderer/features/shell/header-toolbar';
import { ScriptsControl } from '../src/renderer/features/scripts/scripts-control';
import { ChatDetailsHeaderSlot } from '../src/renderer/features/chat/chat-details-header';
import '../src/renderer/index.css';
import { createRoot } from 'react-dom/client';
import { flushSync } from 'react-dom';
import { createWorkspaceSession, insertWorkspaceTab } from '@hearth/core';
import {
  ProjectIdSchema,
  ProjectHostBindingSchema,
  SshConnectionStateSchema,
  WorkspaceIdSchema,
  ThreadIdSchema,
  type ChatTab,
  type GitRemote,
  type ProjectWithWorkspaces,
} from '@hearth/contracts';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { ChatDetailsLayout } from '../src/renderer/features/chat/chat-details-panel';
import { useSshWorkspaceState } from '../src/renderer/store/ssh-workspace-state';
import { useAppStore } from '../src/renderer/store/app-store';
import { initializeI18n } from '../src/renderer/i18n';
import { applyAppearance } from '../src/renderer/theme/color-theme-state';
import {
  clearSourceControlData,
  invalidateSourceControlData,
} from '../src/renderer/features/source-control/source-control-data';

const wait = () => new Promise((resolve) => setTimeout(resolve, 50));
function luminance(color: string) {
  const context = document.createElement('canvas').getContext('2d')!;
  context.fillStyle = color;
  context.fillRect(0, 0, 1, 1);
  const rgb = [...context.getImageData(0, 0, 1, 1).data].slice(0, 3).map((value) => {
    const channel = value / 255;
    return channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4;
  });
  return rgb[0]! * 0.2126 + rgb[1]! * 0.7152 + rgb[2]! * 0.0722;
}
function assert(value: unknown, message: string): asserts value {
  if (!value) throw new Error(message);
}
async function until(predicate: () => unknown, message: string) {
  for (let attempt = 0; attempt < 100; attempt++) {
    if (predicate()) return;
    await wait();
  }
  throw new Error(message);
}
const workspaceId = WorkspaceIdSchema.parse('details-workspace');
const tab: ChatTab = {
  id: 'details-chat',
  workspaceId,
  threadId: ThreadIdSchema.parse('details-thread'),
  kind: 'chat',
  status: 'ready',
  title: 'Chat',
  createdAt: new Date().toISOString(),
};
const project: ProjectWithWorkspaces = {
  project: {
    id: ProjectIdSchema.parse('details-project'),
    name: 'Hearth',
    rootPath: '/tmp/hearth',
    vcs: 'git',
    iconPreference: { kind: 'automatic' },
    automaticIcon: null,
    createdAt: tab.createdAt,
    updatedAt: tab.createdAt,
  },
  workspaces: [
    {
      id: workspaceId,
      projectId: ProjectIdSchema.parse('details-project'),
      path: '/tmp/hearth',
      branch: 'feature/chat-details',
      head: 'abc123',
      isMainWorktree: true,
      availability: 'available',
    },
  ],
};
async function run() {
  await initializeI18n(['en']);
  const opened: unknown[][] = [];
  let reads = 0;
  let remotes: GitRemote[] = [];
  const urls: string[] = [];
  const copied: string[] = [];
  const terminalWorkspaces: unknown[] = [];
  Object.defineProperty(window, 'hearth', {
    configurable: true,
    value: {
      getPlatform: () => 'darwin',
      getHomeDirectory: async () => '/Users/developer',
      openExternal: async (url: string) => {
        urls.push(url);
      },
      clipboard: {
        writeText: async (text: string) => {
          copied.push(text);
        },
      },
      detachedTabs: { focusMain: async () => {} },
      externalApplications: {
        list: async () => [{ id: 'cursor', label: 'Cursor', kind: 'editor' }],
      },
      files: {
        watch: async () => null,
        unwatch: async () => null,
        onChanged: () => () => {},
        openWith: async (...args: unknown[]) => {
          opened.push(args);
        },
      },
      git: {
        watch: async () => null,
        unwatch: async () => null,
        status: async () => {
          reads++;
          return {
            branch: 'feature/chat-details',
            head: 'abc123',
            upstream: null,
            ahead: 2,
            behind: 1,
            operation: 'none',
            entries: [
              {
                path: 'src/app.ts',
                area: 'staged',
                status: 'modified',
                additions: 4,
                deletions: 1,
              },
              {
                path: 'src/app.ts',
                area: 'unstaged',
                status: 'modified',
                additions: 2,
                deletions: 0,
              },
            ],
          };
        },
        branches: async () => [],
        remotes: async () => remotes,
        historyContext: async () => null,
      },
    },
  });
  const session = insertWorkspaceTab(createWorkspaceSession(workspaceId), tab);
  useAppStore.setState({
    projects: [project],
    workspaceSessions: { [workspaceId]: session },
    workspaceSession: session,
    createTab: async (kind) => {
      if (kind === 'terminal')
        terminalWorkspaces.push(useAppStore.getState().workspaceSession?.workspaceId);
    },
    loadScripts: async () => {},
    scriptsByProject: {},
    scriptRuns: [],
  });
  const root = createRoot(document.getElementById('root')!);
  let headerTabCount = 1;
  const render = (active = true) =>
    flushSync(() =>
      root.render(
        <TooltipProvider>
          <div
            id="surface"
            style={{ width: 800, height: 700 }}
            className="flex flex-col bg-canvas text-foreground"
          >
            <header data-fixture-header className="flex h-10 shrink-0 justify-end">
              <MorphingTabs
                items={Array.from({ length: headerTabCount }, (_, index) => ({
                  id: String(index),
                  label: `Chat ${index}`,
                  content: null,
                }))}
                endContent={
                  <HeaderToolbar>
                    <ChatDetailsHeaderSlot workspaceId={workspaceId} tabId={tab.id} />
                    <ScriptsControl
                      project={project.project}
                      workspaceId={workspaceId}
                      groupId={session.focusedGroupId}
                    />
                  </HeaderToolbar>
                }
              />
            </header>
            <ChatDetailsLayout tab={tab} active={active}>
              <div className="chat-timeline-frame relative min-h-0 min-w-0">
                <div
                  id="scroll"
                  className="chat-timeline-viewport app-scrollbar h-full overflow-auto"
                >
                  <div id="message-lane" className="col-start-1 min-w-0" style={{ height: 1800 }}>
                    <textarea id="draft" defaultValue="preserved draft" />
                    Conversation
                  </div>
                </div>
                <div id="minimap" className="absolute left-0 top-4 w-6" />
              </div>
              <div
                id="composer-lane"
                className="chat-composer-lane col-start-1 row-start-1 h-10 self-end"
              />
            </ChatDetailsLayout>
          </div>
        </TooltipProvider>,
      ),
    );
  render();
  await until(
    () => document.querySelector('[data-chat-details-panel]')?.textContent?.includes('+6'),
    'Git card did not load',
  );
  const card = document.querySelector<HTMLElement>('[data-chat-details-panel]')!;
  document.documentElement.classList.add('dark');
  applyAppearance({ series: 'solarized', overrides: {} }, 'dark');
  await new Promise((resolve) => setTimeout(resolve, 350));
  for (const label of ['This computer', 'feature/chat-details', 'Commit']) {
    const action = Array.from(card.querySelectorAll('button')).find((item) =>
      item.textContent?.includes(label),
    );
    assert(action && !action.disabled, `${label} action is available`);
    const foreground = luminance(getComputedStyle(action).color);
    const background = luminance(getComputedStyle(card).backgroundColor);
    const contrast =
      (Math.max(foreground, background) + 0.05) / (Math.min(foreground, background) + 0.05);
    assert(contrast >= 4.5, `${label} contrast in Solarized dark is only ${contrast.toFixed(2)}`);
  }
  document.documentElement.classList.remove('dark');
  applyAppearance({ series: 'hearth', overrides: {} }, 'light');
  assert(card.textContent?.includes('Changes 1'), 'Staged and unstaged paths were counted twice');
  assert(
    card.textContent?.includes('↑2') && card.textContent?.includes('↓1'),
    'Branch divergence missing',
  );
  const main = document.querySelector<HTMLElement>('#message-lane')!;
  assert(
    main.getBoundingClientRect().right <= card.getBoundingClientRect().left,
    'Card overlaps conversation',
  );
  const layout = document.querySelector<HTMLElement>('[data-chat-details-layout]')!;
  const scrollViewport = document.querySelector<HTMLElement>('#scroll')!;
  assert(
    Math.abs(scrollViewport.getBoundingClientRect().right - layout.getBoundingClientRect().right) <
      1,
    'Scroll viewport must reach the Chat right edge',
  );
  assert(
    document.querySelector('#composer-lane')!.getBoundingClientRect().right <=
      card.getBoundingClientRect().left,
    'Composer overlaps the inline card',
  );
  assert(
    document.querySelector('#minimap')!.getBoundingClientRect().left ===
      layout.getBoundingClientRect().left,
    'Minimap must stay on the Chat left edge',
  );
  const assertLaneAlignment = () => {
    const message = main.getBoundingClientRect();
    const composer = document.querySelector('#composer-lane')!.getBoundingClientRect();
    assert(
      Math.abs(message.left - composer.left) < 1 && Math.abs(message.right - composer.right) < 1,
      `Message and Composer lanes differ: ${message.left}..${message.right} / ${composer.left}..${composer.right}`,
    );
  };
  assertLaneAlignment();
  const originalLaneWidth = main.getBoundingClientRect().width;
  const originalCardWidth = card.getBoundingClientRect().width;
  card.style.width = `${originalCardWidth + 40}px`;
  assert(
    Math.abs(main.getBoundingClientRect().width - (originalLaneWidth - 40)) < 1,
    'Content must follow the actual card width',
  );
  assert(
    scrollViewport.getBoundingClientRect().right === layout.getBoundingClientRect().right,
    'Changing card width moved the scrollbar',
  );
  assertLaneAlignment();
  card.style.width = '';
  const wideTrigger = document.querySelector<HTMLButtonElement>(
    'button[aria-label="Workspace details"]',
  )!;
  flushSync(() => wideTrigger.click());
  if (!matchMedia('(prefers-reduced-motion: reduce)').matches) {
    const exiting = document.querySelector<HTMLElement>('[data-chat-details-panel]');
    assert(
      exiting?.inert && exiting.textContent?.includes('Hearth'),
      'Inline exit did not preserve inert card contents',
    );
  }
  await until(
    () => !document.querySelector('[data-chat-details-panel]'),
    'Inline exit did not unmount',
  );
  wideTrigger.click();
  await until(
    () => document.querySelector('[data-chat-details-panel]'),
    'Inline card did not reopen',
  );
  await new Promise((resolve) => setTimeout(resolve, 250));
  const draft = document.getElementById('draft') as HTMLTextAreaElement;
  const scroll = document.getElementById('scroll')!;
  scroll.scrollTop = 150;
  const button = (label: string) =>
    Array.from(document.querySelectorAll<HTMLButtonElement>('button')).find((element) =>
      element.textContent?.includes(label),
    );
  const applicationTrigger = document.querySelector<HTMLButtonElement>('[data-chat-project-menu]')!;
  const menuItem = (text: string) =>
    [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].find(
      (item) => item.textContent?.trim() === text,
    );
  const selectApplication = async (useDefault = false) => {
    const sub = menuItem('Open in Cursor')!;
    const bounds = sub.getBoundingClientRect();
    sub.dispatchEvent(
      new PointerEvent('pointermove', {
        bubbles: true,
        pointerType: 'mouse',
        clientX: bounds.left + bounds.width / 2,
        clientY: bounds.top + bounds.height / 2,
      }),
    );
    await until(() => menuItem('Cursor'), 'Application submenu did not open on hover');
    await until(() => {
      const item = menuItem('Cursor')!;
      const rect = item.getBoundingClientRect();
      return item.contains(
        document.elementFromPoint(rect.left + rect.width / 2, rect.top + rect.height / 2),
      );
    }, 'Application submenu was clipped or covered');
    (useDefault ? sub : menuItem('Cursor')!).click();
  };
  applicationTrigger.click();
  await until(() => menuItem('Open in Cursor'), 'Project menu did not open');
  assert(
    menuItem('Open repository on GitHub')?.hasAttribute('data-disabled'),
    'Missing remote should disable repository action',
  );
  await selectApplication();
  await until(() => opened.length === 1, 'Open in action failed');
  assert(
    opened[0]![0] === workspaceId && opened[0]![1] === '',
    'Open in action targeted the wrong workspace',
  );
  await until(
    () => !document.querySelector('[role="menuitem"]'),
    'Application selection left the menu open',
  );
  for (let cycle = 0; cycle < 3; cycle++) {
    applicationTrigger.click();
    await until(
      () =>
        document
          .querySelector('[data-slot="context-menu-content"]')
          ?.getAttribute('data-morph-ready') === 'true',
      'Repeated menu opening did not prepare animation',
    );
    const surface = document.querySelector<HTMLElement>(
      '[data-slot="context-menu-motion-surface"]',
    )!;
    await new Promise((resolve) => setTimeout(resolve, 40));
    const enteringClip = getComputedStyle(surface).clipPath;
    await new Promise((resolve) => setTimeout(resolve, 350));
    const expandedClip = getComputedStyle(surface).clipPath;
    if (!matchMedia('(prefers-reduced-motion: reduce)').matches) {
      assert(enteringClip !== expandedClip, `Opening morph missing on cycle ${cycle}`);
    }
    flushSync(() => applicationTrigger.click());
    await new Promise((resolve) => setTimeout(resolve, 40));
    if (!matchMedia('(prefers-reduced-motion: reduce)').matches) {
      assert(
        surface.isConnected && getComputedStyle(surface).clipPath !== expandedClip,
        `Closing morph missing on cycle ${cycle}`,
      );
    }
    await until(
      () => !document.querySelector('[role="menuitem"]'),
      'Repeated menu closing did not finish',
    );
  }
  applicationTrigger.click();
  await until(
    () => document.querySelector('[role="menuitem"]'),
    'Menu did not open for pointer race',
  );
  await wait();
  applicationTrigger.dispatchEvent(
    new PointerEvent('pointerdown', { bubbles: true, pointerType: 'mouse', button: 0 }),
  );
  await until(
    () => applicationTrigger.getAttribute('aria-expanded') === 'false',
    'Outside pointer dismissal did not occur',
  );
  applicationTrigger.dispatchEvent(new MouseEvent('click', { bubbles: true, detail: 1 }));
  await new Promise((resolve) => setTimeout(resolve, 200));
  assert(
    applicationTrigger.getAttribute('aria-expanded') === 'false',
    'Pointer click reopened the dismissed menu',
  );
  applicationTrigger.click();
  await until(
    () => document.querySelector('[role="menuitem"]')?.textContent?.includes('Cursor'),
    'Application menu did not open from the arrow',
  );
  applicationTrigger.click();
  await until(
    () => applicationTrigger.getAttribute('aria-expanded') === 'false',
    'Second trigger click did not close the menu',
  );
  await until(
    () => !document.querySelector('[role="menuitem"]'),
    'Menu reopened after the second click',
  );
  applicationTrigger.click();
  await until(
    () => document.querySelector('[role="menuitem"]'),
    'Third trigger click did not reopen the menu',
  );
  await selectApplication(true);
  await until(() => opened.length === 2, 'Parent menu click did not open the default application');
  await until(
    () => applicationTrigger.getAttribute('aria-expanded') === 'false',
    'Application menu did not close',
  );
  assert(
    opened[1]![0] === workspaceId && opened[1]![2] === 'cursor',
    'Parent menu targeted the wrong workspace or application',
  );
  await until(() => !document.querySelector('[role="menuitem"]'), 'Menu did not finish closing');
  remotes = [
    {
      name: 'origin',
      fetchUrl: 'git@github.com:acme/hearth.git',
      pushUrl: '',
      headBranch: null,
      branches: [],
    },
  ];
  invalidateSourceControlData(workspaceId, 'refs');
  applicationTrigger.click();
  await until(
    () =>
      menuItem('Open repository on GitHub') &&
      !menuItem('Open repository on GitHub')!.hasAttribute('data-disabled'),
    'GitHub remote did not enable repository action',
  );
  menuItem('Open repository on GitHub')!.click();
  await until(() => urls.length === 1, 'Repository action did not open');
  assert(urls[0] === 'https://github.com/acme/hearth', 'Repository URL retained SSH transport');
  await until(() => !document.querySelector('[role="menuitem"]'), 'Repository menu did not close');
  applicationTrigger.click();
  await until(() => menuItem('Copy Path'), 'Copy path action missing');
  menuItem('Copy Path')!.click();
  await until(() => copied.length === 1, 'Copy path action failed');
  assert(copied[0] === project.workspaces[0]!.path, 'Copied the wrong workspace path');
  await until(() => !document.querySelector('[role="menuitem"]'), 'Copy menu did not close');
  applicationTrigger.click();
  await until(() => menuItem('Open in Terminal'), 'Terminal action missing');
  menuItem('Open in Terminal')!.click();
  await until(() => terminalWorkspaces.length === 1, 'Terminal action failed');
  assert(terminalWorkspaces[0] === workspaceId, 'Terminal targeted another workspace');
  await until(() => !document.querySelector('[role="menuitem"]'), 'Terminal menu did not close');
  const surface = document.getElementById('surface')!;
  surface.style.width = '799px';
  await until(
    () => !document.querySelector('[data-chat-details-panel]'),
    'Narrow mode kept the card',
  );
  assert(
    Math.abs(main.getBoundingClientRect().width - scrollViewport.clientWidth) < 1,
    'Popup mode still reserves a card column',
  );
  assert(
    document.getElementById('draft') === draft &&
      draft.value === 'preserved draft' &&
      scroll.scrollTop === 150,
    'Resize recreated or reset conversation',
  );
  assertLaneAlignment();
  const trigger = document.querySelector<HTMLButtonElement>(
    'button[aria-label="Workspace details"]',
  )!;
  assert(trigger.closest('[data-fixture-header]'), 'Details button is not in the tabs header');
  assert(
    !document.querySelector('[data-chat-details-layout] button[aria-label="Workspace details"]'),
    'Conversation still contains the details button',
  );
  trigger.click();
  await until(
    () => document.querySelector<HTMLButtonElement>('[data-chat-project-menu]'),
    'Narrow card did not open',
  );
  if (!matchMedia('(prefers-reduced-motion: reduce)').matches) {
    const opening = document.querySelector<HTMLElement>('[data-chat-details-popup]')!;
    const animation = opening.getAnimations()[0];
    assert(animation, 'Popup has no entrance animation');
    animation.pause();
    animation.currentTime = 30;
    await new Promise(requestAnimationFrame);
    const early = new DOMMatrixReadOnly(getComputedStyle(opening).transform).m41;
    animation.currentTime = 160;
    await new Promise(requestAnimationFrame);
    const late = new DOMMatrixReadOnly(getComputedStyle(opening).transform).m41;
    assert(early > late && late >= 0, 'Popup does not slide left during entrance');
    animation.finish();
  }

  const checkPopupBounds = async () => {
    await new Promise((resolve) => setTimeout(resolve, 200));
    const bounds = document.querySelector('[data-chat-details-layout]')!.getBoundingClientRect();
    const popupElement = document.querySelector<HTMLElement>('[data-chat-details-popup]')!;
    assert(
      popupElement.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true }),
      'Open popup becomes invisible after positioning',
    );
    const popup = popupElement.getBoundingClientRect();
    assert(
      Math.abs(popup.right - (bounds.right - 12)) < 2,
      'Popup follows the header instead of the Chat right edge',
    );
    assert(Math.abs(popup.top - (bounds.top + 12)) < 2, 'Popup is not anchored inside Chat');
    assert(
      popup.left >= bounds.left && popup.bottom <= bounds.bottom,
      'Popup escapes the Chat bounds',
    );
  };
  await checkPopupBounds();
  trigger.click();
  await until(
    () => trigger.getAttribute('aria-expanded') === 'false',
    'Second click did not close details',
  );
  const closingPopup = document.querySelector<HTMLElement>('[data-chat-details-popup]');
  if (!matchMedia('(prefers-reduced-motion: reduce)').matches) {
    assert(
      closingPopup?.textContent?.includes('Hearth'),
      'Exit removed card contents before animation completed',
    );
    assert(closingPopup.inert, 'Closing popup remained interactive');
    const animation = closingPopup.getAnimations()[0];
    assert(animation, 'Popup has no exit animation');
    animation.pause();
    animation.currentTime = 30;
    await new Promise(requestAnimationFrame);
    const early = new DOMMatrixReadOnly(getComputedStyle(closingPopup).transform).m41;
    animation.currentTime = 120;
    await new Promise(requestAnimationFrame);
    const late = new DOMMatrixReadOnly(getComputedStyle(closingPopup).transform).m41;
    assert(late > early && early >= 0, 'Popup does not slide right during dismissal');
    animation.finish();
  }
  await until(
    () => !document.querySelector('[data-chat-details-popup]'),
    'Popup exit did not finish',
  );
  trigger.click();
  await until(() => trigger.getAttribute('aria-expanded') === 'true', 'Details failed to reopen');
  await checkPopupBounds();
  surface.style.height = '260px';
  surface.style.width = '250px';
  await checkPopupBounds();
  surface.style.height = '700px';
  surface.style.width = '680px';
  await checkPopupBounds();

  button('Commit')!.click();
  await until(
    () => document.querySelector('[role="dialog"] input, [role="dialog"] textarea'),
    'Commit dialog did not open from nested card',
  );
  assert(
    document.querySelector('[role="dialog"]')?.textContent?.includes('Commit'),
    'Commit dialog was dismissed by parent',
  );
  button('Cancel')!.click();
  await until(
    () => !document.querySelector('[data-slot=dialog-content]'),
    'Commit dialog failed to close',
  );
  await new Promise((resolve) => setTimeout(resolve, 200));
  document.activeElement?.dispatchEvent(
    new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }),
  );
  await until(
    () => trigger.getAttribute('aria-expanded') === 'false',
    'Escape did not close details',
  );
  await until(
    () => document.activeElement === trigger,
    'Escape did not restore trigger focus after exit',
  );
  surface.style.width = '800px';
  await until(
    () => document.querySelector('[data-chat-details-panel]'),
    'Wide mode did not restore inline card',
  );
  document.documentElement.classList.add('dark');
  document.documentElement.style.setProperty('--ui-font-size', '16px');
  await wait();
  const resizedCard = document.querySelector<HTMLElement>('[data-chat-details-panel]')!;
  assert(resizedCard.scrollWidth <= resizedCard.clientWidth, 'Card overflowed at larger font size');
  for (const fontSize of ['11px', '16px']) {
    document.documentElement.classList.remove('dark');
    document.documentElement.style.setProperty('--ui-font-size', fontSize);
    flushSync(() =>
      useAppStore.setState({
        projects: [
          {
            ...project,
            project: {
              ...project.project,
              name: 'A very long project name that must leave room for its menu',
            },
            workspaces: [
              {
                ...project.workspaces[0]!,
                path: '/Users/developer/projects/a-very-long-parent-directory/hearth',
                displayName:
                  'A very long workspace name that should truncate without moving adjacent controls',
              },
            ],
          },
        ],
      }),
    );
    await wait();
    const measured = document.querySelector<HTMLElement>('[data-chat-details-panel]')!;
    assert(measured.scrollWidth <= measured.clientWidth, 'Long workspace name overflowed');
    const projectRow = document.querySelector<HTMLElement>('[data-chat-project-menu]')!;
    assert(projectRow.title.startsWith('~/projects/'), 'Home directory was not abbreviated');
    assert(
      !projectRow.textContent?.includes('/Users/developer'),
      'Home directory leaked into the displayed path',
    );
    const name = projectRow.querySelector<HTMLElement>('[data-chat-project-name]')!;
    const path = projectRow.querySelector<HTMLElement>('[data-chat-project-path]')!;
    assert(
      Math.abs(name.getBoundingClientRect().top - path.getBoundingClientRect().top) < 1 &&
        name.getBoundingClientRect().right <= path.getBoundingClientRect().left,
      'Project name and path must share one line without overlapping',
    );
    const prefix = path.firstElementChild as HTMLElement;
    const directory = path.lastElementChild as HTMLElement;
    assert(prefix.scrollWidth > prefix.clientWidth, 'Long parent path was not truncated');
    assert(directory.scrollWidth <= directory.clientWidth, 'Final directory lost priority');
    assert(
      directory.getBoundingClientRect().right <=
        projectRow.lastElementChild!.getBoundingClientRect().left,
      'Directory must leave room for the project menu icon',
    );
  }
  flushSync(() =>
    useAppStore.setState({
      projects: [
        { ...project, workspaces: [{ ...project.workspaces[0]!, availability: 'unavailable' }] },
      ],
    }),
  );
  await wait();
  assert(
    !button('Commit') &&
      !document.querySelector<HTMLButtonElement>('[data-chat-project-menu]') &&
      document.body.textContent?.includes('Workspace unavailable'),
    'Unavailable workspace exposed actions',
  );
  flushSync(() =>
    useAppStore.setState({
      projects: [{ ...project, project: { ...project.project, vcs: 'none' } }],
    }),
  );
  await wait();
  assert(
    !button('Commit') && !button('Workspace changes'),
    'Non-Git workspace exposed Git actions',
  );
  const remoteBinding = ProjectHostBindingSchema.parse({
    id: 'details-ssh-binding',
    projectId: project.project.id,
    host: { kind: 'ssh', connectionProfileId: 'details-ssh-host' },
    rootPath: '/home/dev/hearth',
    workRootPath: null,
    vcs: 'git',
    state: 'ready',
    pathFlavor: 'posix',
    label: 'Build host',
    createdAt: tab.createdAt,
    updatedAt: tab.createdAt,
  });
  flushSync(() => {
    useSshWorkspaceState.setState({
      connections: {
        'details-ssh-host': SshConnectionStateSchema.parse({
          connectionProfileId: 'details-ssh-host',
          generation: crypto.randomUUID(),
          status: 'connected',
        }),
      },
    });
    useAppStore.setState({
      projects: [
        {
          ...project,
          hostBindings: [remoteBinding],
          workspaces: [
            {
              ...project.workspaces[0]!,
              bindingId: remoteBinding.id,
              path: remoteBinding.rootPath,
            },
          ],
        },
      ],
    });
  });
  await wait();
  const remoteTrigger = document.querySelector<HTMLButtonElement>('[data-chat-project-menu]')!;
  remoteTrigger.click();
  await until(() => menuItem('Open in Cursor'), 'Remote project menu did not open');
  const remoteOpen = menuItem('Open in Cursor')!;
  assert(
    remoteOpen.hasAttribute('data-disabled'),
    'Remote native application action remained enabled',
  );
  const opensBefore = opened.length;
  remoteOpen.click();
  remoteOpen.dispatchEvent(
    new PointerEvent('pointermove', { bubbles: true, pointerType: 'mouse' }),
  );
  remoteOpen.dispatchEvent(new KeyboardEvent('keydown', { bubbles: true, key: 'ArrowRight' }));
  await new Promise((resolve) => setTimeout(resolve, 350));
  assert(
    opened.length === opensBefore && !menuItem('Cursor'),
    'Remote action invoked native open or exposed application submenu',
  );
  for (const label of ['Open repository on GitHub', 'Copy Path', 'Open in Terminal'])
    assert(
      menuItem(label) && !menuItem(label)!.hasAttribute('data-disabled'),
      `Remote action was disabled: ${label}`,
    );
  menuItem('Copy Path')!.click();
  await until(() => copied.at(-1) === remoteBinding.rootPath, 'Remote path copy failed');
  await until(() => !document.querySelector('[role="menuitem"]'), 'Remote menu did not close');
  flushSync(() => useAppStore.setState({ projects: [project] }));
  document.documentElement.classList.add('dark');
  render(false);
  const previousReads = reads;
  clearSourceControlData();
  await wait();
  assert(
    reads === previousReads && !document.querySelector('[data-chat-details-panel]'),
    'Hidden Chat continued to fetch',
  );
  render();
  await until(() => document.querySelector('[data-chat-details-panel]'), 'Card did not return');
  await new Promise((resolve) => setTimeout(resolve, 500));
  // Exercise the actual launchers through the overflow menu without replacing the conversation.
  headerTabCount = 10;
  render();
  const overflow = () => document.querySelector<HTMLButtonElement>('[data-header-more]')!;
  await until(
    () => document.querySelector('[data-header-action="details"][data-overflow="true"]'),
    'Details launcher did not overflow',
  );
  const openOverflow = async () => {
    overflow().dispatchEvent(
      new PointerEvent('pointerdown', { bubbles: true, pointerType: 'mouse', button: 0 }),
    );
    overflow().dispatchEvent(new MouseEvent('click', { bubbles: true, detail: 1 }));
    await until(
      () => document.querySelector('[role="menuitemcheckbox"]'),
      'Overflow menu did not open',
    );
  };
  const overflowItem = (label: string) =>
    Array.from(document.querySelectorAll<HTMLElement>('[role="menuitemcheckbox"]')).find(
      (item) => item.textContent === label,
    );
  await openOverflow();
  overflowItem(trigger.getAttribute('aria-label')!)!.click();
  await until(
    () => !document.querySelector('[data-chat-details-panel]'),
    'Overflow did not toggle inline details',
  );
  await openOverflow();
  overflowItem(trigger.getAttribute('aria-label')!)!.click();
  await until(
    () => document.querySelector('[data-chat-details-panel]'),
    'Overflow did not restore inline details',
  );
  surface.style.width = '600px';
  await until(
    () => !document.querySelector('[data-chat-details-panel]'),
    'Narrow layout did not hide inline details',
  );
  await openOverflow();
  overflowItem(trigger.getAttribute('aria-label')!)!.click();
  await until(
    () => document.querySelector('[data-chat-details-popup]'),
    'Overflow did not open narrow details',
  );
  const popup = document.querySelector<HTMLElement>('[data-chat-details-popup]')!;
  assert(
    popup.getBoundingClientRect().right <= surface.getBoundingClientRect().right,
    'Overflow details escaped Chat bounds',
  );
  const outsideInput = document.querySelector<HTMLTextAreaElement>('#draft')!;
  await new Promise((resolve) => setTimeout(resolve, 250));
  outsideInput.dispatchEvent(
    new PointerEvent('pointerdown', { bubbles: true, pointerType: 'mouse', button: 0 }),
  );
  outsideInput.focus();
  outsideInput.click();
  await until(
    () => !document.querySelector('[data-chat-details-popup]'),
    'Outside click did not close overflow details',
  );
  await new Promise((resolve) => setTimeout(resolve, 250));
  assert(document.activeElement === outsideInput, 'Details stole focus from the outside input');
  await openOverflow();
  overflowItem(trigger.getAttribute('aria-label')!)!.click();
  await until(
    () => document.querySelector('[data-chat-details-popup]'),
    'Overflow details did not reopen after outside dismissal',
  );
  document.querySelector<HTMLElement>('[data-chat-details-popup] button')?.focus();
  document.activeElement!.dispatchEvent(
    new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }),
  );
  await until(() => document.activeElement === overflow(), 'Details did not restore focus to More');
  await openOverflow();
  const scriptsLabel = document
    .querySelector('[data-header-action="scripts"] button')!
    .getAttribute('aria-label')!;
  overflowItem(scriptsLabel)!.click();
  await until(
    () => document.querySelector('[data-scripts-popover]'),
    'Overflow did not open Scripts',
  );
  const scriptsPanel = document.querySelector<HTMLElement>('[data-scripts-popover]')!;
  await new Promise((resolve) => setTimeout(resolve, 400));
  assert(
    Math.abs(
      scriptsPanel.getBoundingClientRect().right - overflow().getBoundingClientRect().right,
    ) < 8,
    'Scripts did not anchor to More',
  );
  document.activeElement!.dispatchEvent(
    new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }),
  );
  await until(() => document.activeElement === overflow(), 'Scripts did not restore focus to More');
  console.log(
    'CHAT_DETAILS:PASS layout, retention, workspace binding, stats, nested dialog and keyboard focus',
  );
}
void run().catch((error) => console.log(`CHAT_DETAILS:FAIL ${error.stack ?? error}`));
