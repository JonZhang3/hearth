import '../src/renderer/index.css';
import { createRoot } from 'react-dom/client';
import { StrictMode } from 'react';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { ThemeProvider } from '../src/renderer/theme/theme-provider';
import { ChatMarkdown } from '../src/renderer/features/chat/chat-markdown';
import { ExternalFileEditor } from '../src/renderer/features/files/external-file-editor';
import { useAppStore } from '../src/renderer/store/app-store';
import { initializeI18n } from '../src/renderer/i18n';
import { createWorkspaceSession } from '@hearth/core';
import { WorkspaceIdSchema } from '@hearth/contracts';

const workspaceId = WorkspaceIdSchema.parse('preview-workspace');
const directory = new URLSearchParams(location.search).get('root')!;
const outside = new URLSearchParams(location.search).get('outside')!;
await initializeI18n(['en']);
useAppStore.setState({
  workspaceSession: createWorkspaceSession(workspaceId),
  loadExternalApplications: async () => {},
  availableExternalApplications: [
    { id: 'vscode', label: 'VS Code', category: 'editor', iconDataUrl: null },
    { id: 'file-manager', label: 'Finder', category: 'file-manager', iconDataUrl: null },
  ],
  defaultExternalApplicationId: 'vscode',
  externalApplicationsLoading: false,
});
const opened: Array<{ path: string; line?: number }> = [];
function App() {
  const session = useAppStore((state) => state.workspaceSession);
  const tab = session?.tabs.find((entry) => entry.id === session.activeTabId);
  return (
    <TooltipProvider>
      <ThemeProvider>
        <div
          style={{
            padding: 24,
            height: '100vh',
            boxSizing: 'border-box',
            display: 'flex',
            flexDirection: 'column',
            gap: 16,
          }}
        >
          <div className="markdown-preview prose max-w-none">
            <ChatMarkdown
              workspaceId={workspaceId}
              workspacePath={directory}
              content={`对应代码：[合并函数](${directory}/system-prompt.ts:1)、[Codex](${directory}/codex.ts:3)。\n\n见 [\`prompt-attachments.ts\`](${directory}/attachments.ts:7)。另见 \`attachments.ts:9\`。\n\n外部：[外部函数](${outside}/external.ts:7)。参考目录：\`${outside}\`。`}
              onOpenFile={(path, line) => opened.push({ path, line })}
            />
          </div>
          <div style={{ flex: 1, minHeight: 0 }}>
            {tab?.kind === 'file' && tab.status === 'ready' && tab.externalPath && (
              <ExternalFileEditor tab={tab} />
            )}
          </div>
        </div>
      </ThemeProvider>
    </TooltipProvider>
  );
}
const root = createRoot(document.getElementById('root')!);
root.render(
  <StrictMode>
    <App />
  </StrictMode>,
);
const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
async function until(predicate: () => boolean, label: string) {
  const deadline = performance.now() + 20000;
  while (!predicate()) {
    if (performance.now() > deadline) throw new Error(label);
    await wait(50);
  }
}
try {
  await until(
    () => document.querySelectorAll('.markdown-file-link').length === 6,
    'file links did not render',
  );
  const links = [...document.querySelectorAll<HTMLButtonElement>('.markdown-file-link')];
  await until(
    () => links[5]!.getAttribute('aria-disabled') === 'true',
    'external directory remained openable as a file',
  );
  if (!links[5]!.querySelector('svg') || links[5]!.querySelector('use'))
    throw new Error('external directory did not render the folder icon');
  if (
    links[0]!.textContent !== '合并函数' ||
    links[1]!.textContent !== 'Codex' ||
    links[2]!.textContent !== 'prompt-attachments.ts' ||
    links[3]!.textContent !== 'attachments.ts:9'
  )
    throw new Error('authored labels lost');
  if (
    !links.every((link) => link.querySelector('svg')) ||
    document.querySelectorAll('.markdown-file-link .markdown-file-link').length
  )
    throw new Error('file icon or nested label regression');
  links[0]!.click();
  await until(() => opened.length === 1, 'workspace file did not open');
  if (opened[0]!.path !== 'system-prompt.ts' || opened[0]!.line !== 1)
    throw new Error('workspace navigation lost');
  links[2]!.dispatchEvent(
    new MouseEvent('contextmenu', { bubbles: true, clientX: 180, clientY: 130, button: 2 }),
  );
  await until(() => document.querySelector('[role="menu"]') !== null, 'context menu did not open');
  const text = document.querySelector('[role="menu"]')!.textContent!;
  if (
    !text.includes('VS Code') ||
    !text.includes('Open in') ||
    !text.includes('Copy relative path')
  )
    throw new Error(`open menu incomplete: ${text}`);
  await wait(250);
  console.log('CHAT_FILE_LINKS:SCREENSHOT_MENU');
  await wait(250);
  document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
  await wait(100);
  links[4]!.click();
  await until(
    () => document.querySelector('.monaco-editor') !== null,
    'external source editor not mounted',
  );
  const { monaco } = await import('../src/renderer/features/files/monaco-setup');
  const editor = monaco.editor
    .getEditors()
    .find((editor) => editor.getModel()?.uri.path.includes('/external/'))!;
  await until(() => editor?.getPosition()?.lineNumber === 7, 'external line navigation missing');
  if (!editor.getOption(monaco.editor.EditorOption.readOnly))
    throw new Error('external source not read-only');
  const tab = useAppStore.getState().workspaceSession!.tabs.find((tab) => tab.kind === 'file')!;
  if (await useAppStore.getState().saveFileTab(tab.id, 'should not save'))
    throw new Error('external save succeeded');
  console.log('CHAT_FILE_LINKS:SCREENSHOT_EDITOR');
  await wait(350);
  const replacement = new Promise<void>((resolve) =>
    window.addEventListener('fixture-external-replaced', () => resolve(), { once: true }),
  );
  console.log('CHAT_FILE_LINKS:REPLACE_EXTERNAL');
  await replacement;
  const modelUri = editor.getModel()!.uri.toString();
  document.querySelectorAll<HTMLButtonElement>('.markdown-file-link')[4]!.click();
  await until(
    () =>
      monaco.editor
        .getModels()
        .some(
          (model) => model.uri.toString() === modelUri && model.getValue().includes('refreshed'),
        ),
    'reopening an atomically replaced external file did not refresh the mounted tab',
  );
  if (
    useAppStore.getState().workspaceSession!.tabs.filter((tab) => tab.kind === 'file').length !== 1
  )
    throw new Error('reopening external file duplicated its tab');
  await useAppStore.getState().closeTab(tab.id);
  root.unmount();
  await wait(250);
  console.log('CHAT_FILE_LINKS:PASS');
} catch (error) {
  console.error('CHAT_FILE_LINKS:FAIL', error);
}
