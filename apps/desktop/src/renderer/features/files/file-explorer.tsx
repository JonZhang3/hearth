import {
  ArrowDown01Icon,
  ClipboardPasteIcon,
  CopyIcon,
  CopyLinkIcon,
  Delete01Icon,
  File01Icon,
  FileAddIcon,
  Folder01Icon,
  FolderAddIcon,
  FolderOpenIcon,
  FolderViewIcon,
  LinkSquare01Icon,
  MoreHorizontalIcon,
  PencilEdit01Icon,
  Refresh01Icon,
  UnfoldLessIcon,
  UnfoldMoreIcon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import type {
  AvailableExternalApplication,
  DirectoryEntry,
  FileTab,
  WorkspaceId,
} from '@hearth/contracts';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@hearth/ui/components/alert-dialog';
import { Button } from '@hearth/ui/components/button';
import {
  ContextMenu,
  ContextMenuCheckboxItem,
  ContextMenuContent,
  ContextMenuGroup,
  ContextMenuItem,
  ContextMenuPortal,
  ContextMenuSeparator,
  ContextMenuSub,
  ContextMenuSubContent,
  ContextMenuSubTrigger,
  ContextMenuTrigger,
} from '@hearth/ui/components/context-menu';
import { Input } from '@hearth/ui/components/input';
import { toast } from '@hearth/ui/components/sonner';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { cn } from '@hearth/ui/lib/utils';
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type CSSProperties,
  type KeyboardEvent as ReactKeyboardEvent,
  type MouseEvent as ReactMouseEvent,
  type PointerEvent as ReactPointerEvent,
} from 'react';
import { useTranslation } from 'react-i18next';

import {
  VirtualTreeViewport,
  type VirtualTreeViewportHandle,
} from '../../components/virtual-tree/virtual-tree';
import { TREE_LEVEL_INDENT } from '../../components/virtual-tree/tree-layout';
import { isFilePathWithin, replaceFilePathPrefix, useAppStore } from '../../store/app-store';
import { useTheme } from '../../theme/theme-provider';
import { ExternalApplicationIcon } from '../external-applications/external-application-icon';
import { absoluteFilePath } from './file-path';
import { FileExplorerDirectoryLoader } from './file-explorer-directory-loader';
import {
  readFileExplorerSessionState,
  writeFileExplorerSessionState,
  type FileExplorerCopiedEntry,
} from './file-explorer-session-state';
import { getFileExplorerGitData, type FileExplorerGitSnapshot } from './file-explorer-git-data';
import {
  buildFileExplorerGitDecorations,
  type FileExplorerGitDecoration,
} from './file-explorer-git-decoration';
import {
  collapseFileExplorerSubtree,
  createFileExplorerExpansionPolicy,
  loadFileExplorerRevealPath,
  loadFileExplorerSubtree,
  mergeFileExplorerExpansionPaths,
} from './file-explorer-expansion';
import {
  resolveFileExplorerOpenInState,
  type FileExplorerOpenInState,
} from './file-explorer-open-in';
import { fileExplorerRowDomId, useFileExplorerRowAdapter } from './file-explorer-row-adapter';
import {
  findVisibleParentPath,
  projectFileExplorerRows,
  type FileExplorerCreateRequest,
  type FileExplorerRow,
} from './file-explorer-tree-model';
import {
  isFileExplorerEntryVisible,
  readFileExplorerVisibility,
  writeFileExplorerVisibility,
  type FileExplorerVisibility,
} from './file-explorer-visibility';
import { parentRelativePath, reconcileFileExplorerChanges } from './file-explorer-watch-reconcile';
import { prefetchFileRead } from './file-resource-cache';
import { detectLanguage, editorKind } from './language';
import { ensureMonacoLanguage } from './monaco-editor';

const TREE_ROW_HEIGHT = 32;
/** Pre-renders twenty 32px rows, or 640px, on each side to prevent gaps during fast scrolling. */
const TREE_OVERSCAN = 20;
/** Biases the row cache toward the active scroll direction before rows become visible. */
const TREE_LOOK_AHEAD = 520;
const DIRECTORY_REFRESH_CONCURRENCY = 6;
const EMPTY_GIT_SNAPSHOT: FileExplorerGitSnapshot = {
  didHitLimit: false,
  entries: [],
  stale: false,
};
const getEmptyGitSnapshot = (): FileExplorerGitSnapshot => EMPTY_GIT_SNAPSHOT;
const subscribeEmptyGitSnapshot = (): (() => void) => () => undefined;

interface TrashRequest {
  entry: DirectoryEntry;
  openFiles: number;
  dirtyFiles: number;
}

interface FileExplorerEntryRowProps {
  contextMenuActive: boolean;
  entry: DirectoryEntry;
  expanded: boolean;
  focused: boolean;
  gitDecoration?: FileExplorerGitDecoration;
  invalidRename: boolean;
  level: number;
  pendingRename: boolean;
  renameLabel: string;
  renameValue: string;
  renaming: boolean;
  onClearInvalidRename: () => void;
  onCommitRename: (entry: DirectoryEntry, value: string) => void;
  onCancelRename: () => void;
  onFocusInput: (input: HTMLInputElement | null) => void;
  onRenameValueChange: (value: string) => void;
}

/** Renders one reusable entry inside a row-pool host. */
function FileExplorerEntryRow(props: FileExplorerEntryRowProps) {
  const {
    contextMenuActive,
    entry,
    expanded,
    focused,
    gitDecoration,
    invalidRename,
    level,
    onCancelRename,
    onClearInvalidRename,
    onCommitRename,
    onFocusInput,
    onRenameValueChange,
    pendingRename,
    renameLabel,
    renameValue,
    renaming,
  } = props;
  const isDirectory = entry.kind === 'directory';

  return (
    <div
      id={fileExplorerRowDomId(entry.relativePath)}
      role="treeitem"
      data-file-entry-id={entry.relativePath}
      data-focus={focused || undefined}
      data-folder={isDirectory || undefined}
      aria-level={level + 1}
      aria-expanded={isDirectory ? expanded : undefined}
      className="z-10 h-full w-max min-w-full ps-(--tree-padding) outline-hidden select-none"
      style={{ '--tree-padding': `${level * TREE_LEVEL_INDENT}px` } as CSSProperties}
    >
      <span
        data-slot="tree-item-label"
        data-ignored={entry.ignored || undefined}
        className={cn(
          'bg-background hover:bg-accent in-data-[focus=true]:bg-accent in-data-[focus=true]:text-accent-foreground flex h-8 w-max min-w-full items-center gap-1 whitespace-nowrap rounded-md px-2 py-1 text-sm transition-colors not-in-data-[folder=true]:ps-7 [&_svg]:pointer-events-none [&_svg]:shrink-0',
          contextMenuActive && 'bg-accent text-accent-foreground',
          entry.ignored && 'text-muted-foreground/60',
        )}
      >
        {isDirectory ? (
          <HugeiconsIcon
            icon={ArrowDown01Icon}
            strokeWidth={2}
            className={cn('size-4 shrink-0 text-muted-foreground', !expanded && '-rotate-90')}
          />
        ) : null}
        <HugeiconsIcon
          icon={isDirectory ? (expanded ? FolderOpenIcon : Folder01Icon) : File01Icon}
          className={cn(
            'size-4 shrink-0 text-muted-foreground',
            entry.ignored && 'text-muted-foreground/50',
          )}
          strokeWidth={1.6}
        />
        {renaming ? (
          <Input
            ref={onFocusInput}
            value={renameValue}
            readOnly={pendingRename}
            aria-busy={pendingRename}
            aria-invalid={invalidRename}
            className="h-6 min-w-32 flex-1 px-1 py-0 text-sm"
            aria-label={renameLabel}
            onChange={(event) => {
              onClearInvalidRename();
              onRenameValueChange(event.target.value);
            }}
            onBlur={(event) => {
              if (pendingRename) onFocusInput(event.currentTarget);
              else onCommitRename(entry, renameValue);
            }}
            onClick={(event) => event.stopPropagation()}
            onPointerDown={(event) => event.stopPropagation()}
            onKeyDown={(event) => {
              if (event.key === 'Enter' && !event.nativeEvent.isComposing) {
                event.preventDefault();
                event.stopPropagation();
                onCommitRename(entry, renameValue);
              } else if (event.key === 'Escape') {
                event.preventDefault();
                event.stopPropagation();
                if (!pendingRename) onCancelRename();
              }
            }}
          />
        ) : (
          <span className={cn('shrink-0', gitDecoration?.className)}>{entry.name}</span>
        )}
        <span
          className={cn(
            'ms-auto w-4 shrink-0 text-center text-xs font-medium',
            gitDecoration?.className,
          )}
        >
          {gitDecoration?.label}
        </span>
      </span>
    </div>
  );
}

/** Runs directory reads with bounded concurrency for very large expanded trees. */
async function runWithConcurrency<T>(
  values: readonly T[],
  concurrency: number,
  task: (value: T) => Promise<void>,
): Promise<void> {
  let nextIndex = 0;
  const workers = Array.from({ length: Math.min(concurrency, values.length) }, async () => {
    while (nextIndex < values.length) {
      const value = values[nextIndex];
      nextIndex += 1;
      if (value !== undefined) await task(value);
    }
  });
  await Promise.all(workers);
}

/** Returns whether a proposed direct entry name can be submitted to Runtime. */
function isValidEntryName(name: string): boolean {
  return (
    name.length > 0 && name.length <= 255 && name !== '.' && name !== '..' && !/[\\/\0]/.test(name)
  );
}

/** Renders Workspace files with native context actions, inline editing, and virtualized directory loading. */
export function FileExplorer({
  gitEnabled,
  workspaceId,
  workspacePath,
  rootName,
  revealRelativePath,
}: {
  gitEnabled: boolean;
  workspaceId: WorkspaceId;
  workspacePath: string;
  rootName: string;
  revealRelativePath?: string;
}) {
  const { resolvedTheme } = useTheme();
  const { t } = useTranslation();
  const openFile = useAppStore((state) => state.openFile);
  const renameFileEntry = useAppStore((state) => state.renameFileEntry);
  const trashFileEntry = useAppStore((state) => state.trashFileEntry);
  const availableExternalApplications = useAppStore((state) => state.availableExternalApplications);
  const externalApplicationsLoading = useAppStore((state) => state.externalApplicationsLoading);
  const externalApplicationsError = useAppStore((state) => state.externalApplicationsError);
  const defaultExternalApplicationId = useAppStore((state) => state.defaultExternalApplicationId);
  const loadExternalApplications = useAppStore((state) => state.loadExternalApplications);
  const platform = window.hearth.getPlatform();
  const restoredSession = useMemo(() => readFileExplorerSessionState(workspaceId), [workspaceId]);
  const rowPoolRef = useRef<VirtualTreeViewportHandle>(null);
  const loadedDirectoriesRef = useRef(
    restoredSession?.directories ?? new Map<string, DirectoryEntry[]>(),
  );
  const directoryLoaderRef = useRef<FileExplorerDirectoryLoader<DirectoryEntry[]> | null>(
    restoredSession?.loader ?? null,
  );
  if (!directoryLoaderRef.current) directoryLoaderRef.current = new FileExplorerDirectoryLoader();
  const refreshQueueRef = useRef(Promise.resolve());
  const treePublishFrameRef = useRef<number | undefined>(undefined);
  const prefetchTimerRef = useRef<number | undefined>(undefined);
  const pendingRenameRef = useRef<string | undefined>(undefined);
  const expansionOperationRef = useRef(0);
  /** Identifies the latest active-file reveal so stale directory reads cannot publish. */
  const revealOperationRef = useRef(0);
  const inlineInputFocusFrameRef = useRef<number | undefined>(undefined);
  const inlineInputNodeRef = useRef<HTMLInputElement | null>(null);
  const initialLoadStartedRef = useRef(false);
  const [copiedEntry, setCopiedEntry] = useState<FileExplorerCopiedEntry | undefined>(
    restoredSession?.copiedEntry,
  );
  const [contextItemId, setContextItemId] = useState<string>();
  const [contextMenuOpen, setContextMenuOpen] = useState(false);
  const [toolbarMenuOpen, setToolbarMenuOpen] = useState(false);
  const [createRequest, setCreateRequest] = useState<FileExplorerCreateRequest | undefined>(
    restoredSession?.createRequest,
  );
  const [createName, setCreateName] = useState(restoredSession?.createName ?? '');
  const [createNameInvalid, setCreateNameInvalid] = useState(false);
  const [creating, setCreating] = useState(false);
  const [expandedPaths, setExpandedPaths] = useState<ReadonlySet<string>>(
    () => new Set(restoredSession?.expandedPaths ?? []),
  );
  const [focusedPath, setFocusedPath] = useState<string | undefined>(restoredSession?.focusedPath);
  const [pendingRevealPath, setPendingRevealPath] = useState<string>();
  const [treeVersion, setTreeVersion] = useState(0);
  const [renamingItem, setRenamingItem] = useState<string | undefined>(
    restoredSession?.renamingItem,
  );
  const [renamingValue, setRenamingValue] = useState(restoredSession?.renamingValue ?? '');
  const [invalidRenameItem, setInvalidRenameItem] = useState<string>();
  const [pendingRenameItem, setPendingRenameItem] = useState<string>();
  const [trashRequest, setTrashRequest] = useState<TrashRequest>();
  const [trashing, setTrashing] = useState(false);
  const [visibility, setVisibility] = useState<FileExplorerVisibility>(() =>
    readFileExplorerVisibility(workspaceId),
  );
  const gitData = useMemo(
    () => (gitEnabled ? getFileExplorerGitData(workspaceId, window.hearth.git) : undefined),
    [gitEnabled, workspaceId],
  );
  const gitSnapshot = useSyncExternalStore(
    gitData?.subscribe ?? subscribeEmptyGitSnapshot,
    gitData?.getSnapshot ?? getEmptyGitSnapshot,
  );
  const rows = useMemo(
    () =>
      projectFileExplorerRows(
        loadedDirectoriesRef.current,
        expandedPaths,
        createRequest,
        visibility,
      ),
    [createRequest, expandedPaths, treeVersion, visibility],
  );
  const createRowIndex = useMemo(
    () => (createRequest ? rows.findIndex((row) => row.type === 'create') : -1),
    [createRequest, rows],
  );
  const entryByPath = useMemo(
    () =>
      new Map(
        rows.flatMap((row) =>
          row.type === 'entry' ? [[row.entry.relativePath, row.entry] as const] : [],
        ),
      ),
    [rows],
  );
  const visibleDirectories = useMemo(
    () =>
      new Set(
        rows.flatMap((row) =>
          row.type === 'entry' && row.entry.kind === 'directory' ? [row.entry.relativePath] : [],
        ),
      ),
    [rows],
  );
  const gitDecorations = useMemo(
    () =>
      buildFileExplorerGitDecorations(
        gitSnapshot.entries,
        visibleDirectories,
        visibility.showDotfiles,
      ),
    [gitSnapshot.entries, visibility.showDotfiles, visibleDirectories],
  );
  const contextEntry = contextItemId ? entryByPath.get(contextItemId) : undefined;
  const liveSessionRef = useRef({
    copiedEntry,
    createName,
    createRequest,
    creating,
    expandedPaths,
    focusedPath,
    pendingRenameItem,
    renamingItem,
    renamingValue,
  });
  liveSessionRef.current = {
    copiedEntry,
    createName,
    createRequest,
    creating,
    expandedPaths,
    focusedPath,
    pendingRenameItem,
    renamingItem,
    renamingValue,
  };

  useLayoutEffect(() => {
    if (restoredSession?.scrollTop) rowPoolRef.current?.setScrollTop(restoredSession.scrollTop);
    return () => {
      const current = liveSessionRef.current;
      writeFileExplorerSessionState(workspaceId, {
        copiedEntry: current.copiedEntry,
        createName: current.creating ? '' : current.createName,
        createRequest: current.creating ? undefined : current.createRequest,
        directories: loadedDirectoriesRef.current,
        expandedPaths: new Set(current.expandedPaths),
        focusedPath: current.focusedPath,
        loader: directoryLoaderRef.current!,
        renamingItem: current.pendingRenameItem ? undefined : current.renamingItem,
        renamingValue: current.pendingRenameItem ? '' : current.renamingValue,
        scrollTop: rowPoolRef.current?.getScrollTop() ?? 0,
      });
    };
  }, [restoredSession, workspaceId]);

  useEffect(() => {
    if (!gitData) return undefined;
    gitData.refreshIfNeeded(true);
    const handleVisibilityChange = (): void => {
      if (document.visibilityState !== 'hidden') gitData.refreshIfNeeded(true);
    };
    document.addEventListener('visibilitychange', handleVisibilityChange);
    return () => document.removeEventListener('visibilitychange', handleVisibilityChange);
  }, [gitData]);

  useEffect(() => {
    if (focusedPath && !entryByPath.has(focusedPath)) setFocusedPath(undefined);
    if (renamingItem && !pendingRenameItem && !entryByPath.has(renamingItem))
      setRenamingItem(undefined);
  }, [entryByPath, focusedPath, pendingRenameItem, renamingItem]);

  /** Updates and persists one visibility preference for the active Workspace. */
  const updateVisibility = useCallback(
    (key: keyof FileExplorerVisibility, value: boolean) => {
      setVisibility((current) => {
        if (current[key] === value) return current;
        const next = { ...current, [key]: value };
        writeFileExplorerVisibility(workspaceId, next);
        return next;
      });
    },
    [workspaceId],
  );

  /** Focuses an inline editor after Context Menu focus restoration has completed. */
  const focusInlineInput = useCallback((input: HTMLInputElement | null) => {
    inlineInputNodeRef.current = input;
    if (inlineInputFocusFrameRef.current !== undefined) {
      cancelAnimationFrame(inlineInputFocusFrameRef.current);
      inlineInputFocusFrameRef.current = undefined;
    }
    if (!input) return;
    inlineInputFocusFrameRef.current = requestAnimationFrame(() => {
      if (input.isConnected) input.focus();
      inlineInputFocusFrameRef.current = undefined;
    });
  }, []);

  const clearInvalidRename = useCallback(() => setInvalidRenameItem(undefined), []);

  /** Defers file and language loading until the pointer rests on one file row. */
  const prefetchEntry = useCallback(
    (relativePath: string) => {
      if (prefetchTimerRef.current) window.clearTimeout(prefetchTimerRef.current);
      prefetchTimerRef.current = window.setTimeout(() => {
        void prefetchFileRead(workspaceId, relativePath).catch(() => undefined);
        if (editorKind(relativePath) === 'text')
          void ensureMonacoLanguage(detectLanguage(relativePath)).catch(() => undefined);
      }, 80);
    },
    [workspaceId],
  );

  const cancelPrefetch = useCallback(() => {
    if (prefetchTimerRef.current) window.clearTimeout(prefetchTimerRef.current);
  }, []);

  /** Resolves one shared menu target from the event path before the menu opens. */
  const captureContextItem = useCallback((event: ReactMouseEvent<HTMLDivElement>) => {
    const target =
      event.target instanceof Element
        ? event.target.closest<HTMLElement>('[data-file-entry-id]')
        : null;
    setContextItemId(target?.dataset.fileEntryId);
  }, []);

  useEffect(() => {
    if (createRowIndex >= 0) rowPoolRef.current?.scrollToIndex(createRowIndex);
  }, [createRowIndex]);

  useLayoutEffect(() => {
    if (!pendingRevealPath) return;
    const index = rows.findIndex(
      (row) => row.type === 'entry' && row.entry.relativePath === pendingRevealPath,
    );
    if (index < 0) return;
    setFocusedPath(pendingRevealPath);
    rowPoolRef.current?.scrollToIndex(index, { align: 'adaptive-center' });
    setPendingRevealPath(undefined);
  }, [pendingRevealPath, rows]);

  useEffect(() => {
    if (!renamingItem) setInvalidRenameItem(undefined);
  }, [renamingItem]);

  /** Coalesces cache publications so directory bursts trigger at most one tree projection per frame. */
  const publishTreeChange = useCallback(() => {
    if (treePublishFrameRef.current !== undefined) return;
    treePublishFrameRef.current = window.requestAnimationFrame(() => {
      treePublishFrameRef.current = undefined;
      setTreeVersion((version) => version + 1);
    });
  }, []);

  /** Loads one directory through the shared per-path revision boundary. */
  const loadDirectory = useCallback(
    (relativePath: string, force = false) =>
      directoryLoaderRef.current!.load(relativePath, {
        force,
        read: () => window.hearth.files.listDirectory(workspaceId, relativePath),
        getCached: () => loadedDirectoriesRef.current.get(relativePath),
        commit: (entries) => {
          loadedDirectoriesRef.current.set(relativePath, entries);
          publishTreeChange();
        },
      }),
    [publishTreeChange, workspaceId],
  );

  /** Invalidates one known directory without ever passing a file path to listDirectory. */
  const invalidateDirectory = useCallback(
    async (relativePath: string) => {
      try {
        await loadDirectory(relativePath, true);
      } catch {
        toast.error(t('fileExplorer.operationFailed'));
      }
    },
    [loadDirectory, t],
  );

  /** Verifies that every segment still exists in its loaded parent listing. */
  const isPresentDirectory = useCallback((relativePath: string): boolean => {
    let candidate = relativePath;
    while (candidate) {
      const parentPath = parentRelativePath(candidate);
      const entry = loadedDirectoriesRef.current
        .get(parentPath)
        ?.find(({ relativePath: entryPath }) => entryPath === candidate);
      if (entry?.kind !== 'directory') return false;
      candidate = parentPath;
    }
    return loadedDirectoriesRef.current.has('');
  }, []);

  /** Refreshes the root and directories that were expanded before reconciliation. */
  const refreshVisibleDirectories = useCallback(
    async (additionalPaths: readonly string[] = []) => {
      const refreshPaths = [...new Set([...expandedPaths, ...additionalPaths])].filter(
        (relativePath) =>
          relativePath &&
          (loadedDirectoriesRef.current.has(relativePath) ||
            directoryLoaderRef.current!.isLoading(relativePath)),
      );
      await invalidateDirectory('');
      const pathsByDepth = Map.groupBy(
        refreshPaths,
        (relativePath) => relativePath.split('/').length,
      );
      for (const depth of [...pathsByDepth.keys()].sort((left, right) => left - right)) {
        await runWithConcurrency(
          pathsByDepth.get(depth) ?? [],
          DIRECTORY_REFRESH_CONCURRENCY,
          async (relativePath) => {
            if (isPresentDirectory(relativePath)) await invalidateDirectory(relativePath);
          },
        );
      }
    },
    [expandedPaths, invalidateDirectory, isPresentDirectory],
  );

  /** Clears deleted directory data and expansion state from local tree caches. */
  const purgeDirectorySubtree = useCallback(
    (relativePath: string) => {
      const prefix = `${relativePath}/`;
      directoryLoaderRef.current!.invalidateSubtree(relativePath);
      for (const cachedPath of [...loadedDirectoriesRef.current.keys()]) {
        if (relativePath && cachedPath !== relativePath && !cachedPath.startsWith(prefix)) continue;
        loadedDirectoriesRef.current.delete(cachedPath);
      }
      setExpandedPaths((current) => collapseFileExplorerSubtree(current, relativePath));
      publishTreeChange();
    },
    [publishTreeChange],
  );

  /** Orders explicit refresh batches while per-directory revisions protect their cache writes. */
  const enqueueRefresh = useCallback(
    (refresh: () => Promise<void>) => {
      refreshQueueRef.current = refreshQueueRef.current.then(refresh, refresh).catch(() => {
        toast.error(t('fileExplorer.operationFailed'));
      });
    },
    [t],
  );

  /** Recursively expands one directory subtree without allowing stale reads to reopen it. */
  const expandAll = useCallback(
    (rootRelativePath: string): void => {
      const operation = expansionOperationRef.current + 1;
      expansionOperationRef.current = operation;
      enqueueRefresh(async () => {
        const shouldRecurseInto = createFileExplorerExpansionPolicy(rootRelativePath, visibility);
        const result = await loadFileExplorerSubtree({
          rootRelativePath,
          listDirectory: (relativePath) => loadDirectory(relativePath, true),
          shouldRecurseInto,
          isCancelled: () => expansionOperationRef.current !== operation,
          onBatch: (batch) => {
            setExpandedPaths((current) =>
              mergeFileExplorerExpansionPaths(current, batch, shouldRecurseInto),
            );
          },
        });
        if (result.failed && !result.cancelled) toast.error(t('fileExplorer.operationFailed'));
      });
    },
    [enqueueRefresh, loadDirectory, t, visibility],
  );

  /** Collapses one directory subtree and cancels any recursive expansion still in flight. */
  const collapseAll = useCallback((rootRelativePath: string): void => {
    expansionOperationRef.current += 1;
    revealOperationRef.current += 1;
    setPendingRevealPath(undefined);
    setExpandedPaths((current) => collapseFileExplorerSubtree(current, rootRelativePath));
    setFocusedPath(rootRelativePath || undefined);
  }, []);

  /** Runs one menu operation with consistent visible error feedback. */
  const runAction = useCallback(
    async (action: () => Promise<void>, successMessage?: string) => {
      try {
        await action();
        if (successMessage) toast.success(successMessage);
      } catch {
        toast.error(t('fileExplorer.operationFailed'));
      }
    },
    [t],
  );

  /** Commits one inline rename and reconciles cached paths after Runtime succeeds. */
  const handleRename = useCallback(
    (entry: DirectoryEntry, value: string) => {
      if (pendingRenameItem || pendingRenameRef.current) return;
      const name = value.trim();
      if (name === entry.name) {
        setRenamingItem(undefined);
        return;
      }
      if (!isValidEntryName(name)) {
        setInvalidRenameItem(entry.relativePath);
        toast.error(t('fileExplorer.invalidName'));
        return;
      }
      setInvalidRenameItem(undefined);
      pendingRenameRef.current = entry.relativePath;
      setPendingRenameItem(entry.relativePath);
      void (async () => {
        try {
          const outcome = await renameFileEntry(entry.relativePath, name);
          if (!outcome.ok) {
            setInvalidRenameItem(entry.relativePath);
            toast.error(
              t(
                outcome.reason === 'entry-exists'
                  ? 'fileExplorer.entryExists'
                  : 'fileExplorer.operationFailed',
              ),
            );
            focusInlineInput(inlineInputNodeRef.current);
            return;
          }
          const result = outcome.result;
          setRenamingItem(undefined);
          try {
            if (entry.kind === 'directory') purgeDirectorySubtree(result.previousRelativePath);
            setCopiedEntry((current) =>
              current && isFilePathWithin(current.relativePath, result.previousRelativePath)
                ? {
                    ...current,
                    relativePath: replaceFilePathPrefix(
                      current.relativePath,
                      result.previousRelativePath,
                      result.relativePath,
                    ),
                  }
                : current,
            );
            await invalidateDirectory(parentRelativePath(result.previousRelativePath));
            toast.success(t('fileExplorer.renamed'));
          } catch {
            toast.error(t('fileExplorer.operationFailed'));
          }
        } catch {
          setInvalidRenameItem(entry.relativePath);
          toast.error(t('fileExplorer.operationFailed'));
          focusInlineInput(inlineInputNodeRef.current);
        } finally {
          pendingRenameRef.current = undefined;
          setPendingRenameItem(undefined);
        }
      })();
    },
    [
      focusInlineInput,
      invalidateDirectory,
      pendingRenameItem,
      purgeDirectorySubtree,
      renameFileEntry,
      t,
    ],
  );

  useEffect(() => {
    if (initialLoadStartedRef.current) return;
    initialLoadStartedRef.current = true;
    // Root rendering must not depend on the optional active-file reveal. The reveal can
    // be cancelled or rejected while this component is remounted after a Sidebar switch.
    void invalidateDirectory('');
    return () => {
      initialLoadStartedRef.current = false;
      expansionOperationRef.current += 1;
      revealOperationRef.current += 1;
      directoryLoaderRef.current?.dispose();
      if (prefetchTimerRef.current) window.clearTimeout(prefetchTimerRef.current);
      if (treePublishFrameRef.current !== undefined)
        cancelAnimationFrame(treePublishFrameRef.current);
      if (inlineInputFocusFrameRef.current !== undefined)
        cancelAnimationFrame(inlineInputFocusFrameRef.current);
    };
  }, [invalidateDirectory]);

  useEffect(() => {
    if (!revealRelativePath) return undefined;
    const operation = revealOperationRef.current + 1;
    revealOperationRef.current = operation;
    void (async () => {
      const result = await loadFileExplorerRevealPath({
        relativePath: revealRelativePath,
        directories: loadedDirectoriesRef.current,
        listDirectory: (relativePath) => loadDirectory(relativePath),
        isEntryVisible: (entry) => isFileExplorerEntryVisible(entry, visibility),
        isCancelled: () => revealOperationRef.current !== operation,
      });
      if (result.cancelled || revealOperationRef.current !== operation) return;
      if (!result.found) return;
      const segments = revealRelativePath.replace(/\\/g, '/').split('/').filter(Boolean);
      setExpandedPaths((current) => {
        const next = new Set(current);
        let changed = false;
        for (let depth = 1; depth < segments.length; depth += 1) {
          const parentPath = segments.slice(0, depth).join('/');
          if (!next.has(parentPath)) changed = true;
          next.add(parentPath);
        }
        return changed ? next : current;
      });
      setPendingRevealPath(revealRelativePath);
    })();
    return () => {
      if (revealOperationRef.current === operation) revealOperationRef.current += 1;
    };
  }, [loadDirectory, revealRelativePath, visibility]);

  useEffect(() => {
    void loadExternalApplications();
  }, [loadExternalApplications]);

  useEffect(() => {
    const unsubscribe = window.hearth.files.onChanged((event) => {
      if (event.workspaceId !== workspaceId) return;
      enqueueRefresh(async () => {
        const action = reconcileFileExplorerChanges(event, loadedDirectoriesRef.current);
        const inFlightRefreshDirectories = new Set<string>();
        for (const change of event.changes) {
          const parentPath = parentRelativePath(change.relativePath);
          if (directoryLoaderRef.current!.isLoading(parentPath))
            inFlightRefreshDirectories.add(parentPath);
          if (
            change.change !== 'deleted' &&
            change.isDirectory === true &&
            directoryLoaderRef.current!.isLoading(change.relativePath)
          ) {
            inFlightRefreshDirectories.add(change.relativePath);
          }
        }
        for (const relativePath of action.purgeSubtrees) purgeDirectorySubtree(relativePath);
        if (action.fullRefresh) {
          await refreshVisibleDirectories(directoryLoaderRef.current!.loadingPaths());
          return;
        }
        const refreshDirectories = [
          ...new Set([...action.refreshDirectories, ...inFlightRefreshDirectories]),
        ];
        await runWithConcurrency(
          refreshDirectories,
          DIRECTORY_REFRESH_CONCURRENCY,
          invalidateDirectory,
        );
      });
    });
    return unsubscribe;
  }, [
    enqueueRefresh,
    invalidateDirectory,
    purgeDirectorySubtree,
    refreshVisibleDirectories,
    workspaceId,
  ]);

  /** Opens one inline creation row below its expanded destination directory. */
  const requestCreate = useCallback(
    (parentPath: string, kind: 'file' | 'directory') => {
      if (creating) return;
      setRenamingItem(undefined);
      if (parentPath) {
        setExpandedPaths((current) =>
          current.has(parentPath) ? current : new Set(current).add(parentPath),
        );
        if (!loadedDirectoriesRef.current.has(parentPath)) void invalidateDirectory(parentPath);
      }
      setInvalidRenameItem(undefined);
      setCreateName('');
      setCreateNameInvalid(false);
      setCreateRequest({ parentRelativePath: parentPath, kind });
    },
    [creating, invalidateDirectory],
  );

  /** Creates the requested entry exclusively and refreshes its loaded parent. */
  const submitCreate = useCallback(async () => {
    if (!createRequest || creating) return;
    const name = createName.trim();
    if (!isValidEntryName(name)) {
      setCreateNameInvalid(true);
      toast.error(t('fileExplorer.invalidName'));
      return;
    }
    setCreateNameInvalid(false);
    setCreating(true);
    try {
      const outcome = await window.hearth.files.createEntry(
        workspaceId,
        createRequest.parentRelativePath,
        name,
        createRequest.kind,
      );
      if (!outcome.ok) {
        setCreateNameInvalid(true);
        toast.error(
          t(
            outcome.reason === 'entry-exists'
              ? 'fileExplorer.entryExists'
              : 'fileExplorer.operationFailed',
          ),
        );
        focusInlineInput(inlineInputNodeRef.current);
        return;
      }
      const result = outcome.result;
      setCreateRequest(undefined);
      try {
        await invalidateDirectory(createRequest.parentRelativePath);
        if (result.kind === 'file')
          await openFile(
            result.relativePath,
            result.relativePath.split('/').at(-1) ?? result.relativePath,
          );
        toast.success(
          t(
            createRequest.kind === 'file'
              ? 'fileExplorer.fileCreated'
              : 'fileExplorer.folderCreated',
          ),
        );
      } catch {
        toast.error(t('fileExplorer.operationFailed'));
      }
    } catch {
      setCreateNameInvalid(true);
      toast.error(t('fileExplorer.operationFailed'));
      focusInlineInput(inlineInputNodeRef.current);
    } finally {
      setCreating(false);
    }
  }, [
    createName,
    createRequest,
    creating,
    focusInlineInput,
    invalidateDirectory,
    openFile,
    t,
    workspaceId,
  ]);

  /** Copies an entry to both the native file clipboard and the in-application paste source. */
  const copyEntry = useCallback(
    (entry: DirectoryEntry) =>
      runAction(async () => {
        await window.hearth.files.copyNativeEntry(workspaceId, entry.relativePath);
        setCopiedEntry({
          workspaceId,
          relativePath: entry.relativePath,
          kind: entry.kind as 'file' | 'directory',
        });
      }, t('fileExplorer.copied')),
    [runAction, t, workspaceId],
  );

  /** Copies portable path text and clears file-paste intent. */
  const copyText = useCallback(
    (text: string) =>
      runAction(async () => {
        await window.hearth.files.copyText(text);
        setCopiedEntry(undefined);
      }, t('fileExplorer.pathCopied')),
    [runAction, t],
  );

  /** Pastes the retained entry into one Workspace directory with Runtime-selected conflict naming. */
  const pasteEntry = useCallback(
    (destinationDirectoryRelativePath: string) => {
      if (!copiedEntry || copiedEntry.workspaceId !== workspaceId) return Promise.resolve();
      return runAction(async () => {
        await window.hearth.files.copyEntry(
          workspaceId,
          copiedEntry.relativePath,
          destinationDirectoryRelativePath,
        );
        await invalidateDirectory(destinationDirectoryRelativePath);
      }, t('fileExplorer.pasted'));
    },
    [copiedEntry, invalidateDirectory, runAction, t, workspaceId],
  );

  /** Opens one file or the Workspace root with a detected allowlisted application. */
  const openInExternalApplication = useCallback(
    async (relativePath: string, application: AvailableExternalApplication): Promise<void> => {
      try {
        await window.hearth.files.openWith(workspaceId, relativePath, application.id);
      } catch {
        toast.error(t('fileExplorer.openInFailed', { application: application.label }));
      }
    },
    [t, workspaceId],
  );

  /** Captures open and dirty descendant counts before presenting the Trash confirmation. */
  const requestTrash = useCallback((entry: DirectoryEntry) => {
    const state = useAppStore.getState();
    const affected =
      state.workspaceSession?.tabs.filter(
        (tab): tab is FileTab =>
          tab.kind === 'file' &&
          tab.status === 'ready' &&
          isFilePathWithin(tab.relativePath, entry.relativePath),
      ) ?? [];
    const dirtyFiles = affected.filter((tab) => {
      const workingCopy = state.fileWorkingCopies[tab.id];
      return workingCopy
        ? workingCopy.content !== workingCopy.savedContent
        : tab.dirtyDraftContent !== undefined;
    }).length;
    setTrashRequest({ entry, openFiles: affected.length, dirtyFiles });
  }, []);

  /** Moves the confirmed entry to Trash and reconciles tree and clipboard state. */
  const confirmTrash = useCallback(async () => {
    if (!trashRequest) return;
    setTrashing(true);
    await runAction(async () => {
      await trashFileEntry(trashRequest.entry.relativePath);
      if (trashRequest.entry.kind === 'directory')
        purgeDirectorySubtree(trashRequest.entry.relativePath);
      setCopiedEntry((current) =>
        current && isFilePathWithin(current.relativePath, trashRequest.entry.relativePath)
          ? undefined
          : current,
      );
      setTrashRequest(undefined);
      await invalidateDirectory(parentRelativePath(trashRequest.entry.relativePath));
    }, t('fileExplorer.movedToTrash'));
    setTrashing(false);
  }, [invalidateDirectory, purgeDirectorySubtree, runAction, t, trashFileEntry, trashRequest]);

  /** Starts native inline renaming for one mutable entry. */
  const startRename = useCallback((entry: DirectoryEntry): void => {
    if (entry.kind === 'symlink') return;
    setCreateRequest(undefined);
    setInvalidRenameItem(undefined);
    setFocusedPath(entry.relativePath);
    setRenamingValue(entry.name);
    setRenamingItem(entry.relativePath);
  }, []);

  /** Expands or collapses one directory and gives manual collapse priority over Expand All. */
  const toggleDirectory = useCallback(
    (entry: DirectoryEntry): void => {
      if (entry.kind !== 'directory') return;
      const expanding = !expandedPaths.has(entry.relativePath);
      if (!expanding) {
        expansionOperationRef.current += 1;
        revealOperationRef.current += 1;
        setPendingRevealPath(undefined);
      }
      setExpandedPaths((current) => {
        const next = new Set(current);
        if (next.has(entry.relativePath)) next.delete(entry.relativePath);
        else next.add(entry.relativePath);
        return next;
      });
      if (expanding && !loadedDirectoriesRef.current.has(entry.relativePath)) {
        void invalidateDirectory(entry.relativePath);
      }
    },
    [expandedPaths, invalidateDirectory],
  );

  /** Focuses a projected entry and keeps it inside the viewport. */
  const focusRowAtIndex = useCallback(
    (index: number): void => {
      const row = rows[index];
      if (!row || row.type !== 'entry') return;
      setFocusedPath(row.entry.relativePath);
      rowPoolRef.current?.scrollToIndex(index);
    },
    [rows],
  );

  /** Resolves the entry represented by a delegated row event. */
  const entryFromEventTarget = useCallback(
    (target: EventTarget | null): DirectoryEntry | undefined => {
      if (!(target instanceof Element)) return undefined;
      const row = target.closest<HTMLElement>('[data-file-entry-id]');
      return row ? entryByPath.get(row.dataset.fileEntryId ?? '') : undefined;
    },
    [entryByPath],
  );

  /** Delegates pointer focus so recycled row buttons never own browser focus. */
  const handleTreePointerDown = useCallback(
    (event: ReactPointerEvent<HTMLDivElement>): void => {
      if (event.target instanceof Element && event.target.closest('input')) return;
      const entry = entryFromEventTarget(event.target);
      if (!entry) return;
      event.preventDefault();
      event.currentTarget.focus({ preventScroll: true });
      setFocusedPath(entry.relativePath);
    },
    [entryFromEventTarget],
  );

  /** Delegates row activation without installing handlers on every pooled host. */
  const handleTreeClick = useCallback(
    (event: ReactMouseEvent<HTMLDivElement>): void => {
      if (event.target instanceof Element && event.target.closest('input')) return;
      const entry = entryFromEventTarget(event.target);
      if (!entry) return;
      setFocusedPath(entry.relativePath);
      if (entry.kind === 'directory') toggleDirectory(entry);
      else void openFile(entry.relativePath, entry.name);
    },
    [entryFromEventTarget, openFile, toggleDirectory],
  );

  /** Delegates hover prefetch while ignoring pointer movement inside one row. */
  const handleTreePointerOver = useCallback(
    (event: ReactPointerEvent<HTMLDivElement>): void => {
      if (event.currentTarget.dataset.scrolling === 'true') return;
      const entry = entryFromEventTarget(event.target);
      if (!entry || entry.kind !== 'file') return;
      const relatedEntry = entryFromEventTarget(event.relatedTarget);
      if (relatedEntry?.relativePath === entry.relativePath) return;
      prefetchEntry(entry.relativePath);
    },
    [entryFromEventTarget, prefetchEntry],
  );

  const handleTreePointerOut = useCallback(
    (event: ReactPointerEvent<HTMLDivElement>): void => {
      const entry = entryFromEventTarget(event.target);
      if (!entry) return;
      const relatedEntry = entryFromEventTarget(event.relatedTarget);
      if (relatedEntry?.relativePath === entry.relativePath) return;
      cancelPrefetch();
    },
    [cancelPrefetch, entryFromEventTarget],
  );

  /** Implements tree navigation while focus remains on the stable scroll container. */
  const handleTreeKeyDown = useCallback(
    (event: ReactKeyboardEvent<HTMLDivElement>): void => {
      if (event.target instanceof HTMLInputElement) return;
      if (!rows.some((row) => row.type === 'entry')) return;
      let index = focusedPath
        ? rows.findIndex((row) => row.type === 'entry' && row.entry.relativePath === focusedPath)
        : rows.findIndex((row) => row.type === 'entry');
      if (index < 0) index = rows.findIndex((row) => row.type === 'entry');
      const row = rows[index];
      if (!row || row.type !== 'entry') return;

      let handled = true;
      switch (event.key) {
        case 'ArrowDown': {
          let next = index + 1;
          while (rows[next]?.type === 'create') next += 1;
          focusRowAtIndex(Math.min(next, rows.length - 1));
          break;
        }
        case 'ArrowUp': {
          let previous = index - 1;
          while (rows[previous]?.type === 'create') previous -= 1;
          focusRowAtIndex(Math.max(previous, 0));
          break;
        }
        case 'Home':
          focusRowAtIndex(rows.findIndex((candidate) => candidate.type === 'entry'));
          break;
        case 'End': {
          let last = rows.length - 1;
          while (rows[last]?.type === 'create') last -= 1;
          focusRowAtIndex(last);
          break;
        }
        case 'ArrowRight':
          if (row.entry.kind === 'directory' && !expandedPaths.has(row.entry.relativePath))
            toggleDirectory(row.entry);
          else if (row.entry.kind === 'directory' && rows[index + 1]?.level === row.level + 1)
            focusRowAtIndex(index + 1);
          break;
        case 'ArrowLeft':
          if (row.entry.kind === 'directory' && expandedPaths.has(row.entry.relativePath))
            toggleDirectory(row.entry);
          else {
            const parentPath = findVisibleParentPath(rows, index);
            if (parentPath)
              focusRowAtIndex(
                rows.findIndex(
                  (candidate) =>
                    candidate.type === 'entry' && candidate.entry.relativePath === parentPath,
                ),
              );
          }
          break;
        case 'Enter':
          if (row.entry.kind === 'directory') toggleDirectory(row.entry);
          else void openFile(row.entry.relativePath, row.entry.name);
          break;
        case 'F2':
          startRename(row.entry);
          break;
        case 'ContextMenu':
        case 'F10': {
          if (event.key === 'F10' && !event.shiftKey) {
            handled = false;
            break;
          }
          const target = document.getElementById(fileExplorerRowDomId(row.entry.relativePath));
          const rect = target?.getBoundingClientRect();
          target?.dispatchEvent(
            new MouseEvent('contextmenu', {
              bubbles: true,
              cancelable: true,
              clientX: rect ? rect.left + Math.min(24, rect.width / 2) : 0,
              clientY: rect ? rect.top + rect.height / 2 : 0,
            }),
          );
          break;
        }
        default:
          handled = false;
      }
      if (handled) event.preventDefault();
    },
    [expandedPaths, focusRowAtIndex, focusedPath, openFile, rows, startRename, toggleDirectory],
  );

  const revealLabel =
    platform === 'darwin'
      ? t('fileExplorer.revealFinder')
      : platform === 'win32'
        ? t('fileExplorer.revealFileExplorer')
        : t('fileExplorer.openContainingFolder');
  const renameLabel = t('fileExplorer.rename');
  const canPaste = copiedEntry?.workspaceId === workspaceId;
  const renameRowIndex = useMemo(
    () =>
      renamingItem
        ? rows.findIndex((row) => row.type === 'entry' && row.entry.relativePath === renamingItem)
        : -1,
    [renamingItem, rows],
  );
  const interactiveRowIndex = createRowIndex >= 0 ? createRowIndex : renameRowIndex;
  const interactiveRow = interactiveRowIndex >= 0 ? rows[interactiveRowIndex] : undefined;
  const interactiveRowKey = interactiveRow?.key;
  const rowAdapter = useFileExplorerRowAdapter({
    contextItemId,
    contextMenuOpen,
    expandedPaths,
    focusedPath,
    gitDecorations,
    indent: TREE_LEVEL_INDENT,
    interactiveRowKey,
    renamingItem,
    theme: resolvedTheme,
  });

  const rootOpenInState = resolveFileExplorerOpenInState(
    undefined,
    availableExternalApplications,
    defaultExternalApplicationId,
    externalApplicationsLoading || Boolean(externalApplicationsError),
  );

  /** Opens the toolbar Context Menu at the lower edge of its icon button. */
  const toggleToolbarMenu = useCallback(
    (event: ReactMouseEvent<HTMLButtonElement>): void => {
      if (toolbarMenuOpen) {
        setToolbarMenuOpen(false);
        return;
      }
      const rect = event.currentTarget.getBoundingClientRect();
      event.currentTarget.dispatchEvent(
        new MouseEvent('contextmenu', {
          bubbles: true,
          cancelable: true,
          clientX: rect.right - 4,
          clientY: rect.bottom + 4,
        }),
      );
    },
    [toolbarMenuOpen],
  );

  /** Keeps the only editable row mounted independently from recycled display rows. */
  const interactiveRowOverlay = interactiveRow ? (
    <div
      key={interactiveRow.key}
      className="absolute left-0 z-20 h-8 w-max min-w-full"
      style={{ transform: `translateY(${interactiveRowIndex * TREE_ROW_HEIGHT}px)` }}
    >
      {interactiveRow.type === 'create' ? (
        (() => {
          const isDirectory = interactiveRow.request.kind === 'directory';
          return (
            <div
              role="treeitem"
              aria-level={interactiveRow.level + 1}
              className="h-full w-max min-w-full select-none"
              style={{ paddingInlineStart: interactiveRow.level * TREE_LEVEL_INDENT }}
            >
              <div
                className={cn(
                  'flex h-8 w-max min-w-full items-center gap-1 whitespace-nowrap rounded-md bg-background px-2 py-1 text-sm',
                  !isDirectory && 'ps-7',
                )}
              >
                {isDirectory ? <span aria-hidden="true" className="size-4 shrink-0" /> : null}
                <HugeiconsIcon
                  icon={isDirectory ? Folder01Icon : File01Icon}
                  className="size-4 shrink-0 text-muted-foreground"
                  strokeWidth={1.6}
                />
                <Input
                  ref={focusInlineInput}
                  value={createName}
                  readOnly={creating}
                  aria-busy={creating}
                  aria-invalid={createNameInvalid}
                  className="h-6 min-w-32 flex-1 px-1 py-0 text-sm"
                  aria-label={t(isDirectory ? 'fileExplorer.newFolder' : 'fileExplorer.newFile')}
                  onChange={(event) => {
                    setCreateName(event.target.value);
                    setCreateNameInvalid(false);
                  }}
                  onBlur={() => {
                    if (!creating) setCreateRequest(undefined);
                  }}
                  onClick={(event) => event.stopPropagation()}
                  onPointerDown={(event) => event.stopPropagation()}
                  onContextMenu={(event) => event.stopPropagation()}
                  onKeyDown={(event) => {
                    if (event.key === 'Enter') {
                      event.preventDefault();
                      event.stopPropagation();
                      void submitCreate();
                    } else if (event.key === 'Escape') {
                      event.preventDefault();
                      event.stopPropagation();
                      if (!creating) setCreateRequest(undefined);
                    }
                  }}
                />
              </div>
            </div>
          );
        })()
      ) : (
        <FileExplorerEntryRow
          entry={interactiveRow.entry}
          level={interactiveRow.level}
          expanded={expandedPaths.has(interactiveRow.entry.relativePath)}
          focused={focusedPath === interactiveRow.entry.relativePath}
          gitDecoration={gitDecorations.get(interactiveRow.entry.relativePath)}
          renaming
          renameValue={renamingValue}
          pendingRename={pendingRenameItem === interactiveRow.entry.relativePath}
          invalidRename={invalidRenameItem === interactiveRow.entry.relativePath}
          contextMenuActive={contextMenuOpen && contextItemId === interactiveRow.entry.relativePath}
          renameLabel={renameLabel}
          onFocusInput={focusInlineInput}
          onCommitRename={handleRename}
          onCancelRename={() => setRenamingItem(undefined)}
          onClearInvalidRename={clearInvalidRename}
          onRenameValueChange={setRenamingValue}
        />
      )}
    </div>
  ) : null;

  /** Renders the shared default and alternate external-application actions. */
  const renderOpenInActions = (openInState: FileExplorerOpenInState) => (
    <ContextMenuGroup>
      <ContextMenuItem
        onSelect={() => {
          void openInExternalApplication(openInState.relativePath, openInState.defaultApplication);
        }}
      >
        <ExternalApplicationIcon application={openInState.defaultApplication} />
        {t('fileExplorer.openInApplication', { application: openInState.defaultApplication.label })}
      </ContextMenuItem>
      <ContextMenuSub>
        <ContextMenuSubTrigger>
          <HugeiconsIcon icon={FolderOpenIcon} strokeWidth={1.75} />
          {t('fileExplorer.openIn')}
        </ContextMenuSubTrigger>
        <ContextMenuPortal>
          <ContextMenuSubContent className="w-56">
            <ContextMenuGroup>
              {openInState.applications.map((application) => (
                <ContextMenuItem
                  key={application.id}
                  onSelect={() => {
                    void openInExternalApplication(openInState.relativePath, application);
                  }}
                >
                  <ExternalApplicationIcon application={application} />
                  {application.label}
                </ContextMenuItem>
              ))}
            </ContextMenuGroup>
          </ContextMenuSubContent>
        </ContextMenuPortal>
      </ContextMenuSub>
    </ContextMenuGroup>
  );

  /** Builds the shared root or entry menu while retaining type-specific action availability. */
  const renderMenu = (entry?: DirectoryEntry) => {
    const isRoot = !entry;
    const isDirectory = isRoot || entry.kind === 'directory';
    const isMutable = !!entry && entry.kind !== 'symlink';
    const relativePath = entry?.relativePath ?? '';
    const openInState = resolveFileExplorerOpenInState(
      entry,
      availableExternalApplications,
      defaultExternalApplicationId,
      externalApplicationsLoading || Boolean(externalApplicationsError),
    );
    return (
      <ContextMenuContent
        className="w-56"
        onCloseAutoFocus={(event) => {
          if (trashRequest || renamingItem || createRequest) event.preventDefault();
        }}
      >
        {openInState ? (
          <>
            {renderOpenInActions(openInState)}
            <ContextMenuSeparator />
          </>
        ) : null}
        {isDirectory ? (
          <>
            <ContextMenuGroup>
              <ContextMenuItem onSelect={() => requestCreate(relativePath, 'file')}>
                <HugeiconsIcon icon={FileAddIcon} strokeWidth={1.75} />
                {t('fileExplorer.newFile')}
              </ContextMenuItem>
              <ContextMenuItem onSelect={() => requestCreate(relativePath, 'directory')}>
                <HugeiconsIcon icon={FolderAddIcon} strokeWidth={1.75} />
                {t('fileExplorer.newFolder')}
              </ContextMenuItem>
            </ContextMenuGroup>
            <ContextMenuSeparator />
            <ContextMenuGroup>
              <ContextMenuItem onSelect={() => expandAll(relativePath)}>
                <HugeiconsIcon icon={UnfoldMoreIcon} strokeWidth={1.75} />
                {t('fileExplorer.expandAll')}
              </ContextMenuItem>
              <ContextMenuItem onSelect={() => collapseAll(relativePath)}>
                <HugeiconsIcon icon={UnfoldLessIcon} strokeWidth={1.75} />
                {t('fileExplorer.collapseAll')}
              </ContextMenuItem>
            </ContextMenuGroup>
            <ContextMenuSeparator />
          </>
        ) : null}
        {isMutable ? (
          <ContextMenuGroup>
            <ContextMenuItem
              onSelect={() => {
                void copyEntry(entry);
              }}
            >
              <HugeiconsIcon icon={CopyIcon} strokeWidth={1.75} />
              {t('fileExplorer.copy')}
            </ContextMenuItem>
            {entry.kind === 'directory' ? (
              <ContextMenuItem
                disabled={!canPaste}
                onSelect={() => {
                  void pasteEntry(entry.relativePath);
                }}
              >
                <HugeiconsIcon icon={ClipboardPasteIcon} strokeWidth={1.75} />
                {t('fileExplorer.paste')}
              </ContextMenuItem>
            ) : null}
          </ContextMenuGroup>
        ) : isRoot ? (
          <ContextMenuGroup>
            <ContextMenuItem
              disabled={!canPaste}
              onSelect={() => {
                void pasteEntry('');
              }}
            >
              <HugeiconsIcon icon={ClipboardPasteIcon} strokeWidth={1.75} />
              {t('fileExplorer.paste')}
            </ContextMenuItem>
          </ContextMenuGroup>
        ) : null}
        {isMutable || isRoot ? <ContextMenuSeparator /> : null}
        <ContextMenuGroup>
          {!isRoot ? (
            <ContextMenuItem
              onSelect={() => {
                void copyText(relativePath);
              }}
            >
              <HugeiconsIcon icon={CopyLinkIcon} strokeWidth={1.75} />
              {t('fileExplorer.copyPath')}
            </ContextMenuItem>
          ) : null}
          <ContextMenuItem
            onSelect={() => {
              void copyText(absoluteFilePath(workspacePath, relativePath));
            }}
          >
            <HugeiconsIcon icon={LinkSquare01Icon} strokeWidth={1.75} />
            {t('fileExplorer.copyAbsolutePath')}
          </ContextMenuItem>
          <ContextMenuItem
            onSelect={() => {
              void runAction(async () => {
                await window.hearth.files.revealEntry(workspaceId, relativePath);
              });
            }}
          >
            <HugeiconsIcon icon={FolderViewIcon} strokeWidth={1.75} />
            {revealLabel}
          </ContextMenuItem>
        </ContextMenuGroup>
        {isMutable || isRoot ? <ContextMenuSeparator /> : null}
        <ContextMenuGroup>
          {isMutable ? (
            <ContextMenuItem
              onSelect={() => {
                if (entry) startRename(entry);
              }}
            >
              <HugeiconsIcon icon={PencilEdit01Icon} strokeWidth={1.75} />
              {t('fileExplorer.rename')}
            </ContextMenuItem>
          ) : null}
          {isRoot ? (
            <ContextMenuItem onSelect={() => enqueueRefresh(refreshVisibleDirectories)}>
              <HugeiconsIcon icon={Refresh01Icon} strokeWidth={1.75} className="size-3.5" />
              {t('fileExplorer.refresh')}
            </ContextMenuItem>
          ) : null}
          {isMutable ? (
            <ContextMenuItem variant="destructive" onSelect={() => requestTrash(entry)}>
              <HugeiconsIcon icon={Delete01Icon} strokeWidth={1.75} />
              {t('fileExplorer.moveToTrash')}
            </ContextMenuItem>
          ) : null}
        </ContextMenuGroup>
      </ContextMenuContent>
    );
  };

  return (
    <section className="flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
      <div className="flex h-9 shrink-0 items-center border-b px-2">
        <span className="min-w-0 flex-1 truncate text-xs font-medium" title={rootName}>
          {rootName}
        </span>
        <div className="flex shrink-0 items-center">
          <Tooltip>
            <TooltipTrigger asChild>
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label={t('fileExplorer.newFile')}
                onClick={() => requestCreate('', 'file')}
              >
                <HugeiconsIcon
                  icon={FileAddIcon}
                  data-icon="inline-start"
                  strokeWidth={1.75}
                  aria-hidden="true"
                />
              </Button>
            </TooltipTrigger>
            <TooltipContent className="pointer-events-none" side="bottom" sideOffset={6}>
              {t('fileExplorer.newFile')}
            </TooltipContent>
          </Tooltip>
          <Tooltip>
            <TooltipTrigger asChild>
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label={t('fileExplorer.newFolder')}
                onClick={() => requestCreate('', 'directory')}
              >
                <HugeiconsIcon
                  icon={FolderAddIcon}
                  data-icon="inline-start"
                  strokeWidth={1.75}
                  aria-hidden="true"
                />
              </Button>
            </TooltipTrigger>
            <TooltipContent className="pointer-events-none" side="bottom" sideOffset={6}>
              {t('fileExplorer.newFolder')}
            </TooltipContent>
          </Tooltip>
          <Tooltip>
            <TooltipTrigger asChild>
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label={t('fileExplorer.collapseAll')}
                onClick={() => collapseAll('')}
              >
                <HugeiconsIcon
                  icon={UnfoldLessIcon}
                  data-icon="inline-start"
                  strokeWidth={1.75}
                  aria-hidden="true"
                />
              </Button>
            </TooltipTrigger>
            <TooltipContent className="pointer-events-none" side="bottom" sideOffset={6}>
              {t('fileExplorer.collapseAll')}
            </TooltipContent>
          </Tooltip>
          <ContextMenu open={toolbarMenuOpen} onOpenChange={setToolbarMenuOpen}>
            <ContextMenuTrigger asChild>
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                aria-label={t('fileExplorer.moreActions')}
                title={t('fileExplorer.moreActions')}
                aria-haspopup="menu"
                aria-expanded={toolbarMenuOpen}
                onClick={toggleToolbarMenu}
              >
                <HugeiconsIcon
                  icon={MoreHorizontalIcon}
                  data-icon="inline-start"
                  strokeWidth={1.75}
                  aria-hidden="true"
                />
              </Button>
            </ContextMenuTrigger>
            <ContextMenuContent className="w-64">
              <ContextMenuGroup>
                <ContextMenuCheckboxItem
                  checked={visibility.showDotfiles}
                  onCheckedChange={(checked) => updateVisibility('showDotfiles', checked === true)}
                >
                  {t('fileExplorer.showDotfiles')}
                </ContextMenuCheckboxItem>
                <ContextMenuCheckboxItem
                  checked={visibility.showIgnoredFiles}
                  onCheckedChange={(checked) =>
                    updateVisibility('showIgnoredFiles', checked === true)
                  }
                >
                  {t('fileExplorer.showGitIgnoredFiles')}
                </ContextMenuCheckboxItem>
              </ContextMenuGroup>
              {rootOpenInState ? (
                <>
                  <ContextMenuSeparator />
                  {renderOpenInActions(rootOpenInState)}
                </>
              ) : null}
              <ContextMenuSeparator />
              <ContextMenuGroup>
                <ContextMenuItem onSelect={() => enqueueRefresh(refreshVisibleDirectories)}>
                  <HugeiconsIcon icon={Refresh01Icon} strokeWidth={1.75} className="size-3.5" />
                  {t('fileExplorer.refresh')}
                </ContextMenuItem>
              </ContextMenuGroup>
            </ContextMenuContent>
          </ContextMenu>
        </div>
      </div>
      <ContextMenu
        onOpenChange={(open) => {
          setContextMenuOpen(open);
        }}
      >
        <ContextMenuTrigger asChild>
          <VirtualTreeViewport
            viewportRef={rowPoolRef}
            adapter={rowAdapter}
            rows={rows}
            rowHeight={TREE_ROW_HEIGHT}
            overscan={TREE_OVERSCAN}
            lookAhead={TREE_LOOK_AHEAD}
            role="tree"
            tabIndex={0}
            aria-activedescendant={focusedPath ? fileExplorerRowDomId(focusedPath) : undefined}
            className="min-h-0 min-w-0 flex-1 overflow-hidden p-1 outline-none data-[scrolling=true]:[&_[data-slot=tree-item-label]]:transition-none"
            onContextMenuCapture={captureContextItem}
            onPointerDown={handleTreePointerDown}
            onPointerOver={handleTreePointerOver}
            onPointerOut={handleTreePointerOut}
            onClick={handleTreeClick}
            onKeyDown={handleTreeKeyDown}
          >
            {interactiveRowOverlay}
          </VirtualTreeViewport>
        </ContextMenuTrigger>
        {renderMenu(contextEntry)}
      </ContextMenu>

      <AlertDialog
        open={!!trashRequest}
        onOpenChange={(open) => {
          if (!open && !trashing) setTrashRequest(undefined);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('fileExplorer.trashTitle', { name: trashRequest?.entry.name })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {trashRequest?.dirtyFiles
                ? t('fileExplorer.trashDirtyDescription', {
                    dirty: trashRequest.dirtyFiles,
                    open: trashRequest.openFiles,
                  })
                : trashRequest?.openFiles
                  ? t('fileExplorer.trashOpenDescription', { count: trashRequest.openFiles })
                  : t('fileExplorer.trashDescription')}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={trashing}>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={trashing}
              onClick={(event) => {
                event.preventDefault();
                void confirmTrash();
              }}
            >
              {t('fileExplorer.moveToTrash')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </section>
  );
}
