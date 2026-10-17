import type { ChatAgentDescriptor, SubagentTab } from '@hearth/contracts';
import { useCallback, useLayoutEffect, useRef } from 'react';
import { Button } from '@hearth/ui/components/button';
import { useAgentDetail } from './use-agent-detail';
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
  const { snapshot, error, retry, loadOlder, loadingOlder } = useAgentDetail(
    tab.parentThreadId,
    tab.agentId,
  );
  const scroll = useRef<HTMLDivElement>(null);
  const followLatest = useRef(true);
  useLayoutEffect(() => {
    followLatest.current = true;
  }, [tab.parentThreadId, tab.agentId]);
  useLayoutEffect(() => {
    if (followLatest.current && !loadingOlder && scroll.current)
      scroll.current.scrollTop = scroll.current.scrollHeight;
  }, [snapshot, loadingOlder]);
  const projects = useAppStore((state) => state.projects);
  const selectWorkspace = useAppStore((state) => state.selectWorkspace);
  const openSubagent = useAppStore((state) => state.openSubagent);
  const contentWorkspace = projects
    .flatMap((project) => project.workspaces)
    .find((workspace) => workspace.id === snapshot?.agent.workspaceId);
  const sidebarWorkspace = projects
    .flatMap((project) => project.workspaces)
    .find((workspace) => workspace.id === tab.workspaceId);
  const older = async () => {
    followLatest.current = false;
    const element = scroll.current;
    const height = element?.scrollHeight ?? 0;
    const top = element?.scrollTop ?? 0;
    await loadOlder();
    requestAnimationFrame(() => {
      if (element) element.scrollTop = top + element.scrollHeight - height;
    });
  };

  const onOpenFile = useCallback(
    async (relativePath: string, line?: number, column?: number) => {
      if (!contentWorkspace) return;
      await selectWorkspace(contentWorkspace);
      if (useAppStore.getState().workspaceSession?.workspaceId !== contentWorkspace.id) return;
      await openFile(
        relativePath,
        relativePath.split('/').at(-1) ?? relativePath,
        line ? { line, ...(column ? { column } : {}) } : undefined,
      );
    },
    [openFile, selectWorkspace, contentWorkspace],
  );

  if (!snapshot) {
    return (
      <div className="grid min-h-0 flex-1 place-items-center text-sm text-muted-foreground">
        <div>
          {error ?? t('chat.agents.loadingDetails')}
          {error ? (
            <Button variant="ghost" onClick={retry}>
              {t('chatFileLink.retry')}
            </Button>
          ) : null}
        </div>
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

      {error ? (
        <Button variant="ghost" onClick={retry}>
          {error} · {t('chatFileLink.retry')}
        </Button>
      ) : null}
      {snapshot.parentAgent && sidebarWorkspace ? (
        <Button
          variant="ghost"
          className="justify-start"
          onClick={() =>
            void openSubagent(
              sidebarWorkspace,
              snapshot.parentAgent!.parentThreadId,
              snapshot.parentAgent!,
            )
          }
        >
          {t('chat.agents.backToParent')}
        </Button>
      ) : null}
      {snapshot.children?.length && sidebarWorkspace ? (
        <div className="flex flex-wrap gap-1 px-5 py-2">
          {snapshot.children.map((child) => (
            <Button
              key={child.id}
              variant="ghost"
              size="sm"
              onClick={() => void openSubagent(sidebarWorkspace, child.parentThreadId, child)}
            >
              {child.title} · {t(`chat.agents.status.${child.status}`)}
            </Button>
          ))}
        </div>
      ) : null}
      <div
        ref={scroll}
        onScroll={() => {
          const element = scroll.current;
          if (element)
            followLatest.current =
              element.scrollHeight - element.scrollTop - element.clientHeight < 64;
        }}
        className="app-scrollbar min-h-0 flex-1 overflow-auto"
      >
        {snapshot.page?.hasOlder ? (
          <Button
            variant="ghost"
            className="w-full"
            disabled={loadingOlder}
            onClick={() => void older()}
          >
            {t('chat.agents.loadOlder')}
          </Button>
        ) : null}
        <ChatDisclosureScope.Provider
          value={{ threadId: tab.parentThreadId, prefix: `agent:${tab.agentId}:` }}
        >
          <ReadOnlyChatTimeline
            threadId={snapshot.agent.threadId ?? tab.parentThreadId}
            messages={snapshot.messages}
            activities={snapshot.activities}
            running={ACTIVE_STATUSES.has(snapshot.agent.status)}
            workspaceId={snapshot.agent.workspaceId}
            workspacePath={
              snapshot.workspacePath ??
              contentWorkspace?.path ??
              (snapshot.agent.workspaceId === tab.workspaceId ? workspacePath : '')
            }
            onOpenFile={onOpenFile}
          />
        </ChatDisclosureScope.Provider>
      </div>
    </section>
  );
}
