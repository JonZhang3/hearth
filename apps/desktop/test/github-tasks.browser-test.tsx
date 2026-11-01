import '../src/renderer/index.css';
import { createRoot } from 'react-dom/client';
import { useRef, useState } from 'react';
import { WorkspaceSurfacePlane } from '../src/renderer/features/shell/workspace-tab-surfaces';
import { flushSync } from 'react-dom';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { initializeI18n } from '../src/renderer/i18n';
import { useAppStore } from '../src/renderer/store/app-store';
import { PluginsSettings } from '../src/renderer/features/settings/plugins-settings';
import { GitHubTasks } from '../src/renderer/features/github/github-tasks';
import { useGitHubState } from '../src/renderer/features/github/github-state';
import type {
  GitHubCommand,
  GitHubResult,
  ProjectWithWorkspaces,
  WorkspaceId,
} from '@hearth/contracts';
const wait = () => new Promise((resolve) => setTimeout(resolve, 40));
function assert(value: unknown, message: string): asserts value {
  if (!value) throw new Error(message);
}
async function until(check: () => unknown, message: string) {
  const end = Date.now() + 12000;
  while (!check()) {
    if (Date.now() > end) throw new Error(message);
    await wait();
  }
}
async function run() {
  await initializeI18n(['en']);
  const workspaceId = 'github-workspace' as WorkspaceId;
  const connection = {
    id: 'github',
    kind: 'native',
    configured: true,
    enabled: true,
    login: 'alice',
    email: 'alice@example.com',
    expiresAt: null,
    installationUrl: null,
  } as const;
  const calls: GitHubCommand[] = [];
  let releaseOld!: (value: GitHubResult) => void;
  Object.defineProperty(window, 'hearth', {
    configurable: true,
    value: {
      getPlatform: () => 'darwin',
      github: {
        execute: async (command: GitHubCommand): Promise<GitHubResult> => {
          calls.push(command);
          if (command.action === 'status') return { connection };
          if (command.action === 'discover')
            return {
              mapping: {
                workspaceId,
                repository: {
                  id: 2,
                  fullName: 'alice/app',
                  defaultBranch: 'main',
                  fork: true,
                  parent: 'team/app',
                  source: 'team/app',
                  canPush: true,
                  private: false,
                },
                target: 'team/app',
                pushRepository: 'alice/app',
              },
            };
          if (command.action === 'search') {
            if (command.query.includes('old'))
              return new Promise((resolve) => {
                releaseOld = resolve;
              });
            return {
              items: [
                {
                  id: 1,
                  number: 7,
                  repository: 'team/app',
                  title: 'Latest issue',
                  body: '',
                  url: 'https://github.com/team/app/issues/7',
                  state: 'open',
                  author: 'bob',
                  updatedAt: '2026-11-01',
                  labels: [],
                  draft: false,
                  kind: 'issue',
                },
              ],
              total: 1,
            };
          }
          return {};
        },
      },
    },
  });
  useAppStore.setState({
    projects: [
      {
        project: {
          id: 'github-project',
          name: 'Fork project',
          vcs: 'git',
          rootPath: '/test',
          createdAt: '',
          updatedAt: '',
        },
        workspaces: [
          {
            id: workspaceId,
            projectId: 'github-project',
            path: '/test',
            branch: 'feature',
            head: null,
            isMainWorktree: true,
            availability: 'available',
          },
        ],
      },
    ] as ProjectWithWorkspaces[],
  });
  useGitHubState.setState({ connection, tasksOpen: true });
  let setActive!: (value: boolean) => void;
  function Fixture() {
    const [active, update] = useState(true);
    setActive = update;
    const planeRoot = useRef<HTMLDivElement>(null);
    return (
      <TooltipProvider>
        <div ref={planeRoot}>
          <WorkspaceSurfacePlane
            hidden={active}
            anchorRevision="fixture"
            tabIds={[]}
            layoutRootRef={planeRoot}
          >
            <div style={{ visibility: 'visible' }}>
              <input data-retained-draft defaultValue="kept draft" />
            </div>
          </WorkspaceSurfacePlane>
        </div>
        <GitHubTasks active={active} />
      </TooltipProvider>
    );
  }
  const root = createRoot(document.getElementById('root')!, {
    onUncaughtError: (error) => console.log(`GITHUB_TASKS:FAIL ${String(error)}`),
  });
  flushSync(() => root.render(<Fixture />));
  await until(
    () => document.body.textContent?.includes('Latest issue'),
    'Task list failed to load',
  );
  const retained = document.querySelector<HTMLInputElement>('[data-retained-draft]')!;
  assert(
    !retained.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true }),
    'Tasks leaked retained content with explicit visibility',
  );
  const search = document.querySelector<HTMLInputElement>(
    'input[aria-label="GitHub search query"]',
  )!;
  const input = (value: string) => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(search, value);
    search.dispatchEvent(new Event('input', { bubbles: true }));
  };
  input('is:issue is:open label:"needs review"');
  await until(
    () => calls.some((c) => c.action === 'search' && c.query.includes('needs review')),
    'Expression did not reach Runtime',
  );
  const mine = [...document.querySelectorAll('button')].find(
    (b) => b.textContent === 'Assigned to me',
  )!;
  mine.click();
  await until(
    () => search.value.includes('assignee:@me'),
    'Quick filter did not update expression',
  );
  assert(search.value.includes('label:"needs review"'), 'Quick filter erased unrelated filters');
  input('is:issue old');
  await until(() => releaseOld, 'Old request not dispatched');
  input('is:issue new');
  await until(
    () => calls.some((c) => c.action === 'search' && c.query.includes('new')),
    'New request not dispatched',
  );
  releaseOld({ items: [], total: 0 });
  await wait();
  assert(document.body.textContent?.includes('Latest issue'), 'Late response replaced new results');
  flushSync(() => setActive(false));
  assert(
    retained.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true }),
    'Returning to Workbench did not restore retained content',
  );
  assert(
    retained === document.querySelector('[data-retained-draft]') && retained.value === 'kept draft',
    'Task navigation remounted the retained draft',
  );
  const count = calls.length;
  await new Promise((resolve) => setTimeout(resolve, 400));
  assert(calls.length === count, 'Hidden tasks continued fetching');
  flushSync(() => setActive(true));
  assert(search.value === 'is:issue new', 'Returning to tasks lost query');
  const filters = [...document.querySelectorAll('button')].find(
    (b) => b.textContent === 'Filters',
  )!;
  filters.click();
  await until(() => document.body.textContent?.includes('Assignee'), 'Filter popover did not open');
  document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
  const execute = window.hearth.github.execute;
  window.hearth.github.execute = async (command) => {
    if (command.action === 'detail') {
      const result = await execute({
        action: 'search',
        workspaceIds: [workspaceId],
        scope: 'target',
        kind: 'issue',
        query: 'is:issue',
        page: 1,
      });
      return { item: result.items![0] };
    }
    if (command.action === 'preparePull') {
      const result = await execute({ action: 'discover', workspaceId });
      return {
        mapping: { ...result.mapping!, pushRepository: null },
        pull: {
          head: 'feature',
          headSha: 'abc',
          base: 'main',
          target: 'team/app',
          pushRepository: 'team/app',
          dirty: false,
          ahead: 0,
        },
      };
    }
    return execute(command);
  };
  await until(
    () =>
      [...document.querySelectorAll('button')].some(
        (b) => b.textContent?.includes('Latest issue') && !b.disabled,
      ),
    'Issue unavailable',
  );
  [...document.querySelectorAll('button')]
    .find((b) => b.textContent?.includes('Latest issue'))!
    .click();
  await until(
    () => [...document.querySelectorAll('button')].some((b) => b.textContent === 'Start working'),
    'Issue detail unavailable',
  );
  [...document.querySelectorAll('button')].find((b) => b.textContent === 'Start working')!.click();
  await until(
    () =>
      [...document.querySelectorAll<HTMLButtonElement>('[role="dialog"] button')].some(
        (b) => b.textContent === 'Start working' && !b.disabled,
      ),
    'Starting local work incorrectly requires a writable fork',
  );
  root.unmount();
  let pluginConnection: NonNullable<GitHubResult['connection']> = {
    ...connection,
    enabled: false,
    login: null,
  };
  let releaseAuthorization!: () => void;
  window.hearth.github.execute = async (command) => {
    calls.push(command);
    if (command.action === 'authorize')
      return {
        authorization: {
          sessionId: '00000000-0000-4000-8000-000000000001',
          userCode: 'TEST-CODE',
          verificationUrl: 'https://github.com/login/device',
          interval: 10,
          expiresAt: Date.now() + 60000,
        },
      };
    if (command.action === 'poll') {
      await new Promise<void>((resolve) => {
        releaseAuthorization = resolve;
      });
      pluginConnection = { ...connection };
    }
    if (command.action === 'disconnect') pluginConnection = { ...pluginConnection, login: null };
    if (command.action === 'enable')
      pluginConnection = { ...pluginConnection, enabled: command.enabled };
    return { connection: pluginConnection };
  };
  useGitHubState.setState({ connection: pluginConnection });
  Object.defineProperty(window.hearth, 'plugins', {
    configurable: true,
    value: {
      list: async () => [],
      onChanged: () => () => {},
    },
  });
  function PluginHarness() {
    return (
      <TooltipProvider>
        <PluginsSettings />
      </TooltipProvider>
    );
  }
  const pluginRoot = createRoot(document.getElementById('root')!);
  flushSync(() => pluginRoot.render(<PluginHarness />));
  const button = (label: string) =>
    document.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`);
  await until(() => button('Install GitHub'), 'GitHub-only category did not render');
  assert(
    button('Install GitHub')!.closest('section[aria-labelledby="plugins-development-title"]'),
    'GitHub is outside Developer tools',
  );
  const rowButton = document.querySelector<HTMLButtonElement>(
    'button[aria-label*="GitHub"]:not([aria-label="Install GitHub"])',
  )!;
  assert(rowButton, 'Plugin row is not keyboard accessible');
  rowButton.click();
  await until(
    () => document.body.textContent?.includes('Repository access'),
    'Uninstalled plugin row did not open details',
  );
  [...document.querySelectorAll('button')]
    .find((b) => b.getAttribute('aria-label') === 'Back to plugins')!
    .click();
  await until(() => button('Install GitHub'), 'Back did not restore plugin list');
  button('Install GitHub')!.click();
  await until(
    () => document.body.textContent?.includes('TEST-CODE'),
    'Install did not start device authorization',
  );
  await until(() => releaseAuthorization, 'Authorization did not poll');
  releaseAuthorization();
  await until(
    () => document.body.textContent?.includes('Connected account'),
    'Authorization did not open details',
  );
  assert(document.body.textContent?.includes('@alice'), 'Details did not show connected user');
  assert(
    document.body.textContent?.includes('alice@example.com'),
    'Details did not show account email',
  );
  [...document.querySelectorAll('button')]
    .find((b) => b.getAttribute('aria-label') === 'Back to plugins')!
    .click();
  await until(() => button('GitHub options'), 'Installed plugin did not show more menu');
  button('GitHub options')!.dispatchEvent(
    new PointerEvent('pointerdown', {
      bubbles: true,
      button: 0,
      pointerType: 'mouse',
      ctrlKey: false,
    }),
  );
  await until(
    () =>
      [...document.querySelectorAll('[role="menuitem"]')].some(
        (x) => x.textContent === 'Uninstall',
      ),
    'Plugin menu did not open',
  );
  Array.from(document.querySelectorAll<HTMLElement>('[role="menuitem"]'))
    .find((x) => x.textContent === 'Uninstall')!
    .click();
  await until(() => button('Install GitHub'), 'Uninstall did not restore install action');
  assert(!useGitHubState.getState().connection?.enabled, 'Uninstall left GitHub enabled');
  pluginRoot.unmount();
  const originalProject = useAppStore.getState().projects[0]!;
  useAppStore.setState({
    projects: [
      {
        ...originalProject,
        workspaces: [
          { ...originalProject.workspaces[0]!, bindingId: 'local' },
          {
            ...originalProject.workspaces[0]!,
            id: 'remote-workspace' as WorkspaceId,
            bindingId: 'remote',
          },
        ],
      },
    ],
  });
  window.hearth.github.execute = async (command) =>
    command.action === 'discover' ? { candidates: [] } : { connection };
  useGitHubState.setState({ connection, tasksOpen: true });
  const emptyRoot = createRoot(document.getElementById('root')!);
  flushSync(() =>
    emptyRoot.render(
      <TooltipProvider>
        <GitHubTasks />
      </TooltipProvider>,
    ),
  );
  await until(
    () => document.body.textContent?.includes('No accessible GitHub repositories'),
    'Missing repositories have no empty state',
  );
  assert(
    !document.querySelector('button[aria-label="Back"]'),
    'Top-level Tasks still has a redundant Back control',
  );
  const notices = document.querySelector('details')!;
  assert(notices && !notices.open, 'Repository notices should be collapsed initially');
  notices.open = true;
  assert(
    [...notices.querySelectorAll('p')].filter((p) => p.textContent?.includes('No GitHub remote'))
      .length === 1,
    'Missing remote notice is duplicated across bindings',
  );
  notices.open = false;
  emptyRoot.unmount();
  const detailRoot = createRoot(document.getElementById('root')!);
  flushSync(() => detailRoot.render(<PluginHarness />));
  await until(
    () => document.querySelector('button[aria-label="View details for GitHub"]'),
    'Plugin row missing before detail preview',
  );
  document
    .querySelector<HTMLButtonElement>('button[aria-label="View details for GitHub"]')!
    .click();
  await until(
    () => document.querySelector('[data-slot="breadcrumb-page"]'),
    'Plugin details missing shared breadcrumb',
  );
  assert(
    document.querySelector('[data-slot="breadcrumb-page"]')!.textContent === 'GitHub',
    'Breadcrumb current page incorrect',
  );
  console.log(
    'GITHUB_TASKS:PASS project scoping, filter preservation, stale responses and retained navigation',
  );
}
void run().catch((error) => console.log(`GITHUB_TASKS:FAIL ${error.stack ?? error}`));
