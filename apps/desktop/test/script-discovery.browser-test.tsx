import '../src/renderer/index.css';
import { useState } from 'react';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { createRoot } from 'react-dom/client';
import { flushSync } from 'react-dom';
import {
  ScriptCommandDialogs,
  type ScriptEditorState,
} from '../src/renderer/features/scripts/script-command-dialogs';
import { initializeI18n } from '../src/renderer/i18n';
import { useAppStore } from '../src/renderer/store/app-store';
import {
  ScriptCreateInputSchema,
  ScriptDefinitionSchema,
  type ScriptCreateManyInput,
  type ScriptDiscoverResult,
  type Project,
  type Workspace,
  type WorkspaceId,
} from '@hearth/contracts';

const wait = (ms = 30) => new Promise((resolve) => setTimeout(resolve, ms));
function assert(value: unknown, message: string): asserts value {
  if (!value) throw new Error(message);
}
async function until(check: () => boolean, message: string) {
  const end = Date.now() + 5000;
  while (!check()) {
    if (Date.now() > end) throw new Error(message);
    await wait();
  }
}
const project = {
  id: 'project-discovery',
  name: 'Hearth',
  rootPath: '/fixture',
  vcs: 'git',
  createdAt: new Date().toISOString(),
  updatedAt: new Date().toISOString(),
} as Project;
const ws = (id: string, isMainWorktree: boolean): Workspace => ({
  id: id as WorkspaceId,
  projectId: project.id,
  path: `/fixture/${id}`,
  branch: id,
  head: null,
  isMainWorktree,
  availability: 'available',
});
const workspaces = [ws('main', true), ws('feature', false)];
const candidate = (id: string, command: string, cwd = '.', needsInput = false) => ({
  id,
  command,
  name: id,
  workingDirectory: cwd,
  ecosystem: 'Node.js',
  sources: [cwd === '.' ? 'package.json' : `${cwd}/package.json`],
  kind: 'defined' as const,
  notes: needsInput ? ['parameters' as const] : [],
  needsInput,
});
const candidates = [
  candidate('dev', 'bun run dev'),
  ...Array.from({ length: 8 }, (_, index) => ({
    ...candidate(`task-${index}`, `bun run task-${index}`, '.', index === 0),
    ...(index === 0
      ? {
          alternatives: [
            { label: 'bun', command: 'bun run task-0' },
            { label: 'pnpm', command: 'pnpm run task-0' },
          ],
        }
      : {}),
  })),
  candidate('test', 'bun run test', 'packages/api'),
  { ...candidate('run', 'flutter run -d <device>', 'apps/mobile', true), ecosystem: 'Flutter' },
];
const result = (): ScriptDiscoverResult => ({ candidates, diagnostics: [], truncated: false });
let saved: ScriptCreateManyInput | undefined;
let failSave = true;
let resolveOld: ((value: ScriptDiscoverResult) => void) | undefined;
let deferMain = false;
let calls = 0;
let openEditor: ((value: ScriptEditorState) => void) | undefined;

async function run() {
  await initializeI18n(['en']);
  Object.defineProperty(window, 'hearth', {
    configurable: true,
    value: {
      getPlatform: async () => 'darwin',
      scripts: {
        discover: async (id: WorkspaceId) => {
          calls++;
          if (id === 'main' && deferMain)
            return new Promise<ScriptDiscoverResult>((resolve) => {
              resolveOld = resolve;
            });
          return id === 'feature'
            ? { ...result(), candidates: [candidate('feature-task', 'bun run feature')] }
            : result();
        },
        createMany: async (input: ScriptCreateManyInput) => {
          if (failSave) throw new Error('fixture failure');
          saved = input;
          return {
            created: input.items.map((item) =>
              ScriptDefinitionSchema.parse({
                ...item,
                projectId: input.projectId,
                id: crypto.randomUUID(),
                createdAt: project.createdAt,
                updatedAt: project.updatedAt,
              }),
            ),
            skipped: 0,
          };
        },
      },
    },
  });
  useAppStore.setState({
    projects: [{ project, workspaces }],
    scriptsByProject: { [project.id]: [] },
    loadScripts: async () => {},
  });
  function Fixture() {
    const [editor, setEditor] = useState<ScriptEditorState>({ mode: 'create' });
    openEditor = setEditor;
    return (
      <TooltipProvider>
        <main className="h-screen bg-canvas">
          <ScriptCommandDialogs
            project={project}
            editor={editor}
            onEditorChange={setEditor}
            onDeletingChange={() => {}}
          />
        </main>
      </TooltipProvider>
    );
  }
  flushSync(() => createRoot(document.getElementById('root')!).render(<Fixture />));
  const byText = (text: string) =>
    [...document.querySelectorAll<HTMLButtonElement>('button')].find(
      (b) => b.textContent === text && b.getClientRects().length,
    )!;
  const input = (id: string, value: string) => {
    const element = document.getElementById(id) as HTMLInputElement | HTMLTextAreaElement;
    const prototype =
      element instanceof HTMLTextAreaElement
        ? HTMLTextAreaElement.prototype
        : HTMLInputElement.prototype;
    Object.getOwnPropertyDescriptor(prototype, 'value')!.set!.call(element, value);
    element.dispatchEvent(new Event('input', { bubbles: true }));
  };
  await until(
    () => Boolean(document.getElementById('script-candidate-dev')),
    'Discovery did not load',
  );
  // Measure only after the dialog's opening scale animation has completed.
  await wait(250);
  const searchInput = document.querySelector<HTMLInputElement>(
    'input[aria-label="Search commands, packages, or directories"]',
  )!;
  searchInput.id = 'fixture-discovery-search';
  const scansBeforeSearch = calls;
  input(searchInput.id, 'p/api');
  await wait();
  assert(searchInput.value === 'p/api', 'Search input must update immediately');
  assert(Boolean(document.getElementById('script-candidate-dev')), 'Filtering must be debounced');
  await until(
    () =>
      !document.getElementById('script-candidate-dev') &&
      Boolean(document.getElementById('script-candidate-test')),
    'Abbreviated directory search must match packages/api',
  );
  input(searchInput.id, 'missing');
  await wait(50);
  input(searchInput.id, 'p/api/p.json');
  await wait(250);
  assert(
    Boolean(document.getElementById('script-candidate-test')),
    'Only the latest query should filter, including source paths',
  );
  input(searchInput.id, 'missing');
  await wait();
  input(searchInput.id, '');
  await wait();
  assert(
    Boolean(document.getElementById('script-candidate-dev')),
    'Clearing search must restore results immediately',
  );
  await wait(250);
  assert(
    Boolean(document.getElementById('script-candidate-dev')),
    'Clearing must cancel stale debounce timers',
  );
  assert(calls === scansBeforeSearch, 'Local search must not rescan the project');
  document.querySelector<HTMLButtonElement>('button[aria-label="Details: task-0"]')!.click();
  await wait(250);
  const managerTrigger = document.querySelector<HTMLButtonElement>(
    'button[aria-label="Package manager"]',
  )!;
  managerTrigger.focus();
  managerTrigger.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }));
  await until(
    () => Boolean(document.querySelector('[role="menuitemradio"]')),
    'Package manager menu must open',
  );
  const managerOption = [...document.querySelectorAll<HTMLElement>('[role="menuitemradio"]')].find(
    (option) => option.textContent === 'pnpm',
  )!;
  assert(
    !document.querySelector('[data-discovery-scroll]')!.contains(managerOption),
    'Package manager options must escape the clipping scroll container',
  );
  managerOption.click();
  await wait(200);
  assert(managerTrigger.textContent?.includes('pnpm'), 'Chosen package manager must be displayed');
  assert(
    !(document.getElementById('script-candidate-task-0') as HTMLButtonElement).disabled,
    'Choosing a manager must make the candidate eligible',
  );
  document.querySelector<HTMLButtonElement>('button[aria-label="Details: task-0"]')!.click();
  await wait(200);
  document.querySelector<HTMLButtonElement>('button[aria-label="Filters"]')!.click();
  await wait(250);
  document.querySelector<HTMLButtonElement>('button[aria-label="Technology ecosystem"]')!.click();
  await wait(500);
  const ecosystemTrigger = document.querySelector<HTMLButtonElement>(
    'button[aria-label="Technology ecosystem"]',
  )!;
  const ecosystemMenu = document.getElementById(ecosystemTrigger.getAttribute('aria-controls')!)!;
  assert(
    Math.abs(
      ecosystemMenu.getBoundingClientRect().width - ecosystemTrigger.getBoundingClientRect().width,
    ) < 1,
    'Ecosystem menu must match its trigger width',
  );
  assert(
    getComputedStyle(
      document.getElementById('script-discovery-filters')!.parentElement!.parentElement!,
    ).overflow === 'visible',
    'Expanded filters must not clip Select menus',
  );
  byText('Flutter').click();
  await wait();
  assert(
    !document.getElementById('script-candidate-dev') &&
      Boolean(document.getElementById('script-candidate-run')),
    'Ecosystem filter must show only matching commands',
  );
  input(searchInput.id, 'p/api');
  await wait(250);
  assert(!document.getElementById('script-candidate-run'), 'Search must compose with ecosystem');
  input(searchInput.id, '');
  await wait();
  byText('Clear filters').click();
  await wait();
  document.getElementById('script-candidate-dev')!.click();
  await wait();
  document.querySelector<HTMLButtonElement>('button[aria-label="Addition status"]')!.click();
  await wait();
  byText('Selected').click();
  await wait();
  assert(
    Boolean(document.getElementById('script-candidate-dev')) &&
      !document.getElementById('script-candidate-test'),
    'Selected status must show only selected commands',
  );
  byText('Clear filters').click();
  await wait();
  assert(
    document.getElementById('script-candidate-dev')!.getAttribute('data-state') === 'checked',
    'Clearing filters must preserve selection',
  );
  document.getElementById('script-candidate-dev')!.click();
  document.querySelector<HTMLButtonElement>('button[aria-label="Filters"]')!.click();
  await wait();
  assert(calls === scansBeforeSearch, 'Filters must not rescan the project');
  assert(byText('Add 0 commands').disabled, 'Discovery must not select or save automatically');
  assert(!saved, 'Scanning must not save commands');
  const candidateCheckbox = document.getElementById('script-candidate-dev')!;
  const checkboxRect = candidateCheckbox.getBoundingClientRect();
  const rowRect = candidateCheckbox.parentElement!.getBoundingClientRect();
  assert(
    Math.abs(checkboxRect.top + checkboxRect.height / 2 - rowRect.top - rowRect.height / 2) < 1,
    'Candidate checkbox must be vertically centered',
  );
  const scroller = document.querySelector<HTMLElement>('[data-discovery-scroll]')!;
  const groupHeader = scroller.querySelector<HTMLElement>('h3')!;
  const separator = scroller.querySelector<HTMLElement>('[data-slot="separator"]')!;
  const separatorRect = separator.getBoundingClientRect();
  const commandTextRect = document
    .querySelector<HTMLElement>('label[for="script-candidate-dev"]')!
    .getBoundingClientRect();
  assert(
    separatorRect.height === 1 && separatorRect.width > 0,
    'Item separator must render as a visible one-pixel line',
  );
  assert(
    Math.abs(separatorRect.left - commandTextRect.left) < 1,
    'Item separator must start at command text, outside the checkbox area',
  );

  scroller.scrollTop = 80;
  await wait();
  assert(
    Math.abs(groupHeader.getBoundingClientRect().top - scroller.getBoundingClientRect().top) < 1,
    'Group header must stick to the top while scrolling within its group',
  );
  scroller.scrollTop = 0;
  await wait();

  const details = document.querySelector<HTMLButtonElement>('button[aria-label="Details: dev"]')!;
  details.click();
  await wait();
  const detailsId = details.getAttribute('aria-controls')!;
  assert(
    details.getAttribute('aria-expanded') === 'true' &&
      document.getElementById(detailsId)?.getClientRects().length,
    'Details trigger must expose its expanded content',
  );
  const commandLabel = document.querySelector<HTMLElement>('label[for="script-candidate-dev"]')!;
  assert(
    Math.abs(
      document.getElementById(detailsId)!.getBoundingClientRect().left -
        commandLabel.getBoundingClientRect().left,
    ) < 1,
    'Expanded details container must align with the command text',
  );
  input('script-candidate-dev-name', 'Edited development command');
  await wait();
  details.click();
  await wait();
  assert(details.getAttribute('aria-expanded') === 'false', 'Details must collapse');
  details.click();
  await wait();
  assert(
    (document.getElementById('script-candidate-dev-name') as HTMLInputElement).value ===
      'Edited development command',
    'Collapsing details must retain edits',
  );
  details.click();
  await wait();
  assert(
    (document.getElementById('script-candidate-run') as HTMLButtonElement).disabled,
    'Unfilled parameters must be blocked',
  );
  document.getElementById('script-candidate-test')!.click();
  await wait();
  assert(!byText('Add 1 commands').disabled, 'Selected command should be addable');
  byText('Manual').click();
  await wait();
  input('script-name', 'Keep my draft');
  input('script-command', 'echo draft');
  await wait();
  byText('Auto-discover').click();
  await wait();
  assert(
    document.getElementById('script-candidate-test')!.getAttribute('data-state') === 'checked',
    'Switching tabs must retain selection',
  );
  assert(calls === 1, 'Switching tabs must not rescan completed results');
  document.querySelector<HTMLButtonElement>('button[aria-label="Refresh"]')!.click();
  await wait();
  assert(
    document.getElementById('script-candidate-test')!.getAttribute('data-state') === 'checked',
    'Refresh must retain unchanged selection',
  );
  byText('Add 1 commands').click();
  await until(
    () => Boolean(document.querySelector('[role=alert]')),
    'Save failure must be visible',
  );
  assert(
    document.getElementById('script-candidate-test')!.getAttribute('data-state') === 'checked',
    'Save failure must retain selection',
  );
  failSave = false;
  byText('Add 1 commands').click();
  await until(
    () => !document.querySelector('[data-script-discovery]'),
    'Successful save must close dialog',
  );
  assert(
    saved?.items[0]?.workingDirectory === 'packages/api',
    'Batch save must preserve subpackage cwd',
  );
  assert(
    ScriptCreateInputSchema.safeParse({ projectId: project.id, ...saved.items[0] }).success,
    'Saved definition should be valid',
  );
  flushSync(() => openEditor!({ mode: 'create' }));
  await until(() => Boolean(document.getElementById('script-candidate-test')), 'Reopen failed');
  assert(
    (document.getElementById('script-candidate-test') as HTMLButtonElement).disabled,
    'Already saved commands must be disabled',
  );
  document.querySelector<HTMLButtonElement>('button[aria-label="Filters"]')!.click();
  await wait();
  document.querySelector<HTMLButtonElement>('button[aria-label="Addition status"]')!.click();
  await wait();
  byText('Added').click();
  await wait();
  assert(
    Boolean(document.getElementById('script-candidate-test')) &&
      !document.getElementById('script-candidate-dev'),
    'Added status must match saved commands',
  );
  document.querySelector<HTMLButtonElement>('button[aria-label="Addition status"]')!.click();
  await wait();
  byText('Not added').click();
  await wait();
  assert(
    !document.getElementById('script-candidate-test') &&
      Boolean(document.getElementById('script-candidate-dev')),
    'Not added status must exclude saved commands',
  );
  byText('Clear filters').click();
  document.querySelector<HTMLButtonElement>('button[aria-label="Filters"]')!.click();
  await wait();
  deferMain = true;
  document.querySelector<HTMLButtonElement>('button[aria-label="Refresh"]')!.click();
  await until(() => Boolean(resolveOld), 'Expected pending scan');
  document.querySelector<HTMLButtonElement>('button[aria-label="Workspace"]')!.click();
  await wait();
  byText('feature').click();
  await until(
    () => Boolean(document.getElementById('script-candidate-feature-task')),
    'Workspace switch must scan new workspace',
  );
  resolveOld!(result());
  await wait();
  assert(
    !document.getElementById('script-candidate-dev'),
    'Late scan must not replace current Workspace',
  );
  resolveOld = undefined;
  document.querySelector<HTMLButtonElement>('button[aria-label="Workspace"]')!.click();
  await wait();
  byText('main').click();
  await until(() => Boolean(resolveOld), 'Switching to main must start a pending scan');
  document.querySelector<HTMLButtonElement>('button[aria-label="Workspace"]')!.click();
  await wait();
  byText('feature').click();
  await until(
    () =>
      Boolean(document.getElementById('script-candidate-feature-task')) &&
      !document.querySelector<HTMLButtonElement>('button[aria-label="Refresh"]')!.disabled,
    'Returning to the previously scanned Workspace must restore a usable list',
  );
  resolveOld!(result());
  await wait();
  assert(
    !document.getElementById('script-candidate-dev'),
    'A late response must not replace the restored Workspace',
  );
  byText('Manual').click();
  await wait();
  assert(
    (document.getElementById('script-name') as HTMLInputElement).value === '',
    'Reopen should reset manual draft',
  );
  byText('Auto-discover').click();
  await wait();
  document.querySelector<HTMLButtonElement>('button[aria-label="Details: feature-task"]')!.click();
  await wait();
  const searchRect = document
    .querySelector<HTMLInputElement>(
      'input[aria-label="Search commands, packages, or directories"]',
    )!
    .getBoundingClientRect();
  const workspaceRect = document
    .querySelector<HTMLButtonElement>('button[aria-label="Workspace"]')!
    .getBoundingClientRect();
  const refreshRect = document
    .querySelector<HTMLButtonElement>('button[aria-label="Refresh"]')!
    .getBoundingClientRect();
  assert(
    searchRect.right <= workspaceRect.left &&
      workspaceRect.right <= refreshRect.left &&
      Math.abs(searchRect.top - refreshRect.top) < 4 &&
      searchRect.width > workspaceRect.width,
    'Toolbar must keep search, Workspace and refresh on one row with search taking most space',
  );
  for (const dark of [false, true]) {
    document.documentElement.classList.toggle('dark', dark);
    await wait(200);
    const dialog = document.querySelector<HTMLElement>('[role=dialog]')!;
    assert(dialog.scrollWidth <= dialog.clientWidth + 1, 'Dialog must not overflow horizontally');
  }
  Object.assign(window, {
    discoveryFixture: {
      setEditor: openEditor,
      prepareStickyProbe: async () => {
        deferMain = false;
        openEditor!(null);
        await wait(250);
        openEditor!({ mode: 'create' });
        await until(
          () => Boolean(document.getElementById('script-candidate-dev')),
          'Sticky probe did not load',
        );
        await wait(250);
      },
    },
  });
  console.log('SCRIPT_DISCOVERY_UI: PASS');
}
void run().catch((error) =>
  console.error('SCRIPT_DISCOVERY_UI: FAIL', error instanceof Error ? error.stack : String(error)),
);
