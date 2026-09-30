import { ChatFilePath } from './chat-file-path';
import { HugeiconsIcon } from '@hugeicons/react';
import { ArrowRight01Icon } from '@hugeicons/core-free-icons';
import { memo, useMemo, useRef, useState, useEffect, useLayoutEffect } from 'react';
import { useVirtualizer } from '@tanstack/react-virtual';
import { useTranslation } from 'react-i18next';
import type { ChatTurnFileChange, WorkspaceId } from '@hearth/contracts';
import {
  ContextMenu,
  ContextMenuTrigger,
  ContextMenuContent,
  ContextMenuItem,
} from '@hearth/ui/components/context-menu';
import { Button } from '@hearth/ui/components/button';
import { FileTypeIcon } from '../../components/file-type-icon';
import { useAppStore } from '../../store/app-store';

type Node = { path: string; name: string; file?: ChatTurnFileChange; children: Node[] };
/** Groups immutable paths without changing their identity or rename metadata. */
export function buildChatFileTree(files: readonly ChatTurnFileChange[]): Node[] {
  const roots: Node[] = [];
  const directories = new Map<string, Node>();
  for (const file of files) {
    const parts = file.path.split('/');
    let children = roots;
    for (let index = 0; index < parts.length; index++) {
      const path = parts.slice(0, index + 1).join('/');
      if (index === parts.length - 1)
        children.push({ path, name: parts[index]!, file, children: [] });
      else {
        let directory = directories.get(path);
        if (!directory) {
          directory = { path, name: parts[index]!, children: [] };
          directories.set(path, directory);
          children.push(directory);
        }
        children = directory.children;
      }
    }
  }
  const sort = (nodes: Node[]) => {
    nodes.sort(
      (a, b) => Number(Boolean(a.file)) - Number(Boolean(b.file)) || a.name.localeCompare(b.name),
    );
    nodes.forEach((node) => sort(node.children));
  };
  sort(roots);
  return roots;
}

/** A bounded file tree shared by the transcript and immutable Turn review. */
export const ChatFileTree = memo(function ChatFileTree({
  files,
  workspaceId,
  selectedPath,
  onOpen,
  canOpen,
  flat = false,
}: {
  files: readonly ChatTurnFileChange[];
  flat?: boolean;
  workspaceId?: WorkspaceId;
  selectedPath?: string;
  onOpen(file: ChatTurnFileChange): void;
  canOpen?(file: ChatTurnFileChange): boolean;
}) {
  const { t } = useTranslation();
  const tree = useMemo(
    () =>
      flat
        ? files.map((file) => ({ path: file.path, name: file.path, file, children: [] }))
        : buildChatFileTree(files),
    [files, flat],
  );
  const [collapsed, setCollapsed] = useState<Set<string>>(new Set());
  const viewport = useRef<HTMLDivElement>(null);
  const rows = useMemo(() => {
    const result: { node: Node; depth: number }[] = [];
    const visit = (nodes: Node[], depth: number) =>
      nodes.forEach((node) => {
        result.push({ node, depth });
        if (!collapsed.has(node.path)) visit(node.children, depth + 1);
      });
    visit(tree, 0);
    return result;
  }, [tree, collapsed]);
  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => viewport.current,
    estimateSize: () => 32,
    overscan: 6,
    getItemKey: (index) => rows[index]!.node.path,
  });
  const positionedPath = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (!selectedPath) return;
    setCollapsed((current) => {
      const next = new Set([...current].filter((path) => !selectedPath.startsWith(`${path}/`)));
      return next.size === current.size ? current : next;
    });
  }, [selectedPath]);
  useLayoutEffect(() => {
    if (!selectedPath || positionedPath.current === selectedPath) return;
    const index = rows.findIndex(({ node }) => node.path === selectedPath);
    if (index < 0) return;
    virtualizer.scrollToIndex(index, { align: 'auto' });
    positionedPath.current = selectedPath;
  }, [selectedPath, rows, virtualizer]);
  const directories = useMemo(() => {
    const paths: string[] = [];
    const visit = (nodes: Node[]) =>
      nodes.forEach((node) => {
        if (!node.file) paths.push(node.path);
        visit(node.children);
      });
    visit(tree);
    return paths;
  }, [tree]);
  return (
    <div>
      {directories.length > 0 && (
        <div className="flex justify-end px-2">
          <Button
            variant="ghost"
            size="sm"
            onClick={() => setCollapsed(collapsed.size ? new Set() : new Set(directories))}
          >
            {t(collapsed.size ? 'chatReview.expandAll' : 'chatReview.collapseAll')}
          </Button>
        </div>
      )}
      <div
        ref={viewport}
        className="app-scrollbar overflow-auto"
        style={{ height: Math.min(320, rows.length * 32) }}
      >
        <div style={{ height: virtualizer.getTotalSize(), position: 'relative' }}>
          {virtualizer.getVirtualItems().map((item) => {
            const { node, depth } = rows[item.index]!;
            return (
              <div
                key={node.path}
                style={{
                  position: 'absolute',
                  top: item.start,
                  height: 32,
                  width: '100%',
                  paddingLeft: depth * 14,
                }}
              >
                {node.file ? (
                  <FileRow
                    fullPath={flat}
                    file={node.file}
                    workspaceId={workspaceId}
                    selected={selectedPath === node.path}
                    onOpen={onOpen}
                    enabled={canOpen?.(node.file) ?? true}
                  />
                ) : (
                  <button
                    type="button"
                    className="flex h-8 w-full items-center gap-2 px-2 text-left hover:bg-muted/30"
                    aria-expanded={!collapsed.has(node.path)}
                    onClick={() =>
                      setCollapsed((current) => {
                        const next = new Set(current);
                        if (next.has(node.path)) next.delete(node.path);
                        else next.add(node.path);
                        return next;
                      })
                    }
                  >
                    <HugeiconsIcon
                      icon={ArrowRight01Icon}
                      className={`size-3 shrink-0 ${collapsed.has(node.path) ? '' : 'rotate-90'}`}
                      aria-hidden="true"
                    />
                    <FileTypeIcon path={node.path} directory className="size-4 shrink-0" />
                    <span className="truncate">{node.name}</span>
                  </button>
                )}
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
});

function FileRow({
  fullPath = false,
  file,
  workspaceId,
  selected,
  onOpen,
  enabled,
}: {
  file: ChatTurnFileChange;
  workspaceId?: WorkspaceId;
  selected: boolean;
  fullPath?: boolean;
  enabled: boolean;
  onOpen(file: ChatTurnFileChange): void;
}) {
  const { t } = useTranslation();
  const [exists, setExists] = useState(false);
  const [error, setError] = useState(false);
  const workspacePath = useAppStore(
    (state) =>
      state.projects
        .flatMap((project) => project.workspaces)
        .find((workspace) => workspace.id === workspaceId)?.path,
  );
  const act = (operation: Promise<unknown>) => {
    setError(false);
    void operation.catch(() => setError(true));
  };
  return (
    <ContextMenu
      onOpenChange={(open) => {
        if (!open) return;
        setExists(false);
        if (workspaceId && file.kind !== 'deleted')
          void window.hearth.files
            .resolveReferences(workspaceId, [file.path])
            .then((results) => setExists(Boolean(results[0]?.resolvedPath)))
            .catch(() => setExists(false));
      }}
    >
      <ContextMenuTrigger asChild>
        <button
          type="button"
          disabled={!enabled}
          onClick={() => onOpen(file)}
          title={file.previousPath ? `${file.previousPath} → ${file.path}` : file.path}
          className={`flex h-8 w-full items-center gap-2 px-2 text-left enabled:hover:bg-muted/30 ${selected ? 'bg-muted' : ''}`}
        >
          {!fullPath && <FileTypeIcon path={file.path} className="size-4 shrink-0" />}
          {fullPath ? (
            <ChatFilePath path={file.path} />
          ) : (
            <span className="min-w-0 flex-1 truncate">{file.path.split('/').at(-1)}</span>
          )}
          {!fullPath && (
            <span
              className="shrink-0 text-muted-foreground"
              aria-label={t(`chatReview.${file.previousPath ? 'renamed' : file.kind}`)}
            >
              {file.previousPath
                ? 'R'
                : file.kind === 'added'
                  ? 'A'
                  : file.kind === 'deleted'
                    ? 'D'
                    : 'M'}
            </span>
          )}
          {file.additions !== null && (
            <span className="shrink-0 tabular-nums text-emerald-500">+{file.additions}</span>
          )}
          {file.deletions !== null && (
            <span className="shrink-0 tabular-nums text-destructive">-{file.deletions}</span>
          )}
          {error && <span role="alert">{t('chatReview.actionFailed')}</span>}
        </button>
      </ContextMenuTrigger>
      <ContextMenuContent>
        <ContextMenuItem disabled={!enabled} onSelect={() => onOpen(file)}>
          {t('chatReview.viewDiff')}
        </ContextMenuItem>
        <ContextMenuItem
          disabled={!exists}
          onSelect={() =>
            act(useAppStore.getState().openFile(file.path, file.path.split('/').at(-1)!))
          }
        >
          {t('chatReview.openFile')}
        </ContextMenuItem>
        <ContextMenuItem onSelect={() => act(window.hearth.clipboard.writeText(file.path))}>
          {t('chatReview.copyRelative')}
        </ContextMenuItem>
        <ContextMenuItem
          disabled={!workspacePath}
          onSelect={() =>
            act(
              window.hearth.clipboard.writeText(
                `${workspacePath?.replace(/[\\/]$/, '')}/${file.path}`,
              ),
            )
          }
        >
          {t('chatReview.copyAbsolute')}
        </ContextMenuItem>
        <ContextMenuItem
          disabled={!exists || !workspaceId}
          onSelect={() => act(window.hearth.files.revealEntry(workspaceId!, file.path))}
        >
          {t('chatReview.reveal')}
        </ContextMenuItem>
      </ContextMenuContent>
    </ContextMenu>
  );
}
