import '../src/renderer/index.css';
import { ChatActivitySchema, ThreadIdSchema } from '@hearth/contracts';
import { mountResponseFixture } from './chat-response.browser-test';
import { useAppStore } from '../src/renderer/store/app-store';
import {
  ChatToolContext,
  useChatToolWorkspace,
} from '../src/renderer/features/chat/chat-tool-context';
import { flushSync } from 'react-dom';
import { createRoot } from 'react-dom/client';
import { ImageViewer } from '../src/renderer/features/files/image-viewer';
import { toast } from '@hearth/ui/components/sonner';

function ToolFileNavigationProbe({ path }: { path: string }) {
  const { onOpenFile } = useChatToolWorkspace(threadId);
  return <button onClick={() => onOpenFile(path, 12, 3)}>Open tool file</button>;
}

const wait = () => new Promise((resolve) => setTimeout(resolve, 350));
const threadId = ThreadIdSchema.parse('fixture-chat');
const checks: string[] = [];
function check(name: string, condition: boolean) {
  if (!condition) throw new Error(name);
  checks.push(name);
}
async function run() {
  await mountResponseFixture();
  const host = document.body.lastElementChild as HTMLElement;
  host.style.cssText = 'height:0;flex:1';
  const current = useAppStore.getState().chatThreads[threadId]!;
  const at = new Date().toISOString();
  const activity = ChatActivitySchema.parse({
    id: 'compound',
    threadId,
    turnId: 'layout-turn',
    ordinal: 1,
    kind: 'tool',
    eventType: 'item.completed',
    status: 'done',
    title: 'Read files',
    detail: 'line one\nline two',
    createdAt: at,
    updatedAt: at,
    payload: {
      toolName: 'commandExecution',
      itemType: 'command',
      action: 'run',
      status: 'completed',
      target: 'read files',
      data: {
        item: {
          commandActions: Array.from({ length: 5 }, (_, index) => ({
            type: 'read',
            command: 'cat file',
            path:
              index === 0
                ? `node_modules/${'long-package-name/'.repeat(15)}index.ts`
                : `src/file-${index}.tsx`,
          })),
        },
      },
    },
  });
  useAppStore.setState({
    chatThreads: {
      [threadId]: {
        ...current,
        status: 'idle',
        snapshot: { ...current.snapshot!, messages: [], activities: [activity] },
      },
    },
  });
  await wait();
  const header = document.querySelector<HTMLButtonElement>('.chat-tool-tree-header button')!;
  if (header.getAttribute('aria-expanded') !== 'true') header.click();
  await wait();
  for (const width of [760, 420]) {
    host.style.width = `${width}px`;
    await wait();
    const rows = [...host.querySelectorAll<HTMLElement>('.chat-tool-tree-step')];
    check(`${width}: five visible branches`, rows.length === 5);
    check(
      `${width}: only final branch ends rail`,
      rows.filter((row) => row.hasAttribute('data-last')).length === 1 &&
        rows.at(-1)!.hasAttribute('data-last'),
    );
    for (const row of rows) {
      const button = row.querySelector<HTMLElement>('[role="button"]')!;
      const label = button.firstElementChild as HTMLElement;
      const chip = button.querySelector<HTMLElement>('.group\\/path')!;
      check(
        `${width}: label does not overlap path`,
        label.getBoundingClientRect().right <= chip.getBoundingClientRect().left,
      );
      check(`${width}: row fits available width`, button.scrollWidth <= button.clientWidth + 1);
      check(`${width}: branch exists`, getComputedStyle(row, '::after').content === '""');
    }
  }
  for (const status of ['failed', 'done', 'running'] as const) {
    const state = useAppStore.getState().chatThreads[threadId]!;
    useAppStore.setState({
      chatThreads: {
        [threadId]: {
          ...state,
          snapshot: {
            ...state.snapshot!,
            activities: [
              {
                ...activity,
                status,
                payload: {
                  ...activity.payload,
                  status:
                    status === 'done'
                      ? 'completed'
                      : status === 'running'
                        ? 'inProgress'
                        : 'failed',
                  exitCode: status === 'failed' ? 1 : 0,
                },
              },
            ],
          },
        },
      },
    });
    await wait();
    const summary = host.querySelector<HTMLElement>('[data-command-summary]');
    check(
      `${status}: completed commands do not add a redundant heading`,
      !!summary === (status !== 'done'),
    );
    if (status !== 'done')
      check(`${status}: summary owns output count`, !!summary?.textContent?.includes('2'));
    check(
      `${status}: command summary owns the running indicator`,
      !!summary?.querySelector('[data-tool-running]') === (status === 'running'),
    );

    const rows = [...host.querySelectorAll<HTMLElement>('.chat-tool-tree-step > [role="button"]')];
    check(
      `${status}: actions do not inherit failure markers`,
      rows.every((row) => !row.querySelector('.text-destructive')),
    );
    check(
      `${status}: actions do not inherit execution status`,
      rows.every((row) => !row.querySelector('.sr-only, [data-tool-running]')),
    );
    check(
      `${status}: actions do not inherit aggregate output count`,
      rows.every((row) => !row.querySelector(':scope > .whitespace-nowrap')),
    );
    check(
      `${status}: overall failure stays visible`,
      !!summary?.querySelector('.text-destructive') === (status === 'failed'),
    );
  }
  const buttons = host.querySelectorAll<HTMLElement>('.chat-tool-tree-step > [role="button"]');
  buttons[0]!.click();
  await wait();
  check(
    'only clicked action row owns disclosure state',
    [...buttons].every(
      (button, index) => button.getAttribute('aria-expanded') === String(index === 0),
    ),
  );
  const branches = [...host.querySelectorAll<HTMLElement>('.chat-tool-tree-step')];
  check(
    'details render directly below clicked action row',
    !!branches[0]!.querySelector('.command-action-details') &&
      branches.slice(1).every((branch) => !branch.querySelector('.command-action-details')),
  );
  buttons[2]!.click();
  await wait();
  check(
    'selecting another action moves the shared result',
    [...buttons].every(
      (button, index) => button.getAttribute('aria-expanded') === String(index === 2),
    ) &&
      !!branches[2]!.querySelector('.command-action-details') &&
      !branches[0]!.querySelector('.command-action-details'),
  );
  header.click();
  await wait();
  check(
    'closing the group clears parsed command details',
    !useAppStore
      .getState()
      .chatThreads[threadId]!.expandedItems?.some((id) =>
        id.startsWith('compound:command-action:'),
      ),
  );
  header.click();
  await wait();
  check(
    'reopening the group leaves every parsed command detail closed',
    [...host.querySelectorAll('.chat-tool-tree-step > [role="button"]')].every(
      (button) => button.getAttribute('aria-expanded') === 'false',
    ) && !host.querySelector('.command-action-details'),
  );
  const state = useAppStore.getState().chatThreads[threadId]!;
  useAppStore.setState({
    chatThreads: {
      [threadId]: {
        ...state,
        snapshot: {
          ...state.snapshot!,
          activities: [
            {
              ...activity,
              status: 'failed',
              payload: {
                ...activity.payload,
                status: 'failed',
                exitCode: 1,
                data: {
                  item: {
                    commandActions: [
                      { type: 'read', command: 'cat missing.ts', path: 'missing.ts' },
                    ],
                  },
                },
              },
            },
          ],
        },
      },
    },
  });
  await wait();
  const single = host.querySelector<HTMLElement>('.chat-tool-tree-step > [role="button"]')!;
  check('single command retains failure marker', !!single.querySelector('.text-destructive'));
  check(
    'single command retains output count',
    !!single.querySelector(':scope > .whitespace-nowrap'),
  );
  check('single command does not duplicate summary', !host.querySelector('[data-command-summary]'));

  const imagePath = '/tmp/hearth-fx/sheet-dark-archive.png';
  let opened: { path: string; workspaceId?: string } | undefined;
  const imageState = useAppStore.getState().chatThreads[threadId]!;
  useAppStore.setState({
    openExternalFile: async (path, _target, workspaceId) => {
      opened = { path, workspaceId };
    },
    chatThreads: {
      [threadId]: {
        ...imageState,
        snapshot: {
          ...imageState.snapshot!,
          activities: [
            {
              ...activity,
              id: 'external-image',
              payload: {
                toolName: 'view_image',
                itemType: 'image-view',
                action: 'read',
                status: 'completed',
                target: imagePath,
              },
            },
          ],
        },
      },
    },
  });
  await wait();
  const imageGroup = host.querySelector<HTMLButtonElement>('.chat-tool-tree-header button');
  if (imageGroup?.getAttribute('aria-expanded') === 'false') {
    imageGroup.click();
    await wait();
  }
  const imageButton = host.querySelector<HTMLButtonElement>(
    `.group\\/path button[title="${imagePath}"]`,
  );
  check('external image path is an accessible button', !!imageButton);
  const imageRow = imageButton!.closest('[role="button"]')!;
  const expandedBefore = imageRow.getAttribute('aria-expanded');
  imageButton!.click();
  await wait();
  check('external image opens through the in-app file action', opened?.path === imagePath);
  check(
    'external image retains its owning workspace',
    opened?.workspaceId === imageState.snapshot!.thread.workspaceId,
  );
  check(
    'opening an image does not toggle tool details',
    imageRow.getAttribute('aria-expanded') === expandedBefore,
  );

  opened = undefined;
  if (imageRow.getAttribute('aria-expanded') !== 'true') imageRow.click();
  await wait();
  check('expanding external image details does not request file access', opened === undefined);
  const imagePreview = [...host.querySelectorAll<HTMLButtonElement>('button[aria-label]')].find(
    (button) =>
      button !== imageButton &&
      button.getAttribute('aria-label') === imageButton!.getAttribute('aria-label'),
  );
  check('external image details offer an explicit preview action', !!imagePreview);
  imagePreview!.click();
  await wait();
  check('image detail preview opens through the shared file action', opened?.path === imagePath);

  const probe = document.createElement('div');
  document.body.append(probe);
  const root = createRoot(probe);
  let internal: { path: string; line?: number; column?: number } | undefined;
  const workspaceId = imageState.snapshot!.thread.workspaceId;
  const navigate = async (path: string) => {
    flushSync(() =>
      root.render(
        <ChatToolContext.Provider
          value={{
            workspaceId,
            workspacePath: '/repo',
            onOpenFile: (path, line, column) => {
              internal = { path, line, column };
            },
          }}
        >
          <ToolFileNavigationProbe path={path} />
        </ChatToolContext.Provider>,
      ),
    );
    probe.querySelector('button')!.click();
    await wait();
  };
  try {
    await navigate('/repo/src/Dockerfile');
    check(
      'shared tool routing keeps workspace files on their owner callback',
      internal?.path === 'src/Dockerfile' && internal.line === 12 && internal.column === 3,
    );
    await navigate('../notes/report.txt');
    check(
      'shared tool routing authorizes relative paths escaping the workspace',
      opened?.path === '/notes/report.txt' && opened.workspaceId === workspaceId,
    );
    flushSync(() =>
      root.render(
        <ImageViewer
          workspaceId={workspaceId}
          filePath="failed-image.png"
          version="1"
          stateKey="toast-fixture"
          openPreview={async () => {
            throw new Error('preview denied');
          }}
        />,
      ),
    );
    await wait();
    const errorToast = toast
      .getHistory()
      .find((entry) => entry.id === 'image-preview:toast-fixture');
    check('image read failures produce a toast', errorToast?.type === 'error');
    check(
      'image read errors are absent from the main content',
      !!errorToast && !probe.textContent?.includes(String(errorToast.title)),
    );
  } finally {
    root.unmount();
    probe.remove();
  }
}
run()
  .then(() => console.log(`TOOL_LAYOUT:PASS ${checks.length} checks`))
  .catch((error) => console.error(`TOOL_LAYOUT:FAIL ${error.stack}`));
