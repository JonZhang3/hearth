import '../src/renderer/index.css';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { MorphingTabs } from '@hearth/ui/components/motion/morphing-tabs';
import { HeaderToolbar } from '../src/renderer/features/shell/header-toolbar';
import { flushSync } from 'react-dom';
import { createRoot } from 'react-dom/client';
import type {
  Project,
  ScriptDefinition,
  ScriptRun,
  ScriptStopResult,
  WorkspaceId,
  WorkspaceTabGroupId,
} from '@hearth/contracts';
import { ScriptsControl } from '../src/renderer/features/scripts/scripts-control';
import { initializeI18n } from '../src/renderer/i18n';
import { useAppStore } from '../src/renderer/store/app-store';

const wait = (ms = 25) => new Promise((resolve) => setTimeout(resolve, ms));
function assert(condition: unknown, message: string): asserts condition {
  if (!condition) throw new Error(message);
}
async function until(predicate: () => boolean, message: string | (() => string)) {
  const deadline = Date.now() + 5000;
  while (!predicate()) {
    if (Date.now() > deadline) throw new Error(typeof message === 'function' ? message() : message);
    await wait();
  }
}

const workspaceId = '00000000-0000-4000-8000-000000000002' as WorkspaceId;
const groupId = '00000000-0000-4000-8000-000000000003' as WorkspaceTabGroupId;
const project: Project = {
  id: '00000000-0000-4000-8000-000000000001' as Project['id'],
  name: 'Command fixture',
  rootPath: '/tmp/hearth-command-fixture',
  vcs: 'git',
  iconPreference: { kind: 'automatic' },
  automaticIcon: null,
  createdAt: '2026-10-20T00:00:00.000Z',
  updatedAt: '2026-10-20T00:00:00.000Z',
};
const scripts: ScriptDefinition[] = [
  {
    id: '00000000-0000-4000-8000-000000000010',
    name: 'Desktop Dev',
    command: 'bun run desktop:dev',
  },
  { id: '00000000-0000-4000-8000-000000000011', name: 'Typecheck', command: 'bun run typecheck' },
].map((script) => ({
  ...script,
  id: script.id as ScriptDefinition['id'],
  projectId: project.id,
  createdAt: project.createdAt,
  updatedAt: project.updatedAt,
}));
const activeRun: ScriptRun = {
  id: '00000000-0000-4000-8000-000000000020' as ScriptRun['id'],
  scriptId: scripts[0]!.id,
  projectId: project.id,
  workspaceId,
  name: scripts[0]!.name,
  state: 'running',
  tabId: '00000000-0000-4000-8000-000000000021' as ScriptRun['tabId'],
  paneId: '00000000-0000-4000-8000-000000000022' as ScriptRun['paneId'],
  createdAt: project.createdAt,
  updatedAt: project.updatedAt,
};

async function run() {
  await initializeI18n(['en']);
  Object.defineProperty(window, 'hearth', {
    configurable: true,
    value: {
      getPlatform: async () => 'darwin',
      scripts: { discover: async () => ({ candidates: [], diagnostics: [], truncated: false }) },
    },
  });
  const calls: { run: unknown[][]; stop: unknown[][]; activate: unknown[] } = {
    run: [],
    stop: [],
    activate: [],
  };
  let finishStop: ((result: ScriptStopResult) => void) | undefined;
  useAppStore.setState({
    scriptsByProject: { [project.id]: scripts },
    scriptRuns: [],
    loadScripts: async () => {},
    runScript: async (...args) => {
      calls.run.push(args);
    },
    stopScript: (...args) => {
      calls.stop.push(args);
      return new Promise<ScriptStopResult>((resolve) => {
        finishStop = resolve;
      });
    },
    activateTab: (id) => {
      calls.activate.push(id);
    },
  });
  const root = createRoot(document.getElementById('root')!);
  flushSync(() =>
    root.render(
      <TooltipProvider>
        <main className="flex h-screen items-start justify-end gap-6 bg-canvas p-8 text-foreground">
          <button id="outside-command-button" className="focus-ring rounded-control px-3 py-2">
            Outside
          </button>
          <ScriptsControl project={project} workspaceId={workspaceId} groupId={groupId} />
        </main>
      </TooltipProvider>,
    ),
  );

  const trigger = () => document.querySelector<HTMLButtonElement>('button[aria-label="Commands"]')!;
  const panel = () => document.querySelector<HTMLElement>('[data-scripts-popover]');
  const row = (index = 0) =>
    panel()!.querySelector<HTMLElement>(`[data-script-row="${scripts[index]!.id}"]`)!;
  const primary = (index = 0) =>
    row(index).querySelector<HTMLButtonElement>('[data-script-primary]')!;
  const action = (label: string, index = 0) =>
    row(index).querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`)!;
  const add = () =>
    [...panel()!.querySelectorAll<HTMLButtonElement>('button')].find((button) =>
      button.textContent?.includes('Add Command'),
    )!;
  const keyboard = (key: string) =>
    document.activeElement!.dispatchEvent(
      new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }),
    );
  const focusState = () =>
    JSON.stringify({
      activeElement: document.activeElement?.outerHTML,
      expanded: trigger().getAttribute('aria-expanded'),
      panelPresent: Boolean(panel()),
      documentHasFocus: document.hasFocus(),
    });
  const open = async () => {
    trigger().focus();
    keyboard('ArrowDown');
    await until(
      () => trigger().getAttribute('aria-expanded') === 'true' && Boolean(panel()),
      () => `Command popover failed to open with ArrowDown: ${focusState()}`,
    );
    await until(
      () =>
        document.activeElement ===
        (scripts.length && panel()!.querySelector('[data-script-row]') ? primary() : add()),
      () => `Opening with ArrowDown must focus the first action: ${focusState()}`,
    );
  };
  const closed = async (reason = 'requested dismissal') => {
    await until(
      () => trigger().getAttribute('aria-expanded') === 'false' && !panel(),
      () => `Command popover failed to close after ${reason}: ${focusState()}`,
    );
  };
  const closeWithEscape = async (reason = 'Escape') => {
    keyboard('Escape');
    await closed(reason);
  };
  const dialog = (kind: 'dialog' | 'alert-dialog') =>
    document.querySelector<HTMLElement>(`[data-slot="${kind}-content"]`);
  const assertDialogFocus = async (kind: 'dialog' | 'alert-dialog') => {
    await until(
      () => Boolean(dialog(kind)?.contains(document.activeElement)),
      `${kind} did not receive focus`,
    );
    await wait(250);
    assert(
      dialog(kind)?.contains(document.activeElement),
      'Popover exit must not take focus away from the command dialog',
    );
    assert(
      trigger().getAttribute('aria-expanded') === 'false' && !panel(),
      'Opening a command dialog must close the popover',
    );
  };
  const cancelDialog = async (kind: 'dialog' | 'alert-dialog', returnTarget = trigger()) => {
    [...dialog(kind)!.querySelectorAll<HTMLButtonElement>('button')]
      .find((button) => button.textContent === 'Cancel')!
      .click();
    await until(() => !dialog(kind), 'Command dialog failed to close');
    await until(
      () => document.activeElement === returnTarget,
      'Closing a command dialog must restore focus to the toolbar',
    );
  };

  if (new URLSearchParams(location.search).has('overflow')) {
    flushSync(() =>
      root.render(
        <TooltipProvider>
          <div style={{ width: 180, height: 600, display: 'flex' }}>
            <MorphingTabs
              items={[
                { id: 'one', label: 'One', content: null },
                { id: 'two', label: 'Two', content: null },
              ]}
              endContent={
                <HeaderToolbar>
                  <ScriptsControl project={project} workspaceId={workspaceId} groupId={groupId} />
                </HeaderToolbar>
              }
            />
          </div>
        </TooltipProvider>,
      ),
    );
    await until(() => Boolean(trigger().closest('[inert]')), 'Commands did not overflow');
    const more = document.querySelector<HTMLButtonElement>('[data-header-more]')!;
    for (const kind of ['add', 'edit', 'delete'] as const) {
      more.dispatchEvent(
        new PointerEvent('pointerdown', { bubbles: true, pointerType: 'mouse', button: 0 }),
      );
      more.dispatchEvent(new MouseEvent('click', { bubbles: true, detail: 1 }));
      await until(
        () => Boolean(document.querySelector('[role="menuitemcheckbox"]')),
        'More did not open',
      );
      document.querySelector<HTMLElement>('[role="menuitemcheckbox"]')!.click();
      await until(
        () => Boolean(panel()) && document.activeElement === primary(),
        'Overflow command panel did not open',
      );
      if (kind === 'add') add().click();
      else action(kind === 'edit' ? 'Edit Command' : 'Delete Command').click();
      const dialogKind = kind === 'delete' ? 'alert-dialog' : 'dialog';
      await assertDialogFocus(dialogKind);
      await cancelDialog(dialogKind, more);
    }
    console.log('SCRIPTS_CONTROL_UI: PASS overflow dialogs restore focus to More');
    return;
  }

  trigger().focus();
  trigger().click();
  await until(
    () => Boolean(panel()) && document.activeElement === panel(),
    'Clicking the command trigger must focus the panel without selecting a command',
  );
  assert(
    !panel()!.querySelector('[data-script-primary]:focus'),
    'Clicking the command trigger must not focus the first command',
  );
  keyboard('ArrowDown');
  assert(
    document.activeElement === primary(),
    'ArrowDown from the panel must enter the first command',
  );
  await closeWithEscape();

  for (const key of ['Enter', ' ']) {
    trigger().focus();
    keyboard(key);
    trigger().click();
    await until(
      () => Boolean(panel()) && document.activeElement === primary(),
      `${key === ' ' ? 'Space' : key} must open the popover at the first command`,
    );
    await closeWithEscape();
  }

  await open();
  assert(
    trigger().getAttribute('aria-haspopup') === 'dialog',
    'Morph popover trigger must announce dialog semantics',
  );
  const morphDialog = panel()!.closest('[role="dialog"]');
  assert(
    morphDialog?.getAttribute('aria-labelledby') === trigger().id,
    'Popover must be labelled by its trigger',
  );
  assert(
    !panel()!.querySelector('[role="menuitem"]'),
    'Command rows with independent actions must retain native button semantics',
  );
  keyboard('ArrowDown');
  assert(document.activeElement === primary(1), 'ArrowDown must advance to the next command');
  keyboard('End');
  assert(document.activeElement === add(), 'End must focus Add Command');
  keyboard('ArrowDown');
  assert(document.activeElement === primary(), 'ArrowDown must wrap to the first command');
  keyboard('ArrowUp');
  assert(document.activeElement === add(), 'ArrowUp must wrap to Add Command');
  keyboard('Home');
  assert(document.activeElement === primary(), 'Home must focus the first command');
  primary().click();
  await closed('running a command');
  assert(
    calls.run.length === 1 && calls.run[0]![0] === scripts[0]!.id && calls.run[0]![1] === groupId,
    'Run must dispatch the command into the current tab group',
  );

  flushSync(() => useAppStore.setState({ scriptRuns: [activeRun] }));
  await open();
  assert(
    primary().textContent?.includes('Running'),
    'Active command must display its running state',
  );
  assert(
    action('Edit Command').disabled && action('Delete Command').disabled,
    'An active command must not be editable or deletable',
  );
  primary().click();
  await closed('activating a running command');
  assert(
    calls.activate[0] === activeRun.tabId && calls.run.length === 1,
    'Active command must open its Terminal rather than run again',
  );

  await open();
  action('Stop Desktop Dev').focus();
  action('Stop Desktop Dev').click();
  await until(
    () => primary().disabled && action('Stop Desktop Dev').disabled,
    'Stop request must disable the running command while pending',
  );
  assert(
    calls.stop.length === 1 &&
      calls.stop[0]![0] === scripts[0]!.id &&
      calls.stop[0]![1] === workspaceId,
    'Stop must target the current Workspace',
  );
  assert(
    trigger().getAttribute('aria-expanded') === 'true',
    'Stop must keep the command popover open',
  );
  finishStop!({ status: 'stopped' });
  await until(() => !primary().disabled, 'Stop completion must clear local busy state');
  flushSync(() => useAppStore.setState({ scriptRuns: [{ ...activeRun, state: 'stopping' }] }));
  assert(
    primary().disabled && action('Stop Desktop Dev').disabled,
    'Runtime stopping state must also disable duplicate operations',
  );
  await closeWithEscape();

  flushSync(() =>
    useAppStore.setState({
      scriptRuns: [
        { ...activeRun, workspaceId: '00000000-0000-4000-8000-000000000099' as WorkspaceId },
      ],
    }),
  );
  await open();
  assert(
    action('Edit Command').disabled && action('Delete Command').disabled,
    'A run in another Workspace must keep command management locked',
  );
  assert(
    !primary().disabled && !row().querySelector('[aria-label="Stop Desktop Dev"]'),
    'A different Workspace run must not expose a local stop action',
  );
  await closeWithEscape();
  assert(document.activeElement === trigger(), 'Escape must restore focus to the popover trigger');

  flushSync(() => useAppStore.setState({ scriptRuns: [] }));
  await open();
  action('Edit Command').focus();
  action('Edit Command').click();
  await assertDialogFocus('dialog');
  assert(
    (document.getElementById('script-name') as HTMLInputElement).value === scripts[0]!.name,
    'Editing must load the selected command',
  );
  await cancelDialog('dialog');
  await open();
  action('Delete Command').focus();
  action('Delete Command').click();
  await assertDialogFocus('alert-dialog');
  assert(
    dialog('alert-dialog')!.textContent?.includes('Delete Desktop Dev?'),
    'Delete confirmation must name the selected command',
  );
  await cancelDialog('alert-dialog');

  flushSync(() => useAppStore.setState({ scriptsByProject: { [project.id]: [] } }));
  await open();
  assert(
    panel()!.textContent?.includes('No commands yet') && document.activeElement === add(),
    'Empty popover must explain the empty state and focus Add Command',
  );
  add().click();
  await assertDialogFocus('dialog');
  assert(
    (document.getElementById('script-name') as HTMLInputElement).value === '',
    'Adding a command must start with an empty name',
  );
  await cancelDialog('dialog');

  flushSync(() => useAppStore.setState({ scriptsByProject: { [project.id]: scripts } }));
  for (const [uiFontSize, codeFontSize] of [
    [11, 8],
    [16, 24],
  ]) {
    document.documentElement.style.setProperty('--ui-font-size', `${uiFontSize}px`);
    document.documentElement.style.setProperty('--code-font-size', `${codeFontSize}px`);
    await open();
    assert(
      getComputedStyle(primary()).fontSize === `${uiFontSize}px`,
      'Command name must follow the UI font preference',
    );
    const command = primary().querySelector<HTMLElement>('span > span:last-child')!;
    assert(
      getComputedStyle(command).fontSize === `${codeFontSize}px`,
      'Command source must follow the code font preference',
    );
    assert(
      panel()!.scrollWidth <= panel()!.clientWidth,
      'Command popover must not overflow horizontally at font preference limits',
    );
    await closeWithEscape();
  }
  document.documentElement.style.setProperty('--ui-font-size', '14px');
  document.documentElement.style.setProperty('--code-font-size', '14px');
  const longList = [
    scripts[0]!,
    ...Array.from({ length: 29 }, (_, index) => ({
      ...scripts[1]!,
      id: `00000000-0000-4000-9000-${String(index).padStart(12, '0')}` as ScriptDefinition['id'],
      name: `Command ${index + 2}`,
    })),
  ];
  flushSync(() => useAppStore.setState({ scriptsByProject: { [project.id]: longList } }));
  await open();
  const scrollContainer = panel()!.closest<HTMLElement>('[role="dialog"]')!;
  assert(
    scrollContainer.scrollHeight > scrollContainer.clientHeight,
    'Long command lists must have a bounded scrolling viewport',
  );
  keyboard('End');
  await wait(100);
  const addBounds = add().getBoundingClientRect();
  const viewport = scrollContainer.getBoundingClientRect();
  assert(
    document.activeElement === add() &&
      addBounds.top >= viewport.top &&
      addBounds.bottom <= viewport.bottom + 1,
    'End must scroll Add Command into view in long lists',
  );
  await closeWithEscape();
  flushSync(() => useAppStore.setState({ scriptsByProject: { [project.id]: scripts } }));
  await open();
  document.getElementById('outside-command-button')!.focus();
  await closed('moving focus to the outside button');
  assert(
    document.activeElement?.id === 'outside-command-button',
    'Moving keyboard focus outside must dismiss without stealing focus',
  );
  await open();
  document
    .getElementById('outside-command-button')!
    .dispatchEvent(new PointerEvent('pointerdown', { bubbles: true }));
  await closed('pointerdown on the outside button');
  trigger().focus();
  keyboard('ArrowUp');
  await until(
    () => Boolean(panel()) && document.activeElement === add(),
    'ArrowUp from the toolbar must open the popover at its last primary action',
  );
  await closeWithEscape();
  flushSync(() => useAppStore.setState({ scriptRuns: [activeRun] }));
  Object.assign(window, {
    scriptsControlFixture: {
      completeStop: () => {
        finishStop!({ status: 'stopped' });
        flushSync(() => useAppStore.setState({ scriptRuns: [] }));
      },
      restoreRunning: () => flushSync(() => useAppStore.setState({ scriptRuns: [activeRun] })),
    },
  });
  await open();
  // Leave a representative expanded popover for native keyboard, pointer, and theme checks.
  console.log('SCRIPTS_CONTROL_UI: READY');
}

void run().catch((error) => console.error(`SCRIPTS_CONTROL_UI: FAIL ${error.stack ?? error}`));
