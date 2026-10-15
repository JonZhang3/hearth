import { createRoot } from 'react-dom/client';
import { I18nextProvider } from 'react-i18next';
import { useState } from 'react';
import { Virtualizer } from '@pierre/diffs/react';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { GitDiffView } from '../../src/renderer/features/files/git-diff-view';
import { DiffCard } from '../../src/renderer/features/files/diff-viewer';
import { desktopI18n, initializeI18n } from '../../src/renderer/i18n';
import { useAppStore } from '../../src/renderer/store/app-store';
import {
  runShortcut,
  resolveShortcutContext,
} from '../../src/renderer/features/shortcuts/shortcut-dispatch';
import { MarkdownDiffBlock } from '../../src/renderer/features/chat/markdown-diff-block';
import '../../src/renderer/index.css';

let diffReads = 0;
Object.defineProperty(window, '__diffReads', { configurable: true, get: () => diffReads });
const stress = new URLSearchParams(location.search).has('stress');
window.hearth = {
  git: {
    status: async () => ({
      entries: stress
        ? Array.from({ length: 40 }, (_, index) => ({
            area: 'unstaged',
            path: `src/stress-${index}.ts`,
            additions: 100,
            deletions: 100,
          }))
        : [
            { area: 'staged', path: 'src/shared.ts', additions: 1, deletions: 1 },
            { area: 'unstaged', path: 'src/shared.ts', additions: 1, deletions: 1 },
            { area: 'untracked', path: 'src/new.ts', additions: 1, deletions: 0 },
          ],
    }),
    exportPatch: async () => ({
      state: 'ready',
      patch: '--- a/a.ts\n+++ b/a.ts\n@@ -1 +1 @@\n-old\n+new\n',
    }),
    commitFiles: async () => [
      { path: 'src/commit-one.ts', additions: 2, deletions: 1 },
      { path: 'src/commit-two.ts', additions: 2, deletions: 1 },
    ],
    diff: async (_workspace: string, source: { path: string }) => {
      diffReads++;
      return {
        path: source.path,
        state: 'text',
        original: stress
          ? Array.from({ length: 100 }, (_, i) => `export const oldValue${i} = ${i};\n`).join('')
          : source.path === 'src/new.ts'
            ? 'a = 1;\n'
            : source.path === 'src/commit-two.ts'
              ? context + before + context
              : before,
        modified: stress
          ? Array.from({ length: 100 }, (_, i) => `export const newValue${i} = ${i + 1};\n`).join(
              '',
            )
          : source.path === 'src/new.ts'
            ? ' a=1;\n'
            : source.path === 'src/commit-two.ts'
              ? context + after + context
              : after,
      };
    },
    onChanged: () => () => undefined,
  },
  files: { onChanged: () => () => undefined },
  clipboard: {
    writeText: async (text: string) => {
      document.documentElement.dataset.clipboard = text;
    },
  },
} as unknown as typeof window.hearth;
await initializeI18n('en');
useAppStore.getState().initializeTheme();
useAppStore.getState().initializeTypography();
useAppStore.setState({
  chatThreads: {
    'diff-fixture': { wrappedCodeBlocks: [], codeBlockScrollLeft: new Map() } as never,
  },
});
window.addEventListener('keydown', (event) => {
  if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'f') {
    if (runShortcut('editor.find', resolveShortcutContext(event.target as Element), event))
      event.preventDefault();
  }
});
const context = Array.from({ length: 40 }, (_, index) => `// unchanged context ${index}\n`).join(
  '',
);
const before = 'export function greet(name: string) {\n  return "Hello " + name;\n}\n';
const after =
  'export function greet(name: string) {\n  const greeting = "Welcome " + name;\n  return greeting;\n}\n';
const navigationBefore = Array.from({ length: 300 }, (_, index) => `line ${index + 1}\n`);
const navigationAfter = navigationBefore.slice(200);
navigationAfter[20] = 'changed line 221\n';
function Fixture() {
  const [markdownMount, setMarkdownMount] = useState(0);
  const [viewVisible, setViewVisible] = useState(true);
  const [commitPath, setCommitPath] = useState('src/commit-two.ts');
  const [focusRequest, setFocusRequest] = useState(0);
  const [dark, setDark] = useState(false);
  const [collection, setCollection] = useState<'cards' | 'uncommitted' | 'commit'>(
    stress ? 'uncommitted' : 'cards',
  );
  return (
    <I18nextProvider i18n={desktopI18n}>
      <TooltipProvider>
        <div className="flex h-screen flex-col bg-background text-foreground">
          <header className="flex gap-3 p-2">
            <button onClick={() => setMarkdownMount((value) => value + 1)}>Remount markdown</button>
            <button onClick={() => useAppStore.getState().setDefaultDiffLayout('inline')}>
              Setting inline
            </button>
            <button onClick={() => useAppStore.getState().setDefaultDiffLayout('side-by-side')}>
              Setting split
            </button>
            <button onClick={() => setCollection('uncommitted')}>Uncommitted</button>
            <button onClick={() => setCollection('commit')}>Commit</button>
            <button onClick={() => setViewVisible(false)}>Hide diff</button>
            <button onClick={() => setViewVisible(true)}>Restore diff</button>
            <button
              onClick={() => {
                setCommitPath('src/commit-one.ts');
                setFocusRequest((value) => value + 1);
              }}
            >
              Select first commit file
            </button>
            <button
              onClick={() => {
                setDark(!dark);
                document.documentElement.classList.toggle('dark', !dark);
                useAppStore.setState({ resolvedTheme: dark ? 'light' : 'dark' });
              }}
            >
              Theme
            </button>
            <button
              onClick={() => document.documentElement.style.setProperty('--code-font-size', '20px')}
            >
              Large font
            </button>
          </header>
          {new URLSearchParams(location.search).has('markdown') ? (
            <div data-markdown-fixture className="w-96">
              <MarkdownDiffBlock
                key={markdownMount}
                threadId={'diff-fixture' as never}
                stateId="block"
                code={'-old\n+' + 'very long line '.repeat(50)}
              />
            </div>
          ) : new URLSearchParams(location.search).has('navigation') ? (
            <Virtualizer className="app-scrollbar min-h-0 flex-1 overflow-auto">
              <DiffCard
                path="navigation.ts"
                original={navigationBefore.join('')}
                modified={navigationAfter.join('')}
                showHunkNavigation
              />
            </Virtualizer>
          ) : !viewVisible ? (
            <div>Diff hidden</div>
          ) : collection !== 'cards' ? (
            <GitDiffView
              key={collection}
              tab={{
                id: collection,
                kind: 'git-diff',
                status: 'ready',
                workspaceId: 'fixture' as never,
                createdAt: new Date().toISOString(),
                title: collection,
                collection,
                focusRequest: `${collection}:${focusRequest}`,
                source:
                  collection === 'commit'
                    ? { kind: 'commit', commit: 'abc123', path: commitPath }
                    : { kind: 'status', area: 'unstaged', path: 'src/shared.ts' },
              }}
            />
          ) : (
            <Virtualizer
              className="min-h-0 flex-1 overflow-auto"
              contentClassName="flex flex-col gap-3 p-3"
            >
              <DiffCard
                path="src/greet.ts"
                original={before}
                modified={after}
                onOpenFile={() => undefined}
              />
              <DiffCard path="src/history.ts" patch={'@@ -10,2 +10,2 @@\n context\n-old\n+new\n'} />
              <DiffCard
                path="src/collapsed.ts"
                original={before}
                modified={after}
                defaultOpen={false}
              />
            </Virtualizer>
          )}
        </div>
      </TooltipProvider>
    </I18nextProvider>
  );
}
createRoot(document.getElementById('root')!).render(<Fixture />);
