import { userErrorMessage } from '../../user-error-message';
import type { ChatAgentDescriptor, ChatAgentDetailSnapshot, SubagentTab } from '@hearth/contracts';
import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useAppStore } from '../../store/app-store';
import { ChatAgentAvatar } from './chat-agent-avatar';
import { ChatDisclosureScope } from './chat-disclosure';
import { ReadOnlyChatTimeline } from './chat-view';

const ACTIVE_STATUSES = new Set<ChatAgentDescriptor['status']>(['pending', 'running', 'waiting']);

/** Renders a child execution without exposing parent Chat controls. */
export function SubagentView({ tab, workspacePath }: { tab: SubagentTab; workspacePath: string }) {
  const { t } = useTranslation();
  const openFile = useAppStore((state) => state.openFile);
  const observedSequence = useAppStore(
    (state) => state.chatThreads[tab.parentThreadId]?.observedSequence ?? 0,
  );
  const [snapshot, setSnapshot] = useState<ChatAgentDetailSnapshot>();
  const [error, setError] = useState<string>();

  useEffect(() => {
    let disposed = false;
    const refresh = async () => {
      try {
        const next = await window.hearth.chat.readAgent({
          parentThreadId: tab.parentThreadId,
          agentId: tab.agentId,
        });
        if (disposed) return;
        setSnapshot(next);
        setError(undefined);
      } catch (reason) {
        if (disposed) return;
        setError(userErrorMessage(reason, 'userErrors.chat'));
      }
    };
    void refresh();
    return () => {
      disposed = true;
    };
  }, [observedSequence, tab.agentId, tab.parentThreadId]);

  const onOpenFile = useCallback(
    (relativePath: string, line?: number, column?: number) => {
      void openFile(
        relativePath,
        relativePath.split('/').at(-1) ?? relativePath,
        line ? { line, ...(column ? { column } : {}) } : undefined,
      );
    },
    [openFile],
  );

  if (!snapshot) {
    return (
      <div className="grid min-h-0 flex-1 place-items-center text-sm text-muted-foreground">
        {error ?? t('chat.agents.loadingDetails')}
      </div>
    );
  }

  return (
    <section className="relative flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-background">
      <header className="shrink-0 border-b border-border/70 py-4">
        <div className="flex w-full items-start gap-3 px-5">
          <ChatAgentAvatar agent={snapshot.agent} size={32} className="mt-0.5" />
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
              <h1 className="truncate text-[length:var(--ui-font-size)] font-semibold">
                {snapshot.agent.description ?? snapshot.agent.title}
              </h1>
              <span className="text-xs text-muted-foreground">
                {t(`chat.agents.status.${snapshot.agent.status}`)}
              </span>
            </div>
            {snapshot.agent.subtitle ? (
              <p className="mt-1 truncate text-xs text-muted-foreground">
                {snapshot.agent.subtitle}
              </p>
            ) : null}
          </div>
        </div>
      </header>

      <div className="app-scrollbar min-h-0 flex-1 overflow-auto">
        <ChatDisclosureScope.Provider
          value={{ threadId: tab.parentThreadId, prefix: `agent:${tab.agentId}:` }}
        >
          <ReadOnlyChatTimeline
            threadId={tab.parentThreadId}
            messages={snapshot.messages}
            activities={snapshot.activities}
            running={ACTIVE_STATUSES.has(snapshot.agent.status)}
            workspaceId={tab.workspaceId}
            workspacePath={workspacePath}
            onOpenFile={onOpenFile}
          />
        </ChatDisclosureScope.Provider>
      </div>
    </section>
  );
}
