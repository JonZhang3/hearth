import '../src/renderer/index.css';
import { createRoot } from 'react-dom/client';
import { loader } from '@monaco-editor/react';
import { readDiffViewState } from '../src/renderer/features/files/diff-view-state';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { ChatTurnFileSummarySchema, GitDiffTabSchema, ThreadIdSchema } from '@hearth/contracts';
import { mountResponseFixture } from './chat-response.browser-test';
import { useAppStore } from '../src/renderer/store/app-store';
import { GitDiffView } from '../src/renderer/features/files/git-diff-view';

const wait = (ms = 350) => new Promise((resolve) => setTimeout(resolve, ms));
const checks: string[] = [];
function check(name: string, ok: boolean) {
  if (!ok) throw new Error(name);
  checks.push(name);
}
async function run() {
  await mountResponseFixture();
  const host = document.body.lastElementChild as HTMLElement;
  host.style.cssText = 'height:0;flex:1;display:flex';
  const id = ThreadIdSchema.parse('fixture-chat');
  const current = useAppStore.getState().chatThreads[id]!;
  const summary = ChatTurnFileSummarySchema.parse({
    turnId: 'turn',
    messageId: 'user',
    source: 'provider',
    state: 'pending',
    files: [
      { path: 'src/scroll.ts', kind: 'modified', additions: 40, deletions: 1, activityId: 'edit' },
    ],
  });
  useAppStore.setState({
    chatThreads: {
      [id]: { ...current, snapshot: { ...current.snapshot!, turnFileChanges: [summary] } },
    },
  });
  await wait();
  check(
    'calculation state stays out of card',
    !host.textContent!.includes('临时结果') && !host.textContent!.includes('正在统计变更'),
  );
  const final = ChatTurnFileSummarySchema.parse({
    ...summary,
    source: 'checkpoint',
    state: 'ready',
    canUndo: true,
    files: Array.from({ length: 6 }, (_, i) => ({
      path: `src/file-${i}.ts`,
      kind: 'modified',
      additions: i + 1,
      deletions: 1,
    })),
  });
  const sequence = (useAppStore.getState().chatThreads[id]?.observedSequence ?? 0) + 1;
  useAppStore.getState().applyChatUpdated({
    type: 'chat.updated',
    eventId: 'finish',
    createdAt: new Date().toISOString(),
    workspaceId: current.snapshot!.thread.workspaceId,
    threadId: id,
    sequence,
    thread: current.snapshot!.thread,
    turnFileChanges: [final],
  });
  await wait();
  check('final count updates without draft input', host.textContent!.includes('已编辑 6 个文件'));
  check('temporary state disappears', !host.textContent!.includes('临时结果'));
  check('draft unchanged', useAppStore.getState().chatThreads[id]?.draft === current.draft);
  check(
    'chat card is a flat file list',
    !host.textContent!.includes('折叠全部目录') && host.textContent!.includes('src/file-0.ts'),
  );
  const fileRow = host.querySelector<HTMLButtonElement>('button[title="src/file-0.ts"]')!;
  fileRow.dispatchEvent(
    new MouseEvent('contextmenu', { bubbles: true, clientX: 200, clientY: 300, button: 2 }),
  );
  await wait();
  check(
    'file context menu exposes copy and review',
    document.body.textContent!.includes('复制相对路径') &&
      document.body.textContent!.includes('查看本轮差异'),
  );
  document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
  await wait();
  const before = host.querySelector('button[aria-expanded="true"]');
  useAppStore.getState().setChatDraft(id, 'typing');
  await wait();
  check('draft does not remount file tree', !before || before.isConnected);
  let reviewSummary = final;
  let failReview = false;
  let undoExecutions = 0;
  let undoConflicts = ['src/file-0.ts'];
  window.hearth.chat.action = async (_threadId, action) => {
    if (action.action === 'turn.files.undo.preview')
      return {
        action: action.action,
        paths: final.files.map((file) => file.path),
        conflicts: undoConflicts,
        basedOnSequence: sequence,
      };
    if (action.action === 'turn.files.undo.execute') {
      undoExecutions++;
      return { action: action.action, summary: { ...final, undoState: 'done', canUndo: false } };
    }
    if (failReview) throw new Error('Injected review failure');
    return { action: 'turn.files', summary: reviewSummary };
  };
  const undo = [...host.querySelectorAll<HTMLButtonElement>('button')].find(
    (button) => button.textContent === '撤销',
  )!;
  undo.click();
  await wait();
  let dialog = document.querySelector('[role="dialog"]')!;
  check('undo explains conversation retention', dialog.textContent!.includes('保留聊天记录'));
  check(
    'undo conflict disables confirmation',
    [...dialog.querySelectorAll<HTMLButtonElement>('button')].find(
      (button) => button.textContent === '撤销',
    )!.disabled,
  );
  [...dialog.querySelectorAll<HTMLButtonElement>('button')]
    .find((button) => button.textContent === '取消')!
    .click();
  await wait();
  undoConflicts = [];
  undo.click();
  await wait();
  dialog = document.querySelector('[role="dialog"]')!;
  [...dialog.querySelectorAll<HTMLButtonElement>('button')]
    .find((button) => button.textContent === '撤销')!
    .click();
  await wait();
  check(
    'undo confirms once and shows completion',
    undoExecutions === 1 && host.textContent!.includes('已撤销'),
  );
  check('undo retains original summary', host.textContent!.includes('已编辑 6 个文件'));
  let diffRequests = 0;

  Object.assign(window.hearth, {
    git: {
      diff: async () => {
        diffRequests++;
        return { state: 'text', original: 'before\n', modified: 'after\n' };
      },
    },
  });
  const review = document.createElement('div');
  review.style.cssText = 'height:600px;display:flex';
  document.body.append(review);
  host.style.display = 'none';
  const root = createRoot(review);
  let tab = GitDiffTabSchema.parse({
    id: 'review',
    kind: 'git-diff',
    status: 'ready',
    title: 'Review',
    workspaceId: current.snapshot!.thread.workspaceId,
    createdAt: new Date().toISOString(),
    source: {
      kind: 'chat-checkpoint',
      threadId: id,
      messageId: 'user',
      reviewTurnId: 'turn',
      path: final.files[0]!.path,
    },
  });
  const render = () =>
    root.render(
      <TooltipProvider>
        <GitDiffView tab={tab} />
      </TooltipProvider>,
    );
  useAppStore.setState({
    openGitDiff: async (source) => {
      tab = { ...tab, source };
      render();
    },
  });
  render();
  await wait(1500);
  check('review loads selected file only', diffRequests === 1);
  const header = (path: string) =>
    review.querySelector<HTMLButtonElement>(`button[aria-label="${path}"]`)!;
  check('review has no directory sidebar', !review.querySelector('aside'));
  check(
    'review uses inline layout by default',
    !review.querySelector('.monaco-diff-editor.side-by-side'),
  );
  header(final.files[1]!.path).click();
  await wait(700);
  check(
    'multiple files expand independently',
    diffRequests === 2 &&
      header(final.files[0]!.path).getAttribute('aria-expanded') === 'true' &&
      header(final.files[1]!.path).getAttribute('aria-expanded') === 'true',
  );
  const monaco = await loader.init();
  const selectedModel = monaco.editor
    .getModels()
    .find((model) => model.uri.toString().includes('file-0.ts') && model.getValue() === 'after\n')!;
  const selectedEditor = monaco.editor
    .getEditors()
    .find((editor) => editor.getModel() === selectedModel)!;
  selectedEditor.setSelection({
    startLineNumber: 1,
    startColumn: 2,
    endLineNumber: 1,
    endColumn: 4,
  });
  header(final.files[0]!.path).click();
  await wait();
  check(
    'collapsed editor saves its view state',
    Boolean(readDiffViewState(`${tab.id}:${final.files[0]!.path}`)),
  );
  header(final.files[0]!.path).click();
  await wait(700);
  check('reopening uses immutable cache', diffRequests === 2);
  const reopenedModel = monaco.editor
    .getModels()
    .find((model) => model.uri.toString().includes('file-0.ts') && model.getValue() === 'after\n')!;
  const reopenedEditor = monaco.editor
    .getEditors()
    .find((editor) => editor.getModel() === reopenedModel)!;
  check(
    'reopening restores selection',
    reopenedEditor.getSelection()?.startColumn === 2 &&
      reopenedEditor.getSelection()?.endColumn === 4,
  );
  const layout = review.querySelector<HTMLButtonElement>('button[aria-label="切换到并排差异"]');
  check('global layout toggle exists', Boolean(layout));
  layout!.click();
  await wait();
  check(
    'global layout toggles existing editors',
    Boolean(review.querySelector('.monaco-diff-editor.side-by-side')),
  );
  const wrap = review.querySelector<HTMLButtonElement>('button[aria-label="自动换行"]');
  check('global wrap toggle exists', Boolean(wrap));
  wrap!.click();
  await wait();
  check('wrap toggle retains editors', Boolean(review.querySelector('.monaco-diff-editor')));
  const viewport = review.querySelector<HTMLElement>('[data-turn-review-viewport]')!;
  const total = viewport.firstElementChild!.getBoundingClientRect().height;
  await wait(700);
  check(
    'content height settles without growing every frame',
    Math.abs(viewport.firstElementChild!.getBoundingClientRect().height - total) < 3,
  );
  check('Monaco diff rendered', Boolean(review.querySelector('.monaco-diff-editor')));
  const collapseAll = [...review.querySelectorAll<HTMLButtonElement>('button')].find(
    (button) => button.textContent === '折叠全部文件',
  )!;
  collapseAll.click();
  await wait();
  check('global collapse removes all editors', !review.querySelector('.monaco-diff-editor'));
  const expandAll = [...review.querySelectorAll<HTMLButtonElement>('button')].find(
    (button) => button.textContent === '展开全部文件',
  )!;
  expandAll.click();
  await wait(1000);
  check(
    'global expand opens multiple files',
    review.querySelectorAll('button[aria-expanded="true"]').length >= 2,
  );
  document.documentElement.classList.add('dark');
  document.documentElement.style.setProperty('--ui-font-size', '16px');
  document.documentElement.style.setProperty('--code-font-size', '18px');
  await wait(700);
  check(
    'theme and font changes preserve review',
    Boolean(review.querySelector('.monaco-diff-editor')) &&
      getComputedStyle(review.querySelector('[data-turn-review]')!).fontSize === '16px',
  );
  document.documentElement.classList.remove('dark');
  document.documentElement.style.removeProperty('--ui-font-size');
  document.documentElement.style.removeProperty('--code-font-size');
  reviewSummary = {
    ...final,
    files: Array.from({ length: 300 }, (_, i) => ({
      path: `very/long/directory/for/review/file-${i}.ts`,
      kind: 'modified',
      additions: 1,
      deletions: 0,
    })),
  };
  tab = {
    ...tab,
    source: {
      ...tab.source,
      kind: 'chat-checkpoint',
      threadId: id,
      messageId: 'user',
      reviewTurnId: 'many',
      path: reviewSummary.files[299]!.path,
    },
  };
  failReview = true;
  render();
  await wait();
  const retry = [...review.querySelectorAll<HTMLButtonElement>('button')].find(
    (button) => button.textContent === '重试',
  )!;
  check('failed review offers retry', Boolean(retry));
  failReview = false;
  retry.click();
  await wait(1200);
  check(
    'selected distant file is expanded and positioned',
    header(reviewSummary.files[299]!.path)?.getAttribute('aria-expanded') === 'true',
  );
  check(
    'large review keeps mounted rows bounded',
    review.querySelectorAll('[data-review-file]').length < 25,
  );
  const scroller = review.querySelector<HTMLElement>('[data-turn-review-viewport]')!;
  scroller.scrollTop = 0;
  scroller.dispatchEvent(new Event('scroll'));
  await wait(700);
  check('outer scroll exposes first files', Boolean(header(reviewSummary.files[0]!.path)));
  console.log('CHAT_REVIEW:SCREENSHOT');
  await wait(700);
  root.unmount();
  review.remove();
  host.style.display = 'flex';
  useAppStore.getState().applyChatUpdated({
    type: 'chat.updated',
    eventId: 'empty',
    createdAt: new Date().toISOString(),
    workspaceId: current.snapshot!.thread.workspaceId,
    threadId: id,
    sequence: sequence + 1,
    thread: current.snapshot!.thread,
    turnFileChanges: [{ ...final, files: [] }],
  });
  await wait();
  check('empty checkpoint removes obsolete card', !host.textContent!.includes('已编辑 6 个文件'));
}
run()
  .then(() => console.log(`CHAT_REVIEW:PASS ${checks.join('; ')}`))
  .catch((error) =>
    console.error(`CHAT_REVIEW:FAIL ${error.stack}; completed: ${checks.join('; ')}`),
  );
