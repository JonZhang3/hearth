import { createRoot } from 'react-dom/client';
import { I18nextProvider } from 'react-i18next';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { ChatTurnChanges } from '../../src/renderer/features/chat/chat-turn-changes';
import { initializeI18n, desktopI18n } from '../../src/renderer/i18n';
import { useAppStore } from '../../src/renderer/store/app-store';
import '../../src/renderer/index.css';

let lateVersion = 0;
let summaryReads = 0;
const updateListeners = new Set<(event: any) => void>();
let capturePhase = 'settled';
(window as any).setTurnPhase = (phase: string, streaming = false) => {
  capturePhase = phase;
  const current = useAppStore.getState().chatThreads.fixture!;
  useAppStore.setState({
    chatThreads: {
      fixture: {
        ...current,
        snapshot: {
          ...current.snapshot!,
          thread: {
            ...current.snapshot!.thread,
            activeTurnId: streaming ? 'single' : null,
            status: streaming ? 'running' : 'idle',
          },
          messages: streaming ? [{ id: 'stream', turnId: 'single', status: 'streaming' }] : [],
        },
      } as never,
    },
  });
  for (const listener of updateListeners)
    listener({ threadId: 'fixture', turnChanges: { turnId: 'single', revision: Date.now() } });
};
window.hearth = {
  chat: {
    onUpdated: (listener: (event: any) => void) => {
      updateListeners.add(listener);
      return () => updateListeners.delete(listener);
    },
  },
  git: {
    turnChanges: async ({ turnIds }: { turnIds: string[] }) => {
      const version = lateVersion;
      document.documentElement.dataset.summaryReads = String(++summaryReads);
      if (version === 1) await new Promise((resolve) => setTimeout(resolve, 200));
      return turnIds.map((turnId) => ({
        turnId,
        state: turnId === 'single' ? 'ready' : 'partial',
        phase: turnId === 'single' ? capturePhase : 'settled',
        source: 'snapshot',
        files:
          turnId === 'single'
            ? [{ path: 'new-file.txt', state: 'text', additions: 1 + version, deletions: 0 }]
            : [
                {
                  path: 'apps/desktop/src/renderer/features/chat/chat-view.tsx',
                  state: 'text',
                  additions: 21,
                  deletions: 8,
                },
                {
                  path: 'apps/desktop/src/renderer/features/chat/chat-turn-changes.tsx',
                  state: 'text',
                  additions: 86,
                  deletions: 12,
                },
                {
                  path: 'packages/runtime/src/chat-manager.ts',
                  state: 'text',
                  additions: 6,
                  deletions: 2,
                },
                { path: 'README.md', state: 'text', additions: 3, deletions: 0 },
                { path: 'historical.txt', state: 'missing' },
              ],
      }));
    },
  },
} as unknown as typeof window.hearth;
await initializeI18n('zh-CN');
await desktopI18n.changeLanguage('zh-CN');
useAppStore.getState().initializeTheme();
useAppStore.getState().initializeTypography();
useAppStore.setState({
  chatThreads: {
    fixture: { snapshot: { thread: { status: 'idle' }, activities: [], messages: [] } } as never,
  },
  openGitDiff: async (source, _title, expandAll) => {
    document.documentElement.dataset.openedDiff = JSON.stringify({ source, expandAll });
  },
});
createRoot(document.getElementById('root')!).render(
  <I18nextProvider i18n={desktopI18n}>
    <TooltipProvider>
      <main className="mx-auto flex w-full max-w-2xl flex-col items-start p-6">
        <button
          id="late-edit"
          onClick={() => {
            lateVersion++;
            const current = useAppStore.getState().chatThreads.fixture!;
            useAppStore.setState({
              chatThreads: {
                fixture: {
                  ...current,
                  snapshot: {
                    ...current.snapshot!,
                    activities: [
                      {
                        id: 'late-file',
                        turnId: 'single',
                        kind: 'tool',
                        status: 'done',
                        payload: { itemType: 'file-change', action: 'edit' },
                        updatedAt: String(lateVersion),
                      },
                    ],
                  },
                } as never,
              },
            });
          }}
        >
          Late edit
        </button>
        <button
          id="unrelated-update"
          onClick={() => {
            const current = useAppStore.getState().chatThreads.fixture!;
            useAppStore.setState({
              chatThreads: {
                fixture: {
                  ...current,
                  snapshot: {
                    ...current.snapshot!,
                    activities: [
                      ...current.snapshot!.activities,
                      {
                        id: 'other-turn',
                        turnId: 'other',
                        kind: 'tool',
                        status: 'done',
                        payload: { itemType: 'file-change', action: 'edit' },
                      },
                    ],
                  },
                } as never,
              },
            });
          }}
        >
          Unrelated update
        </button>
        <ChatTurnChanges
          workspaceId={'fixture' as never}
          threadId={'fixture' as never}
          turnId={'single' as never}
        />
        <ChatTurnChanges
          workspaceId={'fixture' as never}
          threadId={'fixture' as never}
          turnId={'multiple' as never}
        />
      </main>
    </TooltipProvider>
  </I18nextProvider>,
);
