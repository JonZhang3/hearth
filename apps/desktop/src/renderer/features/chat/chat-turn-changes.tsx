import { navigateWorkspace } from '../detached-tabs/workspace-navigation';
import { loadTurnChanges } from './turn-changes-loader';
import { useEffect, useId, useMemo, useState } from 'react';
import { useShallow } from 'zustand/react/shallow';
import type { ThreadId, TurnId, WorkspaceId, TurnChangesResult } from '@hearth/contracts';
import { useTranslation } from 'react-i18next';
import { HugeiconsIcon } from '@hugeicons/react';
import { ArrowRight01Icon, UnfoldLessIcon, UnfoldMoreIcon } from '@hugeicons/core-free-icons';
import { Button } from '@hearth/ui/components/button';
import { DiffButton } from '../files/diff-controls';
import { buildTurnChangesTree, type TurnChangeNode } from './turn-changes-tree';
import { useAppStore } from '../../store/app-store';
import { FileTypeIcon } from '../../components/file-type-icon';

/** Queries a complete durable turn even when its tool rows are outside the timeline window. */
export function ChatTurnChanges({
  workspaceId,
  threadId,
  turnId,
}: {
  workspaceId: WorkspaceId;
  threadId: ThreadId;
  turnId: TurnId;
}) {
  const { t } = useTranslation();
  const openGitDiff = useAppStore((state) => state.openGitDiff);
  const status = useAppStore((state) => state.chatThreads[threadId]?.snapshot?.thread.status);
  const running = useAppStore((state) => {
    const snapshot = state.chatThreads[threadId]?.snapshot;
    const thread = snapshot?.thread;
    return (
      thread?.agentTurn?.logicalTurnId === turnId ||
      thread?.activeTurnId === turnId ||
      (thread?.latestTurn?.turnId === turnId && thread.latestTurn.state === 'running') ||
      Boolean(
        snapshot?.messages.some(
          (message) =>
            (message.logicalTurnId ?? message.turnId) === turnId && message.status === 'streaming',
        ),
      )
    );
  });
  const [revision, setRevision] = useState(0);
  useEffect(
    () =>
      window.hearth.chat.onUpdated((event) => {
        if (event.threadId === threadId && event.turnChanges?.turnId === turnId)
          setRevision((value) => Math.max(value + 1, event.turnChanges!.revision));
      }),
    [threadId, turnId],
  );
  // Late file events can replace evidence without changing the thread's running state.
  const evidence = useAppStore(
    useShallow((state) =>
      (state.chatThreads[threadId]?.snapshot?.activities ?? []).filter(
        (activity) =>
          (activity.logicalTurnId ?? activity.turnId) === turnId &&
          (activity.kind === 'diff' ||
            (activity.kind === 'tool' &&
              activity.status === 'done' &&
              (activity.payload.action === 'edit' ||
                activity.payload.itemType === 'file-change' ||
                (Array.isArray(activity.payload.changedFiles) &&
                  activity.payload.changedFiles.length > 0)))),
      ),
    ),
  );
  const [summary, setSummary] = useState<TurnChangesResult[number]>();
  const [open, setOpen] = useState(true);
  const contentId = useId();
  const [collapsed, setCollapsed] = useState<Set<string>>(() => new Set());
  const nodes = useMemo(() => buildTurnChangesTree(summary?.files ?? []), [summary]);
  useEffect(() => {
    if (running) return;
    let active = true;
    void loadTurnChanges({ workspaceId, threadId, turnIds: [turnId] }).then(
      ([value]) => {
        if (active) setSummary(value);
      },
      () => {
        if (active) setSummary(undefined);
      },
    );
    return () => {
      active = false;
    };
  }, [workspaceId, threadId, turnId, status, evidence, running, revision]);
  if (
    running ||
    !summary?.files.length ||
    summary.turnId !== turnId ||
    (summary.phase && summary.phase !== 'settled')
  )
    return null;
  const openDiff = (path: string, expandAll = false) =>
    void navigateWorkspace(workspaceId, () =>
      openGitDiff(
        { kind: 'chat-activity', threadId, turnId, activityId: `turn:${turnId}`, path },
        t('diffViewer.turn'),
        expandAll,
      ),
    );
  const directories: string[] = [];
  const collect = (items: TurnChangeNode[]) =>
    items.forEach((node) => {
      if (!node.file) {
        directories.push(node.path);
        collect(node.children);
      }
    });
  collect(nodes);
  const allExpanded = directories.every((path) => !collapsed.has(path));
  const totals = {
    additions: summary.files.some((file) => file.additions !== undefined)
      ? summary.files.reduce((sum, file) => sum + (file.additions ?? 0), 0)
      : undefined,
    deletions: summary.files.some((file) => file.deletions !== undefined)
      ? summary.files.reduce((sum, file) => sum + (file.deletions ?? 0), 0)
      : undefined,
  };
  const renderNode = (node: TurnChangeNode, depth: number) => {
    const expanded = !collapsed.has(node.path);
    return (
      <li key={node.path}>
        <button
          type="button"
          title={node.file?.path ?? node.path}
          aria-expanded={node.file ? undefined : expanded}
          className="flex min-h-8 w-full items-center gap-2 rounded-md py-1 pr-2 text-left text-sm hover:bg-state-hover focus-visible:bg-state-hover focus-visible:outline-none"
          style={{ paddingInlineStart: 8 + depth * 14 }}
          onClick={() =>
            node.file
              ? openDiff(node.file.path)
              : setCollapsed((current) => {
                  const next = new Set(current);
                  if (next.has(node.path)) next.delete(node.path);
                  else next.add(node.path);
                  return next;
                })
          }
        >
          {!node.file ? (
            <HugeiconsIcon
              icon={ArrowRight01Icon}
              className={`size-3.5 shrink-0 text-muted-foreground transition-transform motion-reduce:transition-none ${expanded ? 'rotate-90' : ''}`}
            />
          ) : directories.length > 0 ? (
            <span className="size-3.5 shrink-0" aria-hidden />
          ) : null}
          <FileTypeIcon path={node.file?.path ?? node.path} directory={!node.file} />
          <span className={`min-w-0 flex-1 truncate ${node.file ? '' : 'text-muted-foreground'}`}>
            {node.name}
          </span>
          {node.file?.state === 'missing' ? (
            <span
              className="max-w-[45%] shrink-0 truncate text-xs text-muted-foreground"
              title={t('diffViewer.unavailable')}
            >
              {t('diffViewer.unavailable')}
            </span>
          ) : (
            <ChangeStats {...node} />
          )}
        </button>
        {!node.file && expanded && (
          <ul>{node.children.map((child) => renderNode(child, depth + 1))}</ul>
        )}
      </li>
    );
  };
  return (
    <section
      data-turn-changes={turnId}
      className="my-3 w-full min-w-0 self-stretch overflow-hidden rounded-2xl border border-edge bg-background"
      aria-label={t('diffViewer.turn')}
    >
      <header className="relative flex min-h-10 flex-wrap items-center justify-between gap-x-3 gap-y-1 bg-sunken px-3 py-1.5">
        <button
          type="button"
          className="absolute inset-0 rounded-t-2xl focus-visible:bg-state-hover focus-visible:outline-none"
          aria-label={t('diffViewer.turn')}
          aria-expanded={open}
          aria-controls={contentId}
          onClick={() => setOpen((value) => !value)}
        />
        <div className="pointer-events-none relative flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 text-sm">
          <HugeiconsIcon
            icon={ArrowRight01Icon}
            className={`size-3.5 shrink-0 text-muted-foreground transition-transform motion-reduce:transition-none ${open ? 'rotate-90' : ''}`}
          />
          <span className="font-medium tabular-nums">
            {t('diffViewer.turnFiles', { count: summary.files.length })}
          </span>
          <ChangeStats {...totals} />
          {summary.state !== 'ready' && (
            <span className="text-xs text-muted-foreground">{t('diffViewer.partialTurn')}</span>
          )}
        </div>
        <div className="relative ml-auto flex shrink-0 items-center gap-1">
          {directories.length > 0 && (
            <DiffButton
              label={t(allExpanded ? 'diffViewer.collapseFolders' : 'diffViewer.expandFolders')}
              onClick={() => setCollapsed(allExpanded ? new Set(directories) : new Set())}
            >
              <HugeiconsIcon icon={allExpanded ? UnfoldLessIcon : UnfoldMoreIcon} />
            </DiffButton>
          )}
          <Button
            variant="outline"
            size="sm"
            aria-label={t('diffViewer.openTurnDiff')}
            onClick={() => openDiff(summary.files[0]!.path, true)}
          >
            {t('diffViewer.openTurnDiff')}
          </Button>
        </div>
      </header>
      <ul
        id={contentId}
        hidden={!open}
        className="app-scrollbar max-h-80 overflow-x-hidden overflow-y-auto overscroll-y-auto border-t border-edge p-1.5"
      >
        {nodes.map((node) => renderNode(node, 0))}
      </ul>
    </section>
  );
}

function ChangeStats({ additions, deletions }: { additions?: number; deletions?: number }) {
  if (!additions && !deletions) return null;
  return (
    <span className="flex shrink-0 items-center gap-2 text-xs tabular-nums">
      {!!additions && <span className="text-git-added">+{additions}</span>}
      {!!deletions && <span className="text-git-deleted">−{deletions}</span>}
    </span>
  );
}
