import { remoteNotification } from './source-control-remote-notifications';
import type { GitRemoteNotificationResult, GitRemoteSummary } from '@hearth/contracts';
import { SourceControlTooltip } from './source-control-tooltip';
import { remapGitRemotePreferences } from '@hearth/core';
import { SourceControlRemoteDialog, type RemoteDialogState } from './source-control-remote-dialog';
import { userErrorMessage } from '../../user-error-message';
import {
  Add01Icon,
  ArrowDown01Icon,
  ArrowDown02Icon,
  ArrowLeftRightIcon,
  ArrowUp02Icon,
  ArrowUpDoubleIcon,
  CloudDownloadIcon,
  CloudIcon,
  CloudSyncIcon,
  CloudUploadIcon,
  Delete02Icon,
  Download04Icon,
  FolderLockIcon,
  FolderTreeIcon,
  GitBranchIcon,
  GitBranchPlusIcon,
  GitCommitHorizontalIcon,
  GitCompareArrowsIcon,
  GitMergeIcon,
  GitPullRequestCreateArrowIcon,
  GitPullRequestCreateIcon,
  ListIcon,
  MoreHorizontalIcon,
  PencilEdit01Icon,
  Refresh01Icon,
  SignatureIcon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import type {
  GitBranch,
  GitBranchActionInput,
  GitDiffSource,
  GitFileArea,
  GitFileChange,
  GitFileStatus,
  GitHistoryAuthor,
  GitHistoryFilter,
  GitHistoryItem,
  GitHistoryScope,
  GitRemote,
  GitStatusResult,
  GitRemoteActionInput,
  ProjectId,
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
import { ButtonGroup } from '@hearth/ui/components/button-group';
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@hearth/ui/components/collapsible';
import {
  ContextMenu,
  ContextMenuCheckboxItem,
  ContextMenuContent,
  ContextMenuGroup,
  ContextMenuItem,
  ContextMenuRadioGroup,
  ContextMenuRadioItem,
  ContextMenuSeparator,
  ContextMenuTrigger,
} from '@hearth/ui/components/context-menu';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@hearth/ui/components/dialog';
import {
  DropdownMenu,
  DropdownMenuTrigger,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
} from '@hearth/ui/components/dropdown-menu';
import { Input } from '@hearth/ui/components/input';
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from '@hearth/ui/components/empty';
import { Field, FieldGroup, FieldLabel } from '@hearth/ui/components/field';
import { Skeleton } from '@hearth/ui/components/skeleton';
import { toast } from '@hearth/ui/components/toast';
import { Spinner } from '@hearth/ui/components/spinner';
import { Textarea } from '@hearth/ui/components/textarea';
import { Toggle } from '@hearth/ui/components/toggle';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { cn } from '@hearth/ui/lib/utils';
import { useVirtualizer } from '@tanstack/react-virtual';
import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type CSSProperties,
  type KeyboardEvent as ReactKeyboardEvent,
  type MouseEvent as ReactMouseEvent,
  type PointerEvent as ReactPointerEvent,
  type RefObject,
  type ReactNode,
} from 'react';
import { useTranslation } from 'react-i18next';

import { VirtualTreeViewport } from '../../components/virtual-tree/virtual-tree';
import { hasOperationalCommitMessageModel, useAppStore } from '../../store/app-store';
import { formatSourceControlNumber } from './source-control-number-format';
import { CloudPublishIcon, GitFastForwardIcon, GitRebaseIcon } from './source-control-icons';
import {
  getSourceControlData,
  resolveComparisonTarget,
  type SourceControlRefreshKind,
} from './source-control-data';
import { getGitHubCommitUrl } from './source-control-history-actions';
import { projectHistoryFileRows } from './source-control-history-file-tree';
import {
  buildHistoryDateFilter,
  type HistoryDatePreset,
  SourceControlHistoryFilter,
} from './source-control-history-filter';
import {
  EMPTY_HISTORY_GRAPH_STATE,
  projectHistoryGraphPage,
  type HistoryGraphLane,
} from './source-control-history-graph';
import { CommitHistoryRow, type CommitHistoryDisplayRow } from './source-control-history-row';
import { SourceControlHistoryScope, type HistoryRefFilter } from './source-control-history-scope';
import { SourceControlComparisonRefs } from './source-control-comparison-refs';
import { getSourceControlActionPolicy } from './source-control-action-policy';
import { changeSourceControlPaths, commitSourceControlChanges } from './source-control-actions';
import { SourceControlCommitMessageInput } from './source-control-commit-message-input';
import {
  getSourceControlOperationBusy,
  runSourceControlOperation,
  subscribeSourceControlOperation,
} from './source-control-operation-state';
import { useSourceControlRowAdapter } from './source-control-row-adapter';
import { createSourceControlSelection } from './source-control-selection';
import {
  resizePreviousSourceControlSectionFromKey,
  resizePreviousSourceControlSectionFromPointer,
  resizeSourceControlSectionPairFromKey,
  resizeSourceControlSectionPairFromPointer,
  SOURCE_CONTROL_SECTION_MIN_HEIGHTS,
  type ResizableSourceControlSectionId,
  type SourceControlSectionId,
  type SourceControlSectionPair,
} from './source-control-section-layout';
import {
  projectSourceControlRows,
  reconcileSourceControlDisclosure,
} from './source-control-tree-model';
import {
  getClosingChangeRowOffsets,
  isClosingChangeViewportCovered,
} from './source-control-change-motion';
import {
  cancelSourceControlCommitMessage,
  consumeSourceControlComposerError,
  generateSourceControlCommitMessage,
  getSourceControlComposerState,
  setSourceControlCommitMessage,
  subscribeSourceControlComposer,
} from './source-control-session-state';
import {
  readSourceControlViewState,
  writeSourceControlViewState,
} from './source-control-view-state';
import { EASE_STANDARD_CSS, MOTION_MS } from '@hearth/ui/lib/ease';

export { resolveComparisonTarget } from './source-control-data';

const ROW_HEIGHT = 30;
const CHANGE_ROW_HEIGHT = 32;
const CHANGE_TREE_OVERSCAN = 20;
const CHANGE_TREE_LOOK_AHEAD = 520;
const CHANGE_AREA_DURATION_MS = MOTION_MS.slow;
const SECTION_EXPAND_DURATION_MS = MOTION_MS.slow;
const WORKTREE_HISTORY_SCOPE = 'worktree';
const SECTION_COLLAPSE_DURATION_MS = MOTION_MS.base;
const HISTORY_SEARCH_DEBOUNCE_MS = 250;
const SOURCE_CONTROL_EVENT_DEBOUNCE_MS = 200;
const SOURCE_CONTROL_EVENT_MAX_WAIT_MS = 1_000;
const SOURCE_CONTROL_ACTIVATION_MAX_AGE_MS = 30_000;
const SOURCE_CONTROL_TARGET_MAX_AGE_MS = 30_000;
const MUTATION_REFRESH_SUPPRESSION_TIMEOUT_MS = 5_000;
const VIRTUAL_ROWS_END_REACHED_THRESHOLD = 5;
// The placeholder is never treated as validated data or displayed as an empty repository.
const EMPTY_STATUS: GitStatusResult = {
  branch: null,
  head: null,
  upstream: null,
  ahead: 0,
  behind: 0,
  operation: 'none',
  entries: [],
};
const EMPTY_BRANCHES: GitBranch[] = [];
const EMPTY_REMOTES: GitRemote[] = [];

const HISTORY_LOAD_MORE_ROW = { key: 'history:load-more', kind: 'load-more' } as const;
const CHANGE_AREA_ORDER: readonly GitFileArea[] = [
  'conflict',
  'committed',
  'staged',
  'unstaged',
  'untracked',
];
const SECTION_IDS = ['changes', 'commits', 'branches', 'remotes'] as const;
type SectionId = SourceControlSectionId;
type SectionHeightMap = Partial<Record<SectionId, number>>;
type HistoryVirtualRow = CommitHistoryDisplayRow | typeof HISTORY_LOAD_MORE_ROW;

interface SourceControlPanelProps {
  workspaceId: WorkspaceId;
  projectId: ProjectId;
  active: boolean;
}

interface BranchDialogState {
  kind: 'create' | 'rename';
  branch: GitBranch;
}

interface DestructiveRequest {
  kind: 'discard' | 'delete-branch';
  label: string;
  area?: GitFileArea;
  paths?: readonly string[];
  branch?: GitBranch;
}

/** Returns whether the rendered range has entered the fixed prefetch window near the list end. */
export function isVirtualRowsNearEnd(
  itemCount: number,
  lastVirtualIndex: number | undefined,
): boolean {
  return (
    itemCount > 0 &&
    lastVirtualIndex !== undefined &&
    lastVirtualIndex >= itemCount - VIRTUAL_ROWS_END_REACHED_THRESHOLD
  );
}

/** Prevents an automatic retry loop while leaving explicit sentinel retries available. */
export function shouldAutoLoadHistoryCursor(
  cursor: string | null | undefined,
  lastCursor: string | undefined,
): cursor is string {
  return Boolean(cursor) && cursor !== lastCursor;
}

/** Applies a generated message only while the user-owned draft remains unchanged. */
export function preserveEditedCommitMessage(
  currentDraft: string,
  draftAtGenerationStart: string,
  generatedMessage: string,
): string {
  return currentDraft === draftAtGenerationStart ? generatedMessage : currentDraft;
}

/** Converts runtime failures into a stable message suitable for toast surfaces. */
function errorMessage(reason: unknown): string {
  return userErrorMessage(reason, 'userErrors.git');
}

/** Produces a primitive key for request invalidation and memo dependencies. */
function getHistoryScopeKey(scope: GitHistoryScope | undefined): string {
  return scope ? JSON.stringify(scope) : '';
}

/** Compares immutable history scopes returned by Runtime. */
function historyScopesEqual(
  left: GitHistoryScope | undefined,
  right: GitHistoryScope | undefined,
): boolean {
  return getHistoryScopeKey(left) === getHistoryScopeKey(right);
}

/** Virtualizes fixed-height rows inside an independently scrollable Source Control section. */
function VirtualRows<T>({
  items,
  estimateSize = ROW_HEIGHT,
  className,
  onEndReached,
  viewportRef,
  render,
  onVisibleItems,
}: {
  items: readonly T[];
  estimateSize?: number;
  className?: string;
  onEndReached?: () => void;
  viewportRef?: RefObject<HTMLDivElement | null>;
  render: (item: T, index: number) => ReactNode;
  onVisibleItems?: (items: readonly T[]) => void;
}) {
  const internalScrollRef = useRef<HTMLDivElement>(null);
  const scrollRef = viewportRef ?? internalScrollRef;
  const virtualizer = useVirtualizer({
    count: items.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => estimateSize,
    overscan: 12,
  });
  const virtualItems = virtualizer.getVirtualItems();
  const lastVirtualIndex = virtualItems.at(-1)?.index;
  const firstVirtualIndex = virtualItems[0]?.index;
  useEffect(() => () => onVisibleItems?.([]), [onVisibleItems]);
  useEffect(() => {
    if (firstVirtualIndex !== undefined && lastVirtualIndex !== undefined)
      onVisibleItems?.(items.slice(firstVirtualIndex, lastVirtualIndex + 1));
  }, [firstVirtualIndex, items, lastVirtualIndex, onVisibleItems]);

  useEffect(() => {
    if (onEndReached && isVirtualRowsNearEnd(items.length, lastVirtualIndex)) onEndReached();
  }, [items.length, lastVirtualIndex, onEndReached]);

  return (
    <div ref={scrollRef} className={cn('min-h-0 overflow-auto', className)}>
      <div className="relative w-full" style={{ height: virtualizer.getTotalSize() }}>
        {virtualItems.map((virtualRow) => (
          <div
            key={virtualRow.key}
            className="absolute top-0 left-0 w-full"
            style={{ height: virtualRow.size, transform: `translateY(${virtualRow.start}px)` }}
          >
            {render(items[virtualRow.index] as T, virtualRow.index)}
          </div>
        ))}
      </div>
    </div>
  );
}

/** Tracks only responsive graph thresholds so resizing does not rebuild Git history state. */
function useHistoryGraphMetrics(viewportRef: RefObject<HTMLDivElement | null>, active: boolean) {
  const [metrics, setMetrics] = useState({ laneLimit: 8, laneWidth: 11 });
  useEffect(() => {
    const viewport = viewportRef.current;
    if (!viewport || !active) return;
    const update = (width: number): void => {
      const next =
        width < 280
          ? { laneLimit: 4, laneWidth: 8 }
          : width < 420
            ? { laneLimit: 6, laneWidth: 10 }
            : { laneLimit: 8, laneWidth: 11 };
      setMetrics((current) => (current.laneLimit === next.laneLimit ? current : next));
    };
    update(viewport.clientWidth);
    const observer = new ResizeObserver((entries) =>
      update(entries[0]?.contentRect.width ?? viewport.clientWidth),
    );
    observer.observe(viewport);
    return () => observer.disconnect();
  }, [active, viewportRef]);
  return metrics;
}

interface SourceSectionResizeHandleProps {
  currentCollapsed: boolean;
  currentId: ResizableSourceControlSectionId;
  disabled: boolean;
  label: string;
  onCommit: (
    currentId: ResizableSourceControlSectionId,
    previousId: SectionId,
    pair: SourceControlSectionPair,
    currentCollapsed: boolean,
  ) => void;
  onPreview: (
    currentId: ResizableSourceControlSectionId,
    previousId: SectionId,
    pair: SourceControlSectionPair,
    currentCollapsed: boolean,
  ) => void;
  onResizeStart: () => void;
  previousId: SectionId;
}

interface SectionPointerResizeState {
  availableGrowth: number;
  currentCollapsed: boolean;
  currentId: ResizableSourceControlSectionId;
  handle: HTMLDivElement;
  pair: SourceControlSectionPair;
  pendingPair: SourceControlSectionPair;
  pointerId: number;
  previousId: SectionId;
  rafId: number | null;
  startY: number;
}

/** Measures unused vertical space that a collapsed boundary can move into. */
function measureSourceSectionAvailableGrowth(handle: HTMLDivElement): number {
  const container = handle.closest<HTMLElement>('[data-source-control-sections]');
  const lastSection = container?.querySelector<HTMLElement>(
    '[data-source-control-section="remotes"]',
  );
  if (!container || !lastSection) return 0;
  return Math.max(
    0,
    container.getBoundingClientRect().bottom - lastSection.getBoundingClientRect().bottom,
  );
}

/** Measures the two sections that share one draggable Source Control boundary. */
function measureSourceSectionPair(
  handle: HTMLDivElement,
  currentId: ResizableSourceControlSectionId,
  previousId: SectionId,
): SourceControlSectionPair | undefined {
  const container = handle.closest<HTMLElement>('[data-source-control-sections]');
  const current = container?.querySelector<HTMLElement>(
    `[data-source-control-section="${currentId}"]`,
  );
  const previous = container?.querySelector<HTMLElement>(
    `[data-source-control-section="${previousId}"]`,
  );
  if (!current || !previous) return undefined;
  return {
    currentHeight: current.getBoundingClientRect().height,
    previousHeight: previous.getBoundingClientRect().height,
  };
}

/** Provides pointer and keyboard resizing for one horizontal Source Control boundary. */
function SourceSectionResizeHandle({
  currentCollapsed,
  currentId,
  disabled,
  label,
  onCommit,
  onPreview,
  onResizeStart,
  previousId,
}: SourceSectionResizeHandleProps) {
  const handleRef = useRef<HTMLDivElement>(null);
  const pointerResizeRef = useRef<SectionPointerResizeState | null>(null);

  /** Keeps separator values aligned with flex layout changes outside active gestures. */
  useLayoutEffect(() => {
    const handle = handleRef.current;
    if (!handle || disabled) return;
    const updateValues = (): void => {
      const pair = measureSourceSectionPair(handle, currentId, previousId);
      if (!pair) return;
      const availableGrowth = measureSourceSectionAvailableGrowth(handle);
      const valueNow = currentCollapsed ? pair.previousHeight : pair.currentHeight;
      const valueMaximum = currentCollapsed
        ? pair.previousHeight + availableGrowth
        : Math.max(
            SOURCE_CONTROL_SECTION_MIN_HEIGHTS[currentId],
            pair.currentHeight +
              pair.previousHeight -
              SOURCE_CONTROL_SECTION_MIN_HEIGHTS[previousId],
          );
      handle.setAttribute('aria-valuenow', String(Math.round(valueNow)));
      handle.setAttribute('aria-valuemax', String(Math.round(valueMaximum)));
    };
    updateValues();
    const container = handle.closest<HTMLElement>('[data-source-control-sections]');
    const current = container?.querySelector<HTMLElement>(
      `[data-source-control-section="${currentId}"]`,
    );
    const previous = container?.querySelector<HTMLElement>(
      `[data-source-control-section="${previousId}"]`,
    );
    if (!container || !current || !previous) return;
    const observer = new ResizeObserver(updateValues);
    observer.observe(current);
    observer.observe(previous);
    observer.observe(container);
    return () => observer.disconnect();
  }, [currentCollapsed, currentId, disabled, previousId]);

  /** Releases capture and global drag affordances if the panel unmounts mid-gesture. */
  useEffect(() => {
    return () => {
      const resizeState = pointerResizeRef.current;
      if (!resizeState) return;
      if (resizeState.rafId !== null) window.cancelAnimationFrame(resizeState.rafId);
      pointerResizeRef.current = null;
      if (resizeState.handle.hasPointerCapture(resizeState.pointerId)) {
        resizeState.handle.releasePointerCapture(resizeState.pointerId);
      }
      delete document.body.dataset.sourceControlResizing;
    };
  }, []);

  /** Starts one captured boundary drag from the currently rendered pair heights. */
  function handlePointerDown(event: ReactPointerEvent<HTMLDivElement>): void {
    if (disabled || event.button !== 0) return;
    const pair = measureSourceSectionPair(event.currentTarget, currentId, previousId);
    if (!pair) return;
    onResizeStart();
    pointerResizeRef.current = {
      availableGrowth: measureSourceSectionAvailableGrowth(event.currentTarget),
      currentCollapsed,
      currentId,
      handle: event.currentTarget,
      pair,
      pendingPair: pair,
      pointerId: event.pointerId,
      previousId,
      rafId: null,
      startY: event.clientY,
    };
    event.currentTarget.setPointerCapture(event.pointerId);
    document.body.dataset.sourceControlResizing = currentId;
    event.preventDefault();
    event.stopPropagation();
  }

  /** Coalesces pointer movement into one adjacent-pair layout update per frame. */
  function handlePointerMove(event: ReactPointerEvent<HTMLDivElement>): void {
    const resizeState = pointerResizeRef.current;
    if (!resizeState || resizeState.pointerId !== event.pointerId) return;
    resizeState.pendingPair =
      resizeState.currentCollapsed && resizeState.previousId !== 'changes'
        ? resizePreviousSourceControlSectionFromPointer(
            resizeState.pair,
            resizeState.previousId,
            resizeState.availableGrowth,
            resizeState.startY,
            event.clientY,
          )
        : resizeSourceControlSectionPairFromPointer(
            resizeState.pair,
            resizeState.currentId,
            resizeState.previousId,
            resizeState.startY,
            event.clientY,
          );
    if (resizeState.rafId !== null) return;
    resizeState.rafId = window.requestAnimationFrame(() => {
      const activeResizeState = pointerResizeRef.current;
      if (activeResizeState !== resizeState) return;
      activeResizeState.rafId = null;
      onPreview(
        currentId,
        previousId,
        activeResizeState.pendingPair,
        activeResizeState.currentCollapsed,
      );
      activeResizeState.handle.setAttribute(
        'aria-valuenow',
        String(
          Math.round(
            activeResizeState.currentCollapsed
              ? activeResizeState.pendingPair.previousHeight
              : activeResizeState.pendingPair.currentHeight,
          ),
        ),
      );
    });
  }

  /** Commits the final visible pair and clears the global resize state. */
  function finishPointerResize(event: ReactPointerEvent<HTMLDivElement>): void {
    const resizeState = pointerResizeRef.current;
    if (!resizeState || resizeState.pointerId !== event.pointerId) return;
    const finalPair =
      event.type === 'pointerup'
        ? resizeState.currentCollapsed && resizeState.previousId !== 'changes'
          ? resizePreviousSourceControlSectionFromPointer(
              resizeState.pair,
              resizeState.previousId,
              resizeState.availableGrowth,
              resizeState.startY,
              event.clientY,
            )
          : resizeSourceControlSectionPairFromPointer(
              resizeState.pair,
              resizeState.currentId,
              resizeState.previousId,
              resizeState.startY,
              event.clientY,
            )
        : resizeState.pendingPair;
    if (resizeState.rafId !== null) window.cancelAnimationFrame(resizeState.rafId);
    pointerResizeRef.current = null;
    if (event.currentTarget.hasPointerCapture(event.pointerId)) {
      event.currentTarget.releasePointerCapture(event.pointerId);
    }
    delete document.body.dataset.sourceControlResizing;
    onCommit(currentId, previousId, finalPair, resizeState.currentCollapsed);
  }

  /** Mirrors the pointer contract for keyboard and assistive-technology users. */
  function handleKeyDown(event: ReactKeyboardEvent<HTMLDivElement>): void {
    if (disabled) return;
    const pair = measureSourceSectionPair(event.currentTarget, currentId, previousId);
    if (!pair) return;
    const nextPair =
      currentCollapsed && previousId !== 'changes'
        ? resizePreviousSourceControlSectionFromKey(
            pair,
            previousId,
            measureSourceSectionAvailableGrowth(event.currentTarget),
            event.key,
          )
        : resizeSourceControlSectionPairFromKey(pair, currentId, previousId, event.key);
    if (nextPair === pair) return;
    event.preventDefault();
    onResizeStart();
    onCommit(currentId, previousId, nextPair, currentCollapsed);
  }

  return (
    <div
      ref={handleRef}
      className="source-control-section-resize-handle absolute inset-x-0 -top-1 z-10 h-2 outline-none"
      data-disabled={disabled ? 'true' : undefined}
      data-resize-section={currentId}
      role="separator"
      aria-disabled={disabled}
      aria-label={label}
      aria-orientation="horizontal"
      aria-valuemin={SOURCE_CONTROL_SECTION_MIN_HEIGHTS[currentCollapsed ? previousId : currentId]}
      tabIndex={disabled ? -1 : 0}
      onPointerDown={handlePointerDown}
      onPointerMove={handlePointerMove}
      onPointerUp={finishPointerResize}
      onPointerCancel={finishPointerResize}
      onLostPointerCapture={finishPointerResize}
      onKeyDown={handleKeyDown}
    />
  );
}

function SourceControlCommandHint({ children }: { children: string }) {
  return (
    <span aria-hidden="true" className="ml-auto shrink-0 pl-4 text-faint-foreground">
      {children}
    </span>
  );
}

/** Renders one persisted collapsible section using a consistent vertical panel header. */
/** Defers JSX construction until Collapsible actually mounts its content, including exit presence. */
function SourceSectionBody({ render }: { render: () => ReactNode }) {
  return render();
}

function SourceSection({
  id,
  title,
  count,
  collapsed,
  onCollapsedChange,
  actions,
  children,
  className,
  height,
  resizeHandle,
  error,
  onRetry,
}: {
  id: SectionId;
  title: string;
  count?: string;
  collapsed: boolean;
  onCollapsedChange: (id: SectionId, collapsed: boolean) => void;
  actions?: ReactNode;
  children: () => ReactNode;
  className?: string;
  height?: number;
  resizeHandle?: ReactNode;
  error?: string;
  onRetry?: () => void;
}) {
  const { t } = useTranslation();
  const sectionStyle =
    height === undefined
      ? undefined
      : ({ flexBasis: `${height}px`, flexGrow: 0, flexShrink: 1 } satisfies CSSProperties);
  return (
    <Collapsible
      open={!collapsed}
      onOpenChange={(open) => onCollapsedChange(id, !open)}
      data-slot="source-control-section"
      data-source-control-section={id}
      className={cn('relative flex min-h-0 flex-col', id !== 'changes' && 'border-t', className)}
      style={sectionStyle}
    >
      {resizeHandle}
      <div className="flex h-8 shrink-0 items-center rounded-lg bg-background px-1 transition-colors hover:bg-state-hover">
        <CollapsibleTrigger className="flex h-full min-w-0 flex-1 items-center gap-1 rounded-lg px-1.5 text-left font-medium focus-ring-inset focus-visible:ring-inset">
          <span data-slot="source-control-section-chevron">
            <HugeiconsIcon icon={ArrowDown01Icon} strokeWidth={2} className="size-3.5" />
          </span>
          <span className="truncate">{title}</span>
          {count !== undefined ? (
            <span className="text-xs tabular-nums text-muted-foreground">{count}</span>
          ) : null}
        </CollapsibleTrigger>
        {error ? (
          <SourceControlTooltip content={userErrorMessage(error, 'userErrors.git', t)}>
            <Button
              variant="ghost"
              size="icon-sm"
              className="text-destructive"

              aria-label={t('common.refresh')}
              onClick={onRetry}
            >
              <HugeiconsIcon icon={Refresh01Icon} className="size-3.5" />
            </Button>
          </SourceControlTooltip>
        ) : null}
        {actions}
      </div>
      <CollapsibleContent className="source-control-section-content flex min-h-0 flex-1 flex-col overflow-hidden">
        <SourceSectionBody render={children} />
      </CollapsibleContent>
    </Collapsible>
  );
}

/** Provides the complete Source Control workflow for one Workspace worktree. */
export function SourceControlPanel({ workspaceId, projectId, active }: SourceControlPanelProps) {
  const { i18n, t } = useTranslation();
  const locale = i18n.resolvedLanguage || i18n.language;
  const formatNumber = useCallback(
    (value: number) => formatSourceControlNumber(value, locale),
    [locale],
  );
  const preferences = useAppStore((state) =>
    state.workspaceSession?.workspaceId === workspaceId
      ? state.workspaceSession.sidebar.sourceControl
      : undefined,
  );
  const openGitDiff = useAppStore((state) => state.openGitDiff);
  const setPreferences = useAppStore((state) => state.setSourceControlPreferences);
  const syncProject = useAppStore((state) => state.syncProject);
  const commitMessageModelAvailable = useAppStore(hasOperationalCommitMessageModel);
  const data = useMemo(() => getSourceControlData(workspaceId, window.hearth.git), [workspaceId]);
  const restoredViewState = useMemo(() => readSourceControlViewState(workspaceId), [workspaceId]);
  const snapshot = useSyncExternalStore(data.subscribe, data.getSnapshot);
  const { compare, historyContext, count: historyTotalCount } = snapshot;
  const status = snapshot.status ?? EMPTY_STATUS;
  const branches = snapshot.branches ?? EMPTY_BRANCHES;
  const remotes = snapshot.remotes ?? EMPTY_REMOTES;
  const [history, setHistory] = useState<GitHistoryItem[]>(() => [
    ...(restoredViewState?.history ?? []),
  ]);
  const [historyError, setHistoryError] = useState<string | undefined>(
    restoredViewState?.historyError,
  );
  const [historyCursor, setHistoryCursor] = useState<string | null | undefined>(
    restoredViewState?.historyCursor,
  );
  const [historyLoading, setHistoryLoading] = useState(false);
  const [historyQuery, setHistoryQuery] = useState(restoredViewState?.historyQuery ?? '');
  const [debouncedHistoryQuery, setDebouncedHistoryQuery] = useState(
    restoredViewState?.debouncedHistoryQuery ?? '',
  );
  const [historyAuthors, setHistoryAuthors] = useState<GitHistoryAuthor[]>(() => [
    ...(restoredViewState?.historyAuthors ?? []),
  ]);
  const [historyAuthorsLoading, setHistoryAuthorsLoading] = useState(false);
  const [selectedAuthorEmails, setSelectedAuthorEmails] = useState<string[]>(() => [
    ...(restoredViewState?.selectedAuthorEmails ?? []),
  ]);
  const [historyDatePreset, setHistoryDatePreset] = useState<HistoryDatePreset>(
    restoredViewState?.historyDatePreset ?? 'all',
  );
  const [historyCustomAfter, setHistoryCustomAfter] = useState(
    restoredViewState?.historyCustomAfter ?? '',
  );
  const [historyCustomBefore, setHistoryCustomBefore] = useState(
    restoredViewState?.historyCustomBefore ?? '',
  );
  const [expandedHistoryCommits, setExpandedHistoryCommits] = useState<Set<string>>(
    () => new Set(restoredViewState?.expandedHistoryCommits ?? []),
  );
  const [historyFiles, setHistoryFiles] = useState<
    Record<string, Array<{ path: string; previousPath?: string; status: GitFileStatus }>>
  >(() => ({ ...restoredViewState?.historyFiles }));
  const [historyFilesLoading, setHistoryFilesLoading] = useState<Set<string>>(() => new Set());
  const [worktreeHistoryExpanded, setWorktreeHistoryExpanded] = useState(
    restoredViewState?.worktreeHistoryExpanded ?? false,
  );
  const [collapsedHistoryPaths, setCollapsedHistoryPaths] = useState<Set<string>>(
    () => new Set(restoredViewState?.collapsedHistoryPaths ?? []),
  );
  const busy = useSyncExternalStore(
    useCallback(
      (listener) => subscribeSourceControlOperation(workspaceId, listener),
      [workspaceId],
    ),
    useCallback(() => getSourceControlOperationBusy(workspaceId), [workspaceId]),
  );
  const [foregroundRefreshing, setForegroundRefreshing] = useState(false);
  const [changesMenuOpen, setChangesMenuOpen] = useState(false);
  const [commitsMenuOpen, setCommitsMenuOpen] = useState(false);
  const [commitActionsMenuOpen, setCommitActionsMenuOpen] = useState(false);
  const composerState = useSyncExternalStore(
    useCallback((listener) => subscribeSourceControlComposer(workspaceId, listener), [workspaceId]),
    useCallback(() => getSourceControlComposerState(workspaceId), [workspaceId]),
  );
  const commitMessage = composerState.message;
  const generatingCommitMessage = composerState.generating;
  const [amend, setAmend] = useState(false);
  const [signoff, setSignoff] = useState(false);
  const [branchDialog, setBranchDialog] = useState<BranchDialogState>();
  const [branchValue, setBranchValue] = useState('');
  const [remoteDialog, setRemoteDialog] = useState<RemoteDialogState>();
  const [publishDialogOpen, setPublishDialogOpen] = useState(false);
  const [publishRemote, setPublishRemote] = useState('');
  const [tagDialogCommit, setTagDialogCommit] = useState<GitHistoryItem>();
  const [tagName, setTagName] = useState('');
  const [tagMessage, setTagMessage] = useState('');
  const [destructiveRequest, setDestructiveRequest] = useState<DestructiveRequest>();
  const [sectionResizePreview, setSectionResizePreview] = useState<SectionHeightMap>({});
  const [collapsedChangeAreas, setCollapsedChangeAreas] = useState<Set<GitFileArea>>(
    () => new Set(preferences?.collapsedChangeAreas ?? []),
  );
  const [openingAreas, setOpeningAreas] = useState<Set<GitFileArea>>(() => new Set());
  const [closingAreas, setClosingAreas] = useState<Set<GitFileArea>>(() => new Set());
  const mutationRefreshActiveRef = useRef(false);
  const suppressNextMutationRefreshRef = useRef(false);
  const mutationRefreshSuppressionTimerRef = useRef<number | undefined>(undefined);
  const historyRequestGeneration = useRef(0);
  const historyAuthorsRequestGeneration = useRef(0);
  const lastAutoLoadedHistoryCursorRef = useRef<string | undefined>(undefined);
  const historyAuthorsScopeKeyRef = useRef<string | undefined>(undefined);
  const historyScopeRef = useRef<GitHistoryScope | undefined>(undefined);
  const historyViewportRef = useRef<HTMLDivElement>(null);
  const changesViewportRef = useRef<HTMLDivElement>(null);
  const restoredScrollRef = useRef(false);
  const sectionsContainerRef = useRef<HTMLDivElement>(null);
  const areaLayoutAnimationsRef = useRef<Animation[]>([]);
  const sectionLayoutAnimationsRef = useRef<Animation[]>([]);
  const tagNameId = useId();
  const tagMessageId = useId();
  const previousChangeRowTopsRef = useRef<
    Map<string, { top: number; opacity: string; transform: string }> | undefined
  >(undefined);
  const previousSectionLayoutRef = useRef<
    { heights: Map<SectionId, number>; duration: number } | undefined
  >(undefined);
  const collapsedChangeAreasRef = useRef(collapsedChangeAreas);
  const preferencesRef = useRef(preferences);
  collapsedChangeAreasRef.current = collapsedChangeAreas;
  preferencesRef.current = preferences;
  const collapsed = useMemo(
    () => new Set(preferences?.collapsedSections ?? []),
    [preferences?.collapsedSections],
  );
  const commitsExpanded = !collapsed.has('commits');
  const historyGraphMetrics = useHistoryGraphMetrics(historyViewportRef, !collapsed.has('commits'));
  const collapsedBranchPaths = useMemo(
    () => new Set(preferences?.collapsedBranchPaths ?? []),
    [preferences?.collapsedBranchPaths],
  );
  const target = useMemo(
    () =>
      snapshot.status
        ? resolveComparisonTarget(preferences?.targetBranch ?? null, status, branches, remotes)
        : null,
    [snapshot.status, status, branches, remotes, preferences?.targetBranch],
  );
  const activeCompare =
    !snapshot.errors.compare && compare?.target === target ? compare : undefined;
  const historyScope = historyContext?.scope;
  historyScopeRef.current = historyScope;
  const historyScopeKey = getHistoryScopeKey(historyScope);
  const retainedViewStateRef = useRef(restoredViewState);
  const historyRemoteNames = useMemo(
    () =>
      remotes.map((remote) => remote.name).toSorted((left, right) => right.length - left.length),
    [remotes],
  );
  const historyDateFilter = useMemo(
    () => buildHistoryDateFilter(historyDatePreset, historyCustomAfter, historyCustomBefore),
    [historyCustomAfter, historyCustomBefore, historyDatePreset],
  );
  const historyFilter = useMemo<GitHistoryFilter>(
    () => ({
      query: debouncedHistoryQuery.trim(),
      authorEmails: selectedAuthorEmails,
      ...historyDateFilter,
    }),
    [debouncedHistoryQuery, historyDateFilter, selectedAuthorEmails],
  );
  const historyFilterKey = useMemo(() => JSON.stringify(historyFilter), [historyFilter]);
  const historyIsFiltered = Boolean(
    historyFilter.query ||
    historyFilter.authorEmails.length ||
    historyFilter.after ||
    historyFilter.before,
  );
  const historyStale = snapshot.stale.has('history');

  useEffect(() => {
    const timer = window.setTimeout(
      () => setDebouncedHistoryQuery(historyQuery),
      HISTORY_SEARCH_DEBOUNCE_MS,
    );
    return () => window.clearTimeout(timer);
  }, [historyQuery]);

  useLayoutEffect(() => {
    if (restoredScrollRef.current) return;
    restoredScrollRef.current = true;
    const restored = retainedViewStateRef.current;
    if (!restored) return;
    historyViewportRef.current?.scrollTo({ top: restored.historyScrollTop });
    changesViewportRef.current?.scrollTo({ top: restored.changesScrollTop });
  }, []);

  const liveViewStateRef = useRef({
    collapsedHistoryPaths,
    debouncedHistoryQuery,
    expandedHistoryCommits,
    historyFilterKey,
    history,
    historyAuthors,
    historyCursor,
    historyCustomAfter,
    historyCustomBefore,
    historyDatePreset,
    historyError,
    historyFiles,
    historyQuery,
    historyRevision: snapshot.historyRevision,
    historyScopeKey,
    selectedAuthorEmails,
    worktreeHistoryExpanded,
  });
  liveViewStateRef.current = {
    collapsedHistoryPaths,
    debouncedHistoryQuery,
    expandedHistoryCommits,
    historyFilterKey,
    history,
    historyAuthors,
    historyCursor,
    historyCustomAfter,
    historyCustomBefore,
    historyDatePreset,
    historyError,
    historyFiles,
    historyQuery,
    historyRevision: snapshot.historyRevision,
    historyScopeKey,
    selectedAuthorEmails,
    worktreeHistoryExpanded,
  };

  useEffect(
    () => () => {
      const current = liveViewStateRef.current;
      writeSourceControlViewState(workspaceId, {
        changesScrollTop: changesViewportRef.current?.scrollTop ?? 0,
        collapsedHistoryPaths: new Set(current.collapsedHistoryPaths),
        debouncedHistoryQuery: current.debouncedHistoryQuery,
        expandedHistoryCommits: new Set(current.expandedHistoryCommits),
        filterKey: current.historyFilterKey,
        history: current.history,
        historyAuthors: current.historyAuthors,
        historyCursor: current.historyCursor,
        historyCustomAfter: current.historyCustomAfter,
        historyCustomBefore: current.historyCustomBefore,
        historyDatePreset: current.historyDatePreset,
        historyError: current.historyError,
        historyFiles: current.historyFiles,
        historyQuery: current.historyQuery,
        historyRevision: current.historyRevision,
        historyScrollTop: historyViewportRef.current?.scrollTop ?? 0,
        scopeKey: current.historyScopeKey,
        selectedAuthorEmails: current.selectedAuthorEmails,
        worktreeHistoryExpanded: current.worktreeHistoryExpanded,
      });
    },
    [workspaceId],
  );

  useEffect(() => {
    historyRequestGeneration.current += 1;
    lastAutoLoadedHistoryCursorRef.current = undefined;
    setHistoryLoading(false);
    const restored = retainedViewStateRef.current;
    if (restored && !historyScope) return;
    if (
      restored &&
      restored.scopeKey === historyScopeKey &&
      restored.filterKey === historyFilterKey &&
      restored.historyRevision === snapshot.historyRevision &&
      !snapshot.stale.has('history')
    ) {
      retainedViewStateRef.current = undefined;
      return;
    }
    retainedViewStateRef.current = undefined;
    const cached = historyScope ? data.cachedPage(historyScope, historyFilter) : undefined;
    setHistory(cached?.items ?? []);
    setHistoryCursor(cached?.nextCursor);
    setHistoryError(undefined);
    setExpandedHistoryCommits(new Set());
    setCollapsedHistoryPaths(new Set());
    setHistoryFiles({});
    setHistoryFilesLoading(new Set());
    historyViewportRef.current?.scrollTo({ top: 0 });
  }, [data, historyFilterKey, historyScopeKey, snapshot.historyRevision]);

  useEffect(() => {
    historyAuthorsRequestGeneration.current += 1;
    historyAuthorsScopeKeyRef.current = undefined;
    setHistoryAuthorsLoading(false);
    setHistoryAuthors([]);
  }, [historyScopeKey]);

  useEffect(() => {
    const next = new Set(preferences?.collapsedChangeAreas ?? []);
    collapsedChangeAreasRef.current = next;
    setCollapsedChangeAreas(next);
  }, [preferences?.collapsedChangeAreas]);

  useEffect(() => {
    if (
      !snapshot.validated ||
      snapshot.pending.has('historyContext') ||
      snapshot.errors.historyContext ||
      !preferences ||
      preferences.historyFollowComparison ||
      preferences.historyRefFilter.mode !== 'custom' ||
      !historyContext
    )
      return;
    const available = new Set(historyContext.refs.map((ref) => ref.fullName));
    const refs = preferences.historyRefFilter.refs.filter((ref) => available.has(ref));
    if (refs.length === preferences.historyRefFilter.refs.length) return;
    void setPreferences({
      ...preferences,
      historyRefFilter: refs.length ? { mode: 'custom', refs } : { mode: 'auto' },
    });
  }, [
    historyContext,
    preferences,
    setPreferences,
    snapshot.validated,
    snapshot.pending,
    snapshot.errors.historyContext,
  ]);

  useEffect(() => {
    historyRequestGeneration.current += 1;
    historyAuthorsRequestGeneration.current += 1;
    lastAutoLoadedHistoryCursorRef.current = undefined;
    historyAuthorsScopeKeyRef.current = undefined;
    setHistoryLoading(false);
    setHistoryAuthorsLoading(false);
    if (!restoredViewState) {
      setHistoryQuery('');
      setDebouncedHistoryQuery('');
      setHistoryAuthors([]);
      setSelectedAuthorEmails([]);
      setHistoryDatePreset('all');
      setHistoryCustomAfter('');
      setHistoryCustomBefore('');
      setExpandedHistoryCommits(new Set());
      setCollapsedHistoryPaths(new Set());
      setHistoryFiles({});
      setHistoryFilesLoading(new Set());
      setWorktreeHistoryExpanded(false);
    }
    for (const animation of areaLayoutAnimationsRef.current) animation.cancel();
    areaLayoutAnimationsRef.current = [];
    for (const animation of sectionLayoutAnimationsRef.current) animation.cancel();
    sectionLayoutAnimationsRef.current = [];
    previousChangeRowTopsRef.current = undefined;
    previousSectionLayoutRef.current = undefined;
    mutationRefreshActiveRef.current = false;
    suppressNextMutationRefreshRef.current = false;
    window.clearTimeout(mutationRefreshSuppressionTimerRef.current);
    mutationRefreshSuppressionTimerRef.current = undefined;
    setOpeningAreas(new Set());
    setClosingAreas(new Set());
  }, [restoredViewState, workspaceId]);

  useEffect(
    () => () => {
      for (const animation of areaLayoutAnimationsRef.current) animation.cancel();
      areaLayoutAnimationsRef.current = [];
      for (const animation of sectionLayoutAnimationsRef.current) animation.cancel();
      window.clearTimeout(mutationRefreshSuppressionTimerRef.current);
    },
    [],
  );

  const refreshSelection = useMemo(() => createSourceControlSelection(preferences), [preferences]);

  /** Reuses valid cached data and limits the global loading affordance to explicit refreshes. */
  const refresh = useCallback(
    async (
      showLoading = false,
      kind: SourceControlRefreshKind = 'full',
      ifNeeded = false,
      maxAgeMs = Number.POSITIVE_INFINITY,
    ): Promise<void> => {
      if (showLoading) setForegroundRefreshing(true);
      try {
        if (ifNeeded) await data.refreshIfNeeded(refreshSelection, kind, maxAgeMs);
        else await data.refresh(refreshSelection, kind);
      } finally {
        if (showLoading) setForegroundRefreshing(false);
      }
    },
    [data, refreshSelection],
  );

  useEffect(() => {
    if (active) void refresh(false, 'full', true, SOURCE_CONTROL_ACTIVATION_MAX_AGE_MS);
  }, [active, refresh]);

  useEffect(() => {
    if (active && commitsExpanded) void refresh(false, 'full', true);
  }, [active, commitsExpanded, refresh]);
  const loadVisibleBranchDetails = useCallback(
    (visible: readonly GitBranch[]) => {
      void data.loadDivergence(visible);
    },
    [data],
  );

  useEffect(() => {
    let timer: number | undefined;
    let maxWaitTimer: number | undefined;
    let pendingKind: SourceControlRefreshKind | undefined;
    const flush = (): void => {
      window.clearTimeout(timer);
      window.clearTimeout(maxWaitTimer);
      timer = undefined;
      maxWaitTimer = undefined;
      if (!active || !pendingKind) return;
      const kind = pendingKind;
      pendingKind = undefined;
      void refresh(false, kind, true);
    };
    const scheduleRefresh = (kind: SourceControlRefreshKind = 'full'): void => {
      if (kind === 'full' || pendingKind === 'full') pendingKind = 'full';
      else if (kind === 'refs' || pendingKind === 'refs') pendingKind = 'refs';
      else pendingKind = 'files';
      window.clearTimeout(timer);
      timer = window.setTimeout(flush, SOURCE_CONTROL_EVENT_DEBOUNCE_MS);
      maxWaitTimer ??= window.setTimeout(flush, SOURCE_CONTROL_EVENT_MAX_WAIT_MS);
    };
    const unsubscribeFiles = window.hearth.files.onChanged((event) => {
      if (event.workspaceId !== workspaceId) return;
      const kind = event.overflow ? 'full' : 'files';
      if (!mutationRefreshActiveRef.current) scheduleRefresh(kind);
    });
    const unsubscribeGit = window.hearth.git.onChanged((event) => {
      if (event.workspaceId !== workspaceId) return;
      // Compound operations can emit more than once; their final immediate refresh covers every step.
      if (event.origin === 'mutation' && mutationRefreshActiveRef.current) return;
      if (event.origin === 'mutation' && suppressNextMutationRefreshRef.current) {
        suppressNextMutationRefreshRef.current = false;
        window.clearTimeout(mutationRefreshSuppressionTimerRef.current);
        mutationRefreshSuppressionTimerRef.current = undefined;
        return;
      }
      if (event.origin === 'mutation') data.invalidate('full');
      // Section headers expose every count even while collapsed. A full metadata refresh
      // keeps those counts current without loading a history page.
      scheduleRefresh('full');
    });
    const reconcileLifecycleGap = (): void => {
      data.invalidate('full');
      scheduleRefresh('full');
    };
    const unsubscribeResume = window.hearth.system.onResume(reconcileLifecycleGap);
    return () => {
      unsubscribeFiles();
      unsubscribeGit();
      unsubscribeResume();
      window.clearTimeout(timer);
      window.clearTimeout(maxWaitTimer);
    };
  }, [active, data, refresh, workspaceId]);

  /** Refreshes a stale target list after the cached popover has already opened. */
  const refreshTargetBranches = useCallback(() => {
    void refresh(false, 'refs', true, SOURCE_CONTROL_TARGET_MAX_AGE_MS);
  }, [refresh]);

  /** Persists one section visibility change without replacing other Workspace preferences. */
  const setCollapsed = useCallback(
    (id: SectionId, value: boolean) => {
      if (!preferences) return;
      const container = sectionsContainerRef.current;
      for (const animation of sectionLayoutAnimationsRef.current) animation.cancel();
      sectionLayoutAnimationsRef.current = [];
      previousSectionLayoutRef.current =
        !container || window.matchMedia('(prefers-reduced-motion: reduce)').matches
          ? undefined
          : {
              heights: new Map(
                SECTION_IDS.map((sectionId) => {
                  const section = container.querySelector<HTMLElement>(
                    `[data-source-control-section="${sectionId}"]`,
                  );
                  return [sectionId, section?.getBoundingClientRect().height ?? 0];
                }),
              ),
              duration: value ? SECTION_COLLAPSE_DURATION_MS : SECTION_EXPAND_DURATION_MS,
            };
      const next = new Set(preferences.collapsedSections);
      if (value) next.add(id);
      else next.delete(id);
      void setPreferences({
        ...preferences,
        collapsedSections: SECTION_IDS.filter((section) => next.has(section)),
      });
    },
    [preferences, setPreferences],
  );

  /** Stops collapse redistribution before a direct section boundary gesture begins. */
  const startSectionResize = useCallback((): void => {
    for (const animation of sectionLayoutAnimationsRef.current) animation.cancel();
    sectionLayoutAnimationsRef.current = [];
    previousSectionLayoutRef.current = undefined;
  }, []);

  /** Applies one temporary adjacent-pair height without persisting pointer frames. */
  const previewSectionResize = useCallback(
    (
      currentId: ResizableSourceControlSectionId,
      previousId: SectionId,
      pair: SourceControlSectionPair,
      currentCollapsed: boolean,
    ): void => {
      setSectionResizePreview(
        currentCollapsed
          ? { [previousId]: pair.previousHeight }
          : {
              [currentId]: pair.currentHeight,
              [previousId]: pair.previousHeight,
            },
      );
    },
    [],
  );

  /** Persists resizable section heights while leaving Changes as the remaining flex area. */
  const commitSectionResize = useCallback(
    (
      currentId: ResizableSourceControlSectionId,
      previousId: SectionId,
      pair: SourceControlSectionPair,
      currentCollapsed: boolean,
    ): void => {
      const currentPreferences = preferencesRef.current;
      if (!currentPreferences) return;
      const normalizeHeight = (height: number, id: ResizableSourceControlSectionId): number =>
        Math.min(4096, Math.max(SOURCE_CONTROL_SECTION_MIN_HEIGHTS[id], Math.round(height)));
      const sectionHeights = { ...currentPreferences.sectionHeights };
      if (!currentCollapsed) {
        sectionHeights[currentId] = normalizeHeight(pair.currentHeight, currentId);
      }
      if (previousId !== 'changes') {
        sectionHeights[previousId] = normalizeHeight(pair.previousHeight, previousId);
      }
      void setPreferences({ ...currentPreferences, sectionHeights });
      setSectionResizePreview({});
    },
    [setPreferences],
  );

  /** Persists the independent Commits range without changing Header comparison ownership. */
  const setHistoryRefFilter = useCallback(
    (filter: HistoryRefFilter): void => {
      if (!preferences) return;
      void setPreferences({ ...preferences, historyRefFilter: filter });
    },
    [preferences, setPreferences],
  );

  /** Lets the Header comparison temporarily own or release the Commits range. */
  const setHistoryFollowComparison = useCallback(
    (pressed: boolean): void => {
      if (!preferences) return;
      void setPreferences({ ...preferences, historyFollowComparison: pressed });
    },
    [preferences, setPreferences],
  );

  /** Persists a changed comparison target without subscribing the picker to unrelated panel state. */
  const setComparisonTarget = useCallback(
    (value: string): void => {
      const currentPreferences = preferencesRef.current;
      if (!currentPreferences || currentPreferences.targetBranch === value) return;
      void setPreferences({ ...currentPreferences, targetBranch: value });
    },
    [setPreferences],
  );

  /** Interpolates all sibling heights together so flex redistribution remains continuous in both directions. */
  useLayoutEffect(() => {
    const previousLayout = previousSectionLayoutRef.current;
    previousSectionLayoutRef.current = undefined;
    const container = sectionsContainerRef.current;
    if (!previousLayout || !container) return;

    // Read every final height before starting any animation because applying a flex keyframe
    // immediately changes sibling geometry and would otherwise corrupt later measurements.
    const sectionMeasurements = SECTION_IDS.flatMap((sectionId) => {
      const section = container.querySelector<HTMLElement>(
        `[data-source-control-section="${sectionId}"]`,
      );
      const previousHeight = previousLayout.heights.get(sectionId);
      if (!section || previousHeight === undefined) return [];
      const nextHeight = section.getBoundingClientRect().height;
      if (Math.abs(previousHeight - nextHeight) < 0.5) return [];
      return [{ section, previousHeight, nextHeight }];
    });

    // Start animations only after the complete final layout snapshot is stable.
    const animations = sectionMeasurements.map(({ section, previousHeight, nextHeight }) =>
      section.animate(
        [
          {
            flexBasis: `${previousHeight}px`,
            flexGrow: '0',
            flexShrink: '0',
            minHeight: `${previousHeight}px`,
          },
          {
            flexBasis: `${nextHeight}px`,
            flexGrow: '0',
            flexShrink: '0',
            minHeight: `${nextHeight}px`,
          },
        ],
        {
          duration: previousLayout.duration,
          easing: EASE_STANDARD_CSS,
          fill: 'both',
        },
      ),
    );
    sectionLayoutAnimationsRef.current = animations;
    void Promise.allSettled(animations.map((animation) => animation.finished)).then(() => {
      if (sectionLayoutAnimationsRef.current !== animations) return;
      for (const animation of animations) animation.cancel();
      sectionLayoutAnimationsRef.current = [];
    });
  }, [collapsed]);

  /** Persists one canonical compact-directory collapse while clearing legacy keys from its merged chain. */
  const toggleFolder = useCallback(
    (keys: readonly string[], expanded: boolean) => {
      if (!preferences) return;
      const next = new Set(preferences.collapsedBranchPaths);
      for (const key of keys) next.delete(key);
      const canonicalKey = keys.at(-1);
      if (expanded && canonicalKey) next.add(canonicalKey);
      void setPreferences({ ...preferences, collapsedBranchPaths: [...next] });
    },
    [preferences, setPreferences],
  );

  /** Persists the canonical area order while retaining unrelated Source Control preferences. */
  const persistCollapsedChangeAreas = useCallback(
    (areas: ReadonlySet<GitFileArea>): void => {
      const current = preferencesRef.current;
      if (!current) return;
      void setPreferences({
        ...current,
        collapsedChangeAreas: CHANGE_AREA_ORDER.filter((area) => areas.has(area)),
      });
    },
    [setPreferences],
  );

  /** Captures visible logical row positions before the virtual projection changes. */
  const captureChangeRowLayout = useCallback((): void => {
    const viewport = changesViewportRef.current;
    if (
      !viewport ||
      viewport.dataset.scrolling === 'true' ||
      window.matchMedia('(prefers-reduced-motion: reduce)').matches
    ) {
      previousChangeRowTopsRef.current = undefined;
      return;
    }
    previousChangeRowTopsRef.current = new Map(
      [...viewport.querySelectorAll<HTMLElement>('[data-change-row-id]:not([hidden])')].map(
        (element) => {
          const label = element.querySelector<HTMLElement>(
            '[data-slot="source-control-tree-item"]',
          );
          const style = label ? getComputedStyle(label) : undefined;
          return [
            element.dataset.changeRowId ?? '',
            {
              top: element.getBoundingClientRect().top,
              opacity: style?.opacity ?? '1',
              transform: style?.transform ?? 'none',
            },
          ];
        },
      ),
    );
  }, []);

  /** Finishes presentation before scrolling can recycle the animated physical slots. */
  const finishChangeRowAnimations = useCallback((): void => {
    for (const animation of areaLayoutAnimationsRef.current) animation.finish();
  }, []);

  /** Keeps exiting rows mounted while opacity and sibling movement run on one timeline. */
  const toggleChangeArea = useCallback(
    (area: GitFileArea): void => {
      captureChangeRowLayout();
      const shouldExpand = collapsedChangeAreasRef.current.has(area) || closingAreas.has(area);
      const animate = previousChangeRowTopsRef.current !== undefined;
      const nextCollapsed = new Set(collapsedChangeAreasRef.current);
      if (shouldExpand) nextCollapsed.delete(area);
      else if (!animate) nextCollapsed.add(area);
      collapsedChangeAreasRef.current = nextCollapsed;
      setCollapsedChangeAreas(nextCollapsed);
      setOpeningAreas((current) => {
        const next = new Set(current);
        next.delete(area);
        if (shouldExpand && animate) next.add(area);
        return next;
      });
      setClosingAreas((current) => {
        const next = new Set(current);
        next.delete(area);
        if (!shouldExpand && animate) next.add(area);
        return next;
      });
      if (shouldExpand || !animate) persistCollapsedChangeAreas(nextCollapsed);
    },
    [captureChangeRowLayout, closingAreas, persistCollapsedChangeAreas],
  );

  /** Runs a mutation with shared busy, refresh, project sync, and error handling. */
  const mutate = useCallback(
    async (operation: () => Promise<unknown>, projectChanged = false) => {
      if (busy || !snapshot.validated) return false;
      let succeeded = false;
      const executed = await runSourceControlOperation(workspaceId, async () => {
        mutationRefreshActiveRef.current = true;
        try {
          await operation();
          if (projectChanged) await syncProject(projectId);
          succeeded = true;
        } catch (reason) {
          toast.error(errorMessage(reason));
        } finally {
          // Runtime emits one mutation-origin invalidation after the RPC settles. Arm suppression before
          // refreshing so that delayed transport cannot duplicate this completed-operation refresh.
          mutationRefreshActiveRef.current = false;
          suppressNextMutationRefreshRef.current = true;
          window.clearTimeout(mutationRefreshSuppressionTimerRef.current);
          mutationRefreshSuppressionTimerRef.current = window.setTimeout(() => {
            suppressNextMutationRefreshRef.current = false;
            mutationRefreshSuppressionTimerRef.current = undefined;
          }, MUTATION_REFRESH_SUPPRESSION_TIMEOUT_MS);
          await refresh();
        }
      });
      return executed && succeeded;
    },
    [busy, projectId, refresh, syncProject, snapshot.validated],
  );

  /** Opens a typed diff tab and lets the Runtime own snapshot resolution. */
  const openDiff = useCallback(
    (change: GitFileChange) => {
      const source: GitDiffSource =
        change.area === 'committed' && target
          ? {
              kind: 'committed',
              target,
              path: change.path,
              ...(change.previousPath ? { previousPath: change.previousPath } : {}),
            }
          : {
              kind: 'status',
              area: change.area as 'conflict' | 'staged' | 'unstaged' | 'untracked',
              path: change.path,
              ...(change.previousPath ? { previousPath: change.previousPath } : {}),
            };
      void openGitDiff(source, change.path);
    },
    [openGitDiff, target],
  );

  const allEntries = useMemo(
    () => [...(activeCompare?.entries ?? []), ...(status?.entries ?? [])],
    [activeCompare?.entries, status?.entries],
  );
  const rows = useMemo(
    () =>
      projectSourceControlRows(
        allEntries,
        preferences?.viewMode ?? 'tree',
        collapsedBranchPaths,
        collapsedChangeAreas,
      ),
    [allEntries, collapsedBranchPaths, collapsedChangeAreas, preferences?.viewMode],
  );

  const previousChangeProjection = useRef<
    { workspaceId: WorkspaceId; entries: typeof allEntries; rows: typeof rows } | undefined
  >(undefined);
  useLayoutEffect(() => {
    if (!snapshot.validated || !preferences) return;
    const previous = previousChangeProjection.current;
    previousChangeProjection.current = { workspaceId, entries: allEntries, rows };
    if (!previous || previous.workspaceId !== workspaceId || previous.entries === allEntries)
      return;
    const next = reconcileSourceControlDisclosure(
      previous.rows,
      allEntries,
      collapsedBranchPaths,
      collapsedChangeAreas,
    );
    if (!next) return;
    collapsedChangeAreasRef.current = next.areas;
    setCollapsedChangeAreas(next.areas);
    void setPreferences({
      ...preferences,
      collapsedChangeAreas: CHANGE_AREA_ORDER.filter((area) => next.areas.has(area)),
      collapsedBranchPaths: [...next.paths],
    });
  }, [
    allEntries,
    rows,
    workspaceId,
    snapshot.validated,
    preferences,
    collapsedBranchPaths,
    collapsedChangeAreas,
    setPreferences,
  ]);

  const animateChangeRows = useCallback(
    (scrollViewport: HTMLDivElement) => {
      const previousTops = previousChangeRowTopsRef.current;
      previousChangeRowTopsRef.current = undefined;
      if (!previousTops?.size) {
        // A data refresh or resize may rebind physical slots during an active transition.
        // Settle it before a recycled slot can carry another logical row's presentation.
        if (closingAreas.size > 0 || openingAreas.size > 0) {
          for (const animation of areaLayoutAnimationsRef.current) animation.finish();
        }
        if (closingAreas.size === 0 && openingAreas.size === 0) {
          for (const animation of areaLayoutAnimationsRef.current) animation.cancel();
          areaLayoutAnimationsRef.current = [];
        }
        return;
      }
      const viewport = changesViewportRef.current;
      if (!viewport) return;

      for (const animation of areaLayoutAnimationsRef.current) animation.cancel();
      const closingOffsets = getClosingChangeRowOffsets(rows, closingAreas, CHANGE_ROW_HEIGHT, {
        scrollTop: scrollViewport.scrollTop,
        height: scrollViewport.clientHeight,
      });
      const rowById = new Map(rows.map((row) => [row.id, row]));
      // Measure all final positions before any animation writes affect sibling measurements.
      const measurements = [
        ...viewport.querySelectorAll<HTMLElement>('[data-change-row-id]:not([hidden])'),
      ].map((element) => {
        const id = element.dataset.changeRowId ?? '';
        return {
          element,
          row: rowById.get(id),
          previous: previousTops.get(id),
          top: element.getBoundingClientRect().top,
          offset: closingOffsets.get(id) ?? 0,
          label: element.querySelector<HTMLElement>('[data-slot="source-control-tree-item"]'),
        };
      });
      const animations: Animation[] = [];
      if (
        closingAreas.size > 0 &&
        !isClosingChangeViewportCovered(
          rows,
          closingOffsets,
          new Set(measurements.map(({ element }) => element.dataset.changeRowId ?? '')),
          CHANGE_ROW_HEIGHT,
          { scrollTop: scrollViewport.scrollTop, height: scrollViewport.clientHeight },
        )
      ) {
        // Rebind the final virtual range immediately instead of animating a partially empty viewport.
        areaLayoutAnimationsRef.current = [];
        const nextCollapsed = new Set(collapsedChangeAreasRef.current);
        for (const area of closingAreas) nextCollapsed.add(area);
        collapsedChangeAreasRef.current = nextCollapsed;
        setCollapsedChangeAreas(nextCollapsed);
        setClosingAreas(new Set());
        setOpeningAreas(new Set());
        persistCollapsedChangeAreas(nextCollapsed);
        return;
      }
      const options: KeyframeAnimationOptions = {
        duration: CHANGE_AREA_DURATION_MS,
        easing: EASE_STANDARD_CSS,
        fill: 'both',
      };
      const reduceMotion = window.matchMedia('(prefers-reduced-motion: reduce)').matches;
      if (!reduceMotion && viewport.dataset.scrolling !== 'true') {
        for (const { element, row, previous, top, offset, label } of measurements) {
          if (previous && Math.abs(previous.top - top - offset) >= 0.5) {
            animations.push(
              element.animate(
                [{ translate: `0 ${previous.top - top}px` }, { translate: `0 ${offset}px` }],
                options,
              ),
            );
          }
          if (!row || row.kind === 'area' || !label) continue;
          const closing = closingAreas.has(row.area);
          if (!closing && !openingAreas.has(row.area)) continue;
          animations.push(
            label.animate(
              [
                {
                  opacity: previous?.opacity ?? '0',
                  transform: previous?.transform ?? 'translateX(-4px)',
                },
                {
                  opacity: closing ? '0' : '1',
                  transform: closing ? 'translateX(-4px)' : 'none',
                },
              ],
              options,
            ),
          );
        }
        // A shared start time keeps opacity and all translations at the same progress.
        const startTime = document.timeline.currentTime;
        if (startTime !== null) for (const animation of animations) animation.startTime = startTime;
      }
      areaLayoutAnimationsRef.current = animations;
      void Promise.allSettled(animations.map((animation) => animation.finished)).then(() => {
        if (areaLayoutAnimationsRef.current !== animations) return;
        // Capture settled visual positions before removing exiting rows from the scroll model.
        captureChangeRowLayout();
        const nextCollapsed = new Set(collapsedChangeAreasRef.current);
        for (const area of closingAreas) nextCollapsed.add(area);
        collapsedChangeAreasRef.current = nextCollapsed;
        if (closingAreas.size > 0) {
          setCollapsedChangeAreas(nextCollapsed);
          persistCollapsedChangeAreas(nextCollapsed);
        }
        setClosingAreas(new Set());
        setOpeningAreas(new Set());
        // With no exiting rows, final styles are already the normal row styles.
        if (closingAreas.size === 0) {
          for (const animation of animations) animation.cancel();
          areaLayoutAnimationsRef.current = [];
          previousChangeRowTopsRef.current = undefined;
        }
      });
    },
    [rows, closingAreas, openingAreas, captureChangeRowLayout, persistCollapsedChangeAreas],
  );

  const rowById = useMemo(() => new Map(rows.map((row) => [row.id, row])), [rows]);
  const rowLabels = useMemo(
    () => ({
      areas: {
        conflict: t('sourceControl.area.conflict'),
        committed: t('sourceControl.area.committed'),
        staged: t('sourceControl.area.staged'),
        unstaged: t('sourceControl.area.unstaged'),
        untracked: t('sourceControl.area.untracked'),
      },
      delete: t('sourceControl.deleteUntracked'),
      discard: t('sourceControl.discardChanges'),
      discardAll: t('sourceControl.discardAllChanges'),
      stage: t('sourceControl.stageChanges'),
      stageAll: t('sourceControl.stageAllChanges'),
      unstage: t('sourceControl.unstageChanges'),
    }),
    [t],
  );
  const rowAdapter = useSourceControlRowAdapter({
    busy: busy || !snapshot.validated,
    closingAreas,
    formatNumber,
    labels: rowLabels,
  });

  /** Delegates recycled row interactions without attaching handlers to every physical slot. */
  const handleChangesClick = useCallback(
    (event: ReactMouseEvent<HTMLDivElement>): void => {
      const targetElement = event.target instanceof Element ? event.target : null;
      const rowElement = targetElement?.closest<HTMLElement>('[data-change-row-id]:not([hidden])');
      const row = rowElement ? rowById.get(rowElement.dataset.changeRowId ?? '') : undefined;
      if (!row) return;

      const action =
        targetElement?.closest<HTMLElement>('[data-change-action]')?.dataset.changeAction;
      if (action) {
        event.stopPropagation();
        if (busy) return;
        if (action === 'stage' || action === 'unstage') {
          const paths = row.actions[action];
          if (paths.length)
            void mutate(() =>
              changeSourceControlPaths(window.hearth.git, { workspaceId, action, paths }),
            );
          return;
        }
        if (action === 'delete' || action === 'discard') {
          const paths = row.actions.discard;
          if (paths.length)
            setDestructiveRequest({
              kind: 'discard',
              label:
                row.kind === 'file' ? row.path : `${row.label} (${formatNumber(row.fileCount)})`,
              area: row.area,
              paths,
            });
          return;
        }
      }

      if (row.kind === 'area') toggleChangeArea(row.area);
      else if (row.kind === 'directory') toggleFolder(row.collapseKeys, row.expanded);
      else if (row.kind === 'file' && row.change) openDiff(row.change);
    },
    [busy, formatNumber, mutate, openDiff, rowById, toggleChangeArea, toggleFolder, workspaceId],
  );

  const historyDateInvalid =
    historyDatePreset === 'custom' &&
    Boolean(historyCustomAfter && historyCustomBefore && historyCustomAfter > historyCustomBefore);

  /** Loads the next stable filtered history page and rejects stale query completions. */
  const loadHistory = useCallback(
    (reset = false): boolean => {
      // Use reactive scope state to retry initial loading when refresh supplies both immutable heads.
      const hasHistory =
        historyScope?.mode === 'all'
          ? Boolean(historyContext?.refs.length)
          : Boolean(historyScope?.heads.length);
      const currentData = data.getSnapshot();
      if (
        !active ||
        !commitsExpanded ||
        currentData.stale.has('history') ||
        currentData.errors.historyContext ||
        ['branches', 'remotes', 'historyContext'].some((area) =>
          currentData.pending.has(area as 'branches' | 'remotes' | 'historyContext'),
        )
      )
        return false;
      if (
        !historyScope ||
        !hasHistory ||
        historyDateInvalid ||
        historyLoading ||
        (!reset && historyCursor === null)
      )
        return false;
      const generation = reset
        ? ++historyRequestGeneration.current
        : historyRequestGeneration.current;
      setHistoryLoading(true);
      void data
        .history(historyScope, historyFilter, reset ? undefined : (historyCursor ?? undefined))
        .then((page) => {
          if (
            generation !== historyRequestGeneration.current ||
            data.getSnapshot().stale.has('history') ||
            !historyScopesEqual(page.snapshotScope, historyScopeRef.current)
          )
            return;
          setHistory((current) =>
            reset
              ? page.items
              : [
                  ...current,
                  ...page.items.filter(
                    (item) => !current.some((existing) => existing.id === item.id),
                  ),
                ],
          );
          setHistoryCursor(page.nextCursor);
        })
        .catch((reason) => {
          if (
            generation === historyRequestGeneration.current &&
            !data.getSnapshot().stale.has('history')
          ) {
            const message = reason instanceof Error ? reason.message : String(reason);
            if (/history range changed|INVALID_GIT_HISTORY_SCOPE/.test(message)) void refresh();
            else setHistoryError(message);
          }
        })
        .finally(() => {
          if (generation === historyRequestGeneration.current) setHistoryLoading(false);
        });
      return true;
    },
    [
      active,
      commitsExpanded,
      historyContext?.refs.length,
      historyCursor,
      historyDateInvalid,
      historyFilter,
      historyLoading,
      historyScope,
      refresh,
      data,
    ],
  );

  /** Requests the next history page from automatic proximity detection or the sentinel fallback. */
  const loadMoreHistory = useCallback((): void => {
    loadHistory();
  }, [loadHistory]);

  /** Automatically requests each opaque cursor at most once when it enters the prefetch window. */
  const autoLoadMoreHistory = useCallback((): void => {
    if (!shouldAutoLoadHistoryCursor(historyCursor, lastAutoLoadedHistoryCursorRef.current)) return;
    if (loadHistory()) lastAutoLoadedHistoryCursorRef.current = historyCursor;
  }, [historyCursor, loadHistory]);

  useEffect(() => {
    if (
      commitsExpanded &&
      !historyError &&
      !snapshot.pending.has('historyContext') &&
      !historyStale &&
      historyCursor === undefined
    )
      loadHistory(true);
  }, [commitsExpanded, historyCursor, loadHistory, historyError, historyStale, snapshot.pending]);

  /** Loads and caches canonical authors only when the filter popover is opened. */
  const loadHistoryAuthors = useCallback(() => {
    const scope = historyScopeRef.current;
    const scopeKey = getHistoryScopeKey(scope);
    if (!scope || historyAuthorsLoading || historyAuthorsScopeKeyRef.current === scopeKey) return;
    const generation = ++historyAuthorsRequestGeneration.current;
    historyAuthorsScopeKeyRef.current = scopeKey;
    setHistoryAuthorsLoading(true);
    void window.hearth.git
      .historyAuthors(workspaceId, scope)
      .then((result) => {
        if (
          generation === historyAuthorsRequestGeneration.current &&
          !data.getSnapshot().stale.has('history') &&
          historyScopesEqual(historyScopeRef.current, result.snapshotScope)
        ) {
          setHistoryAuthors(result.authors);
        }
      })
      .catch((reason) => {
        if (generation === historyAuthorsRequestGeneration.current) {
          historyAuthorsScopeKeyRef.current = undefined;
          toast.error(errorMessage(reason));
        }
      })
      .finally(() => {
        if (generation === historyAuthorsRequestGeneration.current) setHistoryAuthorsLoading(false);
      });
  }, [data, historyAuthorsLoading, workspaceId]);

  /** Lazily loads one commit's files once and keeps expansion independent from the Git page cursor. */
  const toggleHistoryCommit = useCallback(
    (commit: string): void => {
      const willExpand = !expandedHistoryCommits.has(commit);
      setExpandedHistoryCommits((current) => {
        const next = new Set(current);
        if (willExpand) next.add(commit);
        else next.delete(commit);
        return next;
      });
      if (!willExpand || historyFiles[commit] || historyFilesLoading.has(commit)) return;
      setHistoryFilesLoading((current) => new Set(current).add(commit));
      const snapshotScopeKey = getHistoryScopeKey(historyScopeRef.current);
      void window.hearth.git
        .commitFiles(workspaceId, commit)
        .then((files) => {
          if (
            !data.getSnapshot().stale.has('history') &&
            getHistoryScopeKey(historyScopeRef.current) === snapshotScopeKey
          ) {
            setHistoryFiles((current) => ({ ...current, [commit]: files }));
          }
        })
        .catch((reason) => toast.error(errorMessage(reason)))
        .finally(() => {
          setHistoryFilesLoading((current) => {
            const next = new Set(current);
            next.delete(commit);
            return next;
          });
        });
    },
    [data, expandedHistoryCommits, historyFiles, historyFilesLoading, workspaceId],
  );

  const historyGraphRows = useMemo(
    () =>
      projectHistoryGraphPage(
        history,
        EMPTY_HISTORY_GRAPH_STATE,
        historyIsFiltered,
        historyScope
          ? {
              currentHead: historyScope.current?.revision,
              currentRef: historyScope.current?.fullName,
              upstreamHead: historyScope.upstream?.revision,
              upstreamRef: historyScope.upstream?.fullName,
              baseHead: historyScope.base?.revision,
              baseRef: historyScope.base?.fullName,
              comparisonHead: historyScope.comparison?.revision,
              comparisonRef: historyScope.comparison?.fullName,
              selectedRefs:
                historyScope.mode === 'all'
                  ? historyContext?.refs.map((ref) => ref.fullName)
                  : historyScope.heads.map((ref) => ref.fullName),
            }
          : undefined,
      ).rows,
    [history, historyContext?.refs, historyIsFiltered, historyScope],
  );

  const historyDisplayRows = useMemo<HistoryVirtualRow[]>(() => {
    const displayRows: HistoryVirtualRow[] = [];
    const currentHead = historyScope?.current?.revision;
    const currentInRange = Boolean(
      currentHead &&
      (historyScope?.mode === 'all' ||
        historyScope?.heads.some((ref) => ref.revision === currentHead)),
    );
    const divergence = historyContext?.divergence;
    const divergenceColor =
      historyScope?.mode === 'comparison' ? ('comparison' as const) : ('upstream' as const);
    /** Appends working-tree rows on the lane that connects them to the current HEAD. */
    const appendWorktreeRows = (lanes: readonly HistoryGraphLane[]): void => {
      if (!status?.entries.length || !currentInRange) return;
      displayRows.push({
        key: 'boundary:worktree',
        kind: 'boundary',
        boundary: 'worktree',
        label: t('sourceControl.historyWorktreeChanges'),
        detail: formatNumber(status.entries.length),
        lanes,
        color: 'current',
        startsGraph: displayRows.length === 0,
      });
      if (worktreeHistoryExpanded) {
        if ((preferences?.historyViewMode ?? 'tree') === 'tree') {
          for (const row of projectHistoryFileRows(
            status.entries,
            'tree',
            WORKTREE_HISTORY_SCOPE,
            collapsedHistoryPaths,
          )) {
            if (row.kind === 'directory') {
              displayRows.push({ ...row, key: row.id, lanes });
            } else {
              displayRows.push({
                key: row.id,
                kind: 'file',
                path: row.path,
                label: row.label,
                secondaryLabel: row.secondaryLabel,
                depth: row.depth,
                treeView: true,
                ...(row.file.previousPath ? { previousPath: row.file.previousPath } : {}),
                status: row.file.status,
                ...(row.file.area ? { area: row.file.area } : {}),
                lanes,
              });
            }
          }
        } else {
          for (const entry of status.entries) {
            displayRows.push({
              key: `worktree:${entry.area}:${entry.path}`,
              kind: 'file',
              path: entry.path,
              status: entry.status,
              area: entry.area,
              lanes,
            });
          }
        }
      }
    };

    const projectedRows = historyGraphRows.map((graph) => ({
      ...graph,
      inputLanes: graph.inputLanes.map((lane) => ({ ...lane })),
      outputLanes: graph.outputLanes.map((lane) => ({ ...lane })),
    }));
    let incomingLanes: readonly HistoryGraphLane[] | undefined;
    if (!historyIsFiltered && divergence?.behind && divergence.mergeBase) {
      const beforeIndex = projectedRows.findLastIndex((graph) =>
        graph.outputLanes.some(
          (lane) => lane.id === divergence.mergeBase && lane.color === divergenceColor,
        ),
      );
      const afterIndex = projectedRows.findIndex((graph) => graph.item.id === divergence.mergeBase);
      const incomingAlreadyMerged =
        beforeIndex !== -1 &&
        projectedRows[beforeIndex]?.item.parentIds.length === 2 &&
        projectedRows[beforeIndex]?.item.parentIds.includes(divergence.mergeBase);
      if (beforeIndex !== -1 && afterIndex !== -1 && !incomingAlreadyMerged) {
        const boundaryId = 'history:incoming';
        const before = projectedRows[beforeIndex];
        if (before) {
          const replaceLane = (lane: HistoryGraphLane): HistoryGraphLane =>
            lane.id === divergence.mergeBase && lane.color === divergenceColor
              ? { ...lane, id: boundaryId }
              : lane;
          before.inputLanes = before.inputLanes.map(replaceLane);
          before.outputLanes = before.outputLanes.map(replaceLane);
          incomingLanes = before.outputLanes;
        }
      }
    }

    for (const graph of projectedRows) {
      if (graph.gapBefore) {
        displayRows.push({
          key: `gap:${graph.item.id}`,
          kind: 'gap',
          label: t('sourceControl.historyHiddenCommits'),
        });
      }
      const isCurrentHead = graph.item.id === currentHead;
      const needsCurrentBoundary =
        !historyIsFiltered &&
        isCurrentHead &&
        (Boolean(status?.entries.length) || Boolean(divergence?.ahead));
      let displayGraph = graph;
      if (needsCurrentBoundary) {
        const currentLaneIndex = graph.inputLanes.findIndex((lane) => lane.id === graph.item.id);
        const inputLanes =
          currentLaneIndex === -1
            ? [...graph.inputLanes, { id: graph.item.id, color: 'current' as const }]
            : graph.inputLanes.map((lane, index) =>
                index === currentLaneIndex ? { ...lane, color: 'current' as const } : lane,
              );
        displayGraph = {
          ...graph,
          inputLanes,
          nodeLane: currentLaneIndex === -1 ? inputLanes.length - 1 : currentLaneIndex,
        };
        appendWorktreeRows(inputLanes);
        if (divergence?.ahead) {
          displayRows.push({
            key: 'boundary:outgoing',
            kind: 'boundary',
            boundary: 'outgoing',
            label: t('sourceControl.historyOutgoingChanges'),
            detail: divergence.ref.name,
            lanes: inputLanes,
            color: 'current',
            startsGraph: displayRows.length === 0,
          });
        }
      }
      if (!historyIsFiltered && incomingLanes && divergence?.mergeBase === graph.item.id) {
        displayRows.push({
          key: `boundary:incoming:${graph.item.id}`,
          kind: 'boundary',
          boundary: 'incoming',
          label: t('sourceControl.historyIncomingChanges'),
          detail: divergence.ref.name,
          lanes: incomingLanes,
          color: divergenceColor,
        });
      }
      displayRows.push({ key: `commit:${graph.item.id}`, kind: 'commit', graph: displayGraph });
      if (expandedHistoryCommits.has(graph.item.id)) {
        const files = historyFiles[graph.item.id] ?? [];
        for (const row of projectHistoryFileRows(
          files,
          preferences?.historyViewMode ?? 'tree',
          graph.item.id,
          collapsedHistoryPaths,
        )) {
          if (row.kind === 'directory') {
            displayRows.push({ ...row, key: row.id, lanes: displayGraph.outputLanes });
          } else {
            displayRows.push({
              key: row.id,
              kind: 'file',
              path: row.path,
              label: row.label,
              secondaryLabel: row.secondaryLabel,
              depth: row.depth,
              treeView: (preferences?.historyViewMode ?? 'tree') === 'tree',
              ...(row.file.previousPath ? { previousPath: row.file.previousPath } : {}),
              status: row.file.status,
              commit: graph.item.id,
              lanes: displayGraph.outputLanes,
            });
          }
        }
        if (historyFilesLoading.has(graph.item.id)) {
          displayRows.push({
            key: `commit-loading:${graph.item.id}`,
            kind: 'gap',
            label: t('sourceControl.historyLoadingFiles'),
          });
        }
      }
    }
    if (historyIsFiltered && history.length === 0 && !historyLoading) {
      displayRows.push({
        key: 'history:no-results',
        kind: 'gap',
        label: t('sourceControl.historyNoResults'),
      });
    }
    if (historyCursor) displayRows.push(HISTORY_LOAD_MORE_ROW);
    return displayRows;
  }, [
    expandedHistoryCommits,
    collapsedHistoryPaths,
    formatNumber,
    history,
    historyFiles,
    historyFilesLoading,
    historyGraphRows,
    historyContext?.divergence,
    historyIsFiltered,
    historyLoading,
    historyCursor,
    historyScope,
    preferences?.historyViewMode,
    status?.entries,
    t,
    worktreeHistoryExpanded,
  ]);

  /** Routes virtual graph rows to expansion or typed diff actions. */
  const toggleHistoryRow = useCallback(
    (row: CommitHistoryDisplayRow): void => {
      if (row.kind === 'commit') toggleHistoryCommit(row.graph.item.id);
      if (row.kind === 'directory') {
        setCollapsedHistoryPaths((current) => {
          const next = new Set(current);
          for (const key of row.collapseKeys) next.delete(key);
          const canonicalKey = row.collapseKeys.at(-1);
          if (row.expanded && canonicalKey) next.add(canonicalKey);
          return next;
        });
      }
      if (row.kind === 'boundary' && row.boundary === 'worktree')
        setWorktreeHistoryExpanded((current) => !current);
    },
    [toggleHistoryCommit],
  );

  /** Opens either a worktree status diff or a commit snapshot file diff. */
  const openHistoryFile = useCallback(
    (row: Extract<CommitHistoryDisplayRow, { kind: 'file' }>): void => {
      if (row.commit) {
        void openGitDiff(
          {
            kind: 'commit',
            commit: row.commit,
            path: row.path,
            ...(row.previousPath ? { previousPath: row.previousPath } : {}),
          },
          row.path,
        );
        return;
      }
      if (row.area && row.area !== 'committed') {
        void openGitDiff(
          {
            kind: 'status',
            area: row.area,
            path: row.path,
            ...(row.previousPath ? { previousPath: row.previousPath } : {}),
          },
          row.path,
        );
      }
    },
    [openGitDiff],
  );

  /** Clears every transient history query control as one user action. */
  const clearHistoryFilters = useCallback((): void => {
    setHistoryQuery('');
    setDebouncedHistoryQuery('');
    setSelectedAuthorEmails([]);
    setHistoryDatePreset('all');
    setHistoryCustomAfter('');
    setHistoryCustomBefore('');
  }, []);

  /** Submits an explicit commit mode and clears composer state only after success. */
  const commit = useCallback(
    (all: boolean, remoteAction?: 'push' | 'sync') => {
      const message = commitMessage.trim();
      if (!message) return;
      void mutate(async () => {
        await commitSourceControlChanges(window.hearth.git, {
          workspaceId,
          message,
          all,
          amend,
          signoff,
          remoteAction,
        });
        setHistory([]);
        setHistoryCursor(undefined);
      });
    },
    [amend, commitMessage, mutate, signoff, workspaceId],
  );

  /** Generates a commit message without replacing the current draft on failure or stale completion. */
  const generateCommitMessage = useCallback(async (): Promise<void> => {
    await generateSourceControlCommitMessage(workspaceId);
  }, [workspaceId]);

  useEffect(() => {
    const error = composerState.error ? consumeSourceControlComposerError(workspaceId) : undefined;
    if (error) toast.error(userErrorMessage(error, 'sourceControl.generateCommitMessageFailed', t));
  }, [composerState.error, t, workspaceId]);

  /** Stops the active Runtime-owned generation while preserving the current commit draft. */
  const cancelCommitMessageGeneration = useCallback(async (): Promise<void> => {
    try {
      await cancelSourceControlCommitMessage(workspaceId);
    } catch (reason) {
      toast.error(userErrorMessage(reason, 'sourceControl.cancelCommitMessageGenerationFailed', t));
    }
  }, [t, workspaceId]);

  /** Stages the complete worktree without constructing one argument per status path. */
  const stageAll = useCallback((): void => {
    void mutate(() => window.hearth.git.change({ workspaceId, action: 'stage-all' }));
  }, [mutate, workspaceId]);

  /** Runs one branch action and refreshes Project worktree metadata when HEAD can change. */
  const runBranch = useCallback(
    (input: GitBranchActionInput) => {
      if (status.operation !== 'none') return Promise.resolve(false);
      if (
        input.action === 'rebase' &&
        status.entries.some((entry) => ['staged', 'unstaged', 'conflict'].includes(entry.area))
      )
        return Promise.resolve(false);
      return mutate(
        () => window.hearth.git.branch(input),
        ['switch', 'create', 'rename', 'checkout-tracking'].includes(input.action),
      );
    },
    [mutate, status.operation, status.entries],
  );

  /** Runs one remote action without silently adding stash or reset behavior. */
  const runRemote = (
    action: 'fetch' | 'pull' | 'fast-forward' | 'push' | 'force-push' | 'sync' | 'publish',
  ) => {
    if (busy || !snapshot.validated || (action !== 'fetch' && status.operation !== 'none')) return;
    if (action === 'publish' && remotes.length !== 1) {
      setPublishRemote('');
      setPublishDialogOpen(true);
      return;
    }
    const input = {
      workspaceId,
      action,
      ...(action === 'publish' ? { remote: remotes[0]!.name } : {}),
    };
    if (['fetch', 'pull', 'fast-forward', 'sync'].includes(action)) void runRemoteInput(input);
    else void mutate(() => window.hearth.git.remote(input));
  };

  /** Reports per-remote fetch failures while retaining successfully written configuration. */
  const runRemoteInput = async (input: GitRemoteActionInput): Promise<boolean> => {
    if (
      busy ||
      !snapshot.validated ||
      (!['fetch', 'fetch-all'].includes(input.action) && status.operation !== 'none')
    )
      return false;
    if (['fetch', 'fetch-all', 'pull', 'fast-forward', 'sync'].includes(input.action)) {
      let outcome: GitRemoteNotificationResult | undefined;
      let refreshFailed = false;
      try {
        await mutate(async () => {
          try {
            outcome = await window.hearth.git.remoteWithSummary(input);
          } catch (error) {
            outcome = {
              ok: false,
              message: error instanceof Error ? error.message : String(error),
            };
          }
        });
      } catch {
        refreshFailed = true;
      }
      if (!outcome) return false;
      const errors = data.getSnapshot().errors;
      refreshFailed ||= Boolean(errors.status || errors.branches || errors.remotes);
      const notice = remoteNotification(
        input.action as GitRemoteSummary['action'],
        outcome,
        t,
        refreshFailed,
        i18n.language,
      );
      toast[notice.type](notice.title, {
        description: notice.description,
        duration: notice.duration,
      });
      return outcome.ok;
    }
    return mutate(async () => {
      const result = await window.hearth.git.remote(input);
      const change = result.remoteChange;
      if (change)
        useAppStore.setState((state) => {
          const workspaceSessions = { ...state.workspaceSessions };
          for (const id of change.workspaceIds) {
            const session = workspaceSessions[id];
            if (session)
              workspaceSessions[id] = {
                ...session,
                sidebar: {
                  ...session.sidebar,
                  sourceControl: remapGitRemotePreferences(
                    session.sidebar.sourceControl,
                    change.refs,
                  ),
                },
              };
          }
          return { workspaceSessions };
        });
      const failures = result.remoteResults?.filter((item) => item.error) ?? [];
      if (failures.length)
        toast.error(
          t(
            input.action === 'add'
              ? 'sourceControl.remoteAddedFetchFailed'
              : 'sourceControl.fetchPartialFailure',
            { remotes: failures.map((item) => item.remote).join(', ') },
          ),
          { description: failures.map((item) => item.error).join('\n') },
        );
    });
  };

  const openTrackingCheckout = (remote: GitRemote, branch: string) => {
    const local = branches.find((item) => item.kind === 'local' && item.name === branch);
    if (local?.checkedOutWorkspaceId && local.checkedOutWorkspaceId !== workspaceId) {
      toast.error(t('sourceControl.checkedOut'));
      return;
    }
    setRemoteDialog({ kind: 'checkout', remote, branch });
  };

  /** Copies one commit field and confirms completion only after the native clipboard write succeeds. */
  const copyCommitText = useCallback((value: string, successMessage: string): void => {
    void window.hearth.clipboard
      .writeText(value)
      .then(() => toast.success(successMessage))
      .catch((reason) => toast.error(errorMessage(reason)));
  }, []);

  /** Opens a prevalidated GitHub commit URL through the existing external-link boundary. */
  const openGitHubCommit = useCallback((url: string): void => {
    void window.hearth.openExternal(url).catch((reason) => toast.error(errorMessage(reason)));
  }, []);

  /** Opens the tag form for the exact immutable commit selected from history. */
  const openCreateTag = useCallback((item: GitHistoryItem): void => {
    setTagDialogCommit(item);
    setTagName('');
    setTagMessage('');
  }, []);

  /** Creates one tag and invalidates history so the new decoration appears immediately. */
  const createTag = useCallback((): void => {
    const commit = tagDialogCommit;
    const name = tagName.trim();
    const message = tagMessage.trim();
    if (!commit || !name) return;
    void mutate(async () => {
      await window.hearth.git.createTag({
        workspaceId,
        name,
        commit: commit.id,
        ...(message ? { message } : {}),
      });
      historyRequestGeneration.current += 1;
      lastAutoLoadedHistoryCursorRef.current = undefined;
      setHistory([]);
      setHistoryCursor(undefined);
      setExpandedHistoryCommits(new Set());
      setHistoryFiles({});
      setHistoryFilesLoading(new Set());
      setTagDialogCommit(undefined);
      setTagName('');
      setTagMessage('');
    });
  }, [mutate, tagDialogCommit, tagMessage, tagName, workspaceId]);

  /** Opens the Changes Context Menu at the lower edge of its icon button. */
  const toggleChangesMenu = useCallback(
    (event: ReactMouseEvent<HTMLButtonElement>): void => {
      if (changesMenuOpen) {
        setChangesMenuOpen(false);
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
    [changesMenuOpen],
  );

  /** Opens the Commits view menu at the lower edge of its icon button. */
  const toggleCommitsMenu = useCallback(
    (event: ReactMouseEvent<HTMLButtonElement>): void => {
      if (commitsMenuOpen) {
        setCommitsMenuOpen(false);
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
    [commitsMenuOpen],
  );

  /** Opens the commit actions Context Menu at the lower edge of its split-button trigger. */
  const toggleCommitActionsMenu = useCallback(
    (event: ReactMouseEvent<HTMLButtonElement>): void => {
      if (commitActionsMenuOpen) {
        setCommitActionsMenuOpen(false);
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
    [commitActionsMenuOpen],
  );

  if (!preferences)
    return (
      <div className="p-4 text-sm text-muted-foreground">{t('sourceControl.unavailable')}</div>
    );
  const currentBranch = snapshot.status ? (status.branch ?? t('sourceControl.detachedHead')) : '…';
  const compareAhead = activeCompare?.ahead ?? 0;
  const compareBehind = activeCompare?.behind ?? 0;
  const compareAdditions = activeCompare?.lineStats?.additions ?? 0;
  const compareDeletions = activeCompare?.lineStats?.deletions ?? 0;
  const hasComparisonLineStats = activeCompare?.lineStats !== undefined;
  const hasComparisonMetrics = Boolean(
    compareAhead || compareBehind || compareAdditions || compareDeletions,
  );
  const showComparisonMetrics = Boolean(
    target && (!activeCompare || !hasComparisonLineStats || hasComparisonMetrics),
  );
  const comparisonTarget = target ?? '';
  const comparisonSeparator = t('sourceControl.comparisonSeparator');
  const comparisonCommitSummary = [
    compareAhead
      ? t('sourceControl.comparisonAhead', { count: formatNumber(compareAhead) })
      : undefined,
    compareBehind
      ? t('sourceControl.comparisonBehind', { count: formatNumber(compareBehind) })
      : undefined,
  ]
    .filter((summary): summary is string => Boolean(summary))
    .join(comparisonSeparator);
  const comparisonLineParts = [
    compareAdditions
      ? t('sourceControl.comparisonAdditions', { count: formatNumber(compareAdditions) })
      : undefined,
    compareDeletions
      ? t('sourceControl.comparisonDeletions', { count: formatNumber(compareDeletions) })
      : undefined,
  ].filter((summary): summary is string => Boolean(summary));
  const comparisonLineSummary = comparisonLineParts.length
    ? t('sourceControl.comparisonLines', { summary: comparisonLineParts.join(comparisonSeparator) })
    : undefined;
  const comparisonTooltipLabel = [
    t('sourceControl.comparisonAgainst', { target: comparisonTarget }),
    comparisonCommitSummary || undefined,
    comparisonLineSummary,
    activeCompare && !hasComparisonLineStats
      ? t('sourceControl.comparisonLinesUnavailable')
      : undefined,
  ]
    .filter((summary): summary is string => Boolean(summary))
    .join(' · ');
  const hasCommitMessage = Boolean(commitMessage.trim());
  const actionPolicy = getSourceControlActionPolicy({
    areas: status.entries.map((entry) => entry.area),
    ahead: status.ahead,
    behind: status.behind,
    hasBranch: Boolean(status.branch),
    hasHead: Boolean(status.head),
    hasMessage: hasCommitMessage,
    hasRemote: remotes.length > 0,
    hasTarget: Boolean(target),
    hasUpstream: Boolean(status.upstream),
    amend,
    busy: busy || !snapshot.validated,
    operation: status.operation,
  });
  const primaryActionLabel =
    actionPolicy.primary.kind === 'stage-all'
      ? t('sourceControl.stageAll')
      : actionPolicy.primary.kind === 'amend'
        ? t('sourceControl.amendCommit')
        : actionPolicy.primary.kind === 'push'
          ? t('sourceControl.push')
          : actionPolicy.primary.kind === 'publish'
            ? t('sourceControl.publishBranch')
            : t('sourceControl.commit');
  const primaryActionIcon =
    actionPolicy.primary.kind === 'stage-all'
      ? Add01Icon
      : actionPolicy.primary.kind === 'amend'
        ? PencilEdit01Icon
        : actionPolicy.primary.kind === 'push'
          ? CloudUploadIcon
          : actionPolicy.primary.kind === 'publish'
            ? CloudPublishIcon
            : GitCommitHorizontalIcon;
  const primaryActionTooltip =
    actionPolicy.primary.kind === 'commit'
      ? t(
          hasCommitMessage
            ? 'sourceControl.commitStagedChanges'
            : 'sourceControl.enterCommitMessageToCommit',
        )
      : primaryActionLabel;
  const hasPersistedSectionHeight = Object.values(preferences.sectionHeights).some(
    (height) => height !== null,
  );

  /** Executes the already-derived primary action without reinterpreting Git state. */
  const runPrimaryAction = (): void => {
    if (actionPolicy.primary.disabled) return;
    if (actionPolicy.primary.kind === 'stage-all') stageAll();
    else if (actionPolicy.primary.kind === 'push') runRemote('push');
    else if (actionPolicy.primary.kind === 'publish') runRemote('publish');
    else commit(false);
  };

  /** Resolves live drag geometry before the durable height for an expanded section. */
  const resolveSectionHeight = (id: SectionId): number | undefined => {
    if (collapsed.has(id)) return undefined;
    const previewHeight = sectionResizePreview[id];
    if (previewHeight !== undefined) return previewHeight;
    return id === 'changes' ? undefined : (preferences.sectionHeights[id] ?? undefined);
  };

  /** Creates the local separator shared by each resizable lower section. */
  const renderSectionResizeHandle = (
    currentId: ResizableSourceControlSectionId,
    previousId: SectionId,
  ): ReactNode => (
    <SourceSectionResizeHandle
      currentId={currentId}
      previousId={previousId}
      currentCollapsed={collapsed.has(currentId)}
      disabled={collapsed.has(previousId) || (collapsed.has(currentId) && previousId === 'changes')}
      label={t('sourceControl.resizeSection', {
        section: t(`sourceControl.${collapsed.has(currentId) ? previousId : currentId}`),
      })}
      onResizeStart={startSectionResize}
      onPreview={previewSectionResize}
      onCommit={commitSectionResize}
    />
  );

  const comparisonMetrics = showComparisonMetrics ? (
    <div className="source-control-summary-metrics flex min-h-5 items-center justify-end whitespace-nowrap text-xs tabular-nums">
      {activeCompare ? (
        <Tooltip>
          <TooltipTrigger asChild>
            <div
              tabIndex={0}
              aria-label={comparisonTooltipLabel}
              className="min-w-0 max-w-full truncate rounded-sm focus-ring-inset"
            >
              {hasComparisonMetrics ? (
                <>
                  {compareAhead || compareBehind ? (
                    <span className="mr-3 inline-flex items-center gap-1.5 align-middle text-muted-foreground">
                      {compareAhead ? (
                        <span className="inline-flex items-center gap-0.5">
                          <HugeiconsIcon
                            icon={ArrowUp02Icon}
                            className="size-3 shrink-0"
                            aria-hidden="true"
                            strokeWidth={2}
                          />
                          {formatNumber(compareAhead)}
                        </span>
                      ) : null}
                      {compareBehind ? (
                        <span className="inline-flex items-center gap-0.5">
                          <HugeiconsIcon
                            icon={ArrowDown02Icon}
                            className="size-3 shrink-0"
                            aria-hidden="true"
                            strokeWidth={2}
                          />
                          {formatNumber(compareBehind)}
                        </span>
                      ) : null}
                    </span>
                  ) : null}
                  {compareAdditions || compareDeletions ? (
                    <span className="inline-flex items-center gap-1.5 align-middle tabular-nums">
                      {compareAdditions ? (
                        <span className="text-git-added">+{formatNumber(compareAdditions)}</span>
                      ) : null}
                      {compareDeletions ? (
                        <span className="text-git-deleted">-{formatNumber(compareDeletions)}</span>
                      ) : null}
                    </span>
                  ) : null}
                </>
              ) : (
                <span className="text-muted-foreground">
                  {t('sourceControl.comparisonUnavailable')}
                </span>
              )}
            </div>
          </TooltipTrigger>
          <TooltipContent
            side="bottom"
            sideOffset={6}
            className="min-w-56 flex-col items-start gap-0.5"
          >
            <div className="font-medium">
              {t('sourceControl.comparisonAgainst', { target: comparisonTarget })}
            </div>
            {comparisonCommitSummary ? <div>{comparisonCommitSummary}</div> : null}
            {comparisonLineSummary ? <div>{comparisonLineSummary}</div> : null}
            {!hasComparisonLineStats ? (
              <div>{t('sourceControl.comparisonLinesUnavailable')}</div>
            ) : null}
          </TooltipContent>
        </Tooltip>
      ) : snapshot.errors.compare ? (
        <span
          className="min-w-0 truncate text-muted-foreground"
          title={userErrorMessage(snapshot.errors.compare, 'userErrors.git', t)}
        >
          {t('sourceControl.comparisonUnavailable')}
        </span>
      ) : (
        <Skeleton className="h-3 w-24" aria-label={t('sourceControl.refreshing')} />
      )}
    </div>
  ) : null;

  return (
    <div className="source-control-panel flex h-full w-full min-h-0 min-w-0 flex-1 self-stretch flex-col overflow-hidden bg-background text-sm">
      <div
        className="source-control-summary shrink-0 border-b px-2"
        data-has-comparison-metrics={showComparisonMetrics}
      >
        <div className="source-control-summary-refs flex min-w-0 items-center gap-2">
          {foregroundRefreshing ? (
            <Spinner className="size-3.5 shrink-0" aria-label={t('sourceControl.refreshing')} />
          ) : null}
          <SourceControlComparisonRefs
            metrics={comparisonMetrics}
            branchLabel={currentBranch}
            branches={branches}
            currentBranch={status.branch}
            value={target}
            loading={snapshot.pending.has('branches') || snapshot.pending.has('remotes')}
            onOpen={refreshTargetBranches}
            onValueChange={setComparisonTarget}
          />
        </div>
      </div>

      {status.operation !== 'none' ? (
        <div className="flex items-center gap-2 bg-destructive/5 px-2 py-2 text-xs">
          <span className="min-w-0 flex-1">
            {t('sourceControl.operationActive', { operation: status.operation })}
          </span>
          {status.operation !== 'unknown' ? (
            <>
              <Button
                disabled={!snapshot.validated || busy}
                size="xs"
                onClick={() =>
                  void mutate(() =>
                    window.hearth.git.recover({
                      workspaceId,
                      operation: status.operation as 'merge',
                      action: 'continue',
                    }),
                  )
                }
              >
                {t('sourceControl.continue')}
              </Button>
              <Button
                disabled={!snapshot.validated || busy}
                size="xs"
                variant="outline"
                onClick={() =>
                  void mutate(() =>
                    window.hearth.git.recover({
                      workspaceId,
                      operation: status.operation as 'merge',
                      action: 'abort',
                    }),
                  )
                }
              >
                {t('sourceControl.abort')}
              </Button>
            </>
          ) : null}
        </div>
      ) : null}

      <div
        ref={sectionsContainerRef}
        data-source-control-sections
        className="flex w-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden"
      >
        <SourceSection
          error={snapshot.errors.status ?? snapshot.errors.compare}
          onRetry={() => void refresh()}
          id="changes"
          title={t('sourceControl.changes')}
          count={snapshot.status ? formatNumber(allEntries.length) : '…'}
          collapsed={collapsed.has('changes')}
          onCollapsedChange={setCollapsed}
          className={cn('min-h-56', hasPersistedSectionHeight ? 'flex-[2_1_0%]' : 'flex-[2_1_45%]')}
          height={resolveSectionHeight('changes')}
          actions={
            <ContextMenu open={changesMenuOpen} onOpenChange={setChangesMenuOpen}>
              <SourceControlTooltip
                content={t('sourceControl.moreActions')}
                open={changesMenuOpen ? false : undefined}
              >
                <ContextMenuTrigger asChild>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    aria-label={t('sourceControl.moreActions')}
                    aria-haspopup="menu"
                    aria-expanded={changesMenuOpen}
                    onClick={toggleChangesMenu}
                  >
                    <HugeiconsIcon
                      icon={MoreHorizontalIcon}
                      data-icon="inline-start"
                      aria-hidden="true"
                    />
                  </Button>
                </ContextMenuTrigger>
              </SourceControlTooltip>
              <ContextMenuContent className="w-48">
                <ContextMenuGroup>
                  <ContextMenuRadioGroup
                    value={preferences.viewMode}
                    onValueChange={(value) => {
                      if (value === 'tree' || value === 'list')
                        void setPreferences({ ...preferences, viewMode: value });
                    }}
                  >
                    <ContextMenuRadioItem value="tree">
                      <HugeiconsIcon icon={FolderTreeIcon} />
                      {t('sourceControl.treeView')}
                    </ContextMenuRadioItem>
                    <ContextMenuRadioItem value="list">
                      <HugeiconsIcon icon={ListIcon} />
                      {t('sourceControl.listView')}
                    </ContextMenuRadioItem>
                  </ContextMenuRadioGroup>
                </ContextMenuGroup>
                <ContextMenuSeparator />
                <ContextMenuGroup>
                  <ContextMenuItem onSelect={() => void refresh(true)}>
                    <HugeiconsIcon icon={Refresh01Icon} className="size-3.5" strokeWidth={2} />
                    {t('common.refresh')}
                  </ContextMenuItem>
                </ContextMenuGroup>
              </ContextMenuContent>
            </ContextMenu>
          }
        >
          {() => (
            <>
              <div className="space-y-2 p-2">
                <SourceControlCommitMessageInput
                  disabled={actionPolicy.composer.disabled}
                  value={commitMessage}
                  placeholder={t('sourceControl.commitPlaceholder')}
                  generating={generatingCommitMessage}
                  canGenerate={
                    commitMessageModelAvailable &&
                    !commitMessage.trim() &&
                    Boolean(status?.entries.some((entry) => entry.area === 'staged'))
                  }
                  generateLabel={t('sourceControl.generateCommitMessage')}
                  cancelGenerationLabel={t('sourceControl.cancelCommitMessageGeneration')}
                  generationUnavailableLabel={t('sourceControl.generateCommitMessageUnavailable')}
                  onChange={(value) => setSourceControlCommitMessage(workspaceId, value)}
                  onGenerate={() => void generateCommitMessage()}
                  onCancelGeneration={() => void cancelCommitMessageGeneration()}
                />
                <ButtonGroup className="w-full">
                  <Tooltip>
                    <TooltipTrigger asChild>
                      <span
                        className="min-w-0 flex-1"
                        tabIndex={actionPolicy.primary.disabled ? 0 : undefined}
                      >
                        <Button
                          variant="outline"
                          size="sm"
                          className="w-full min-w-0 rounded-r-none! disabled:text-muted-foreground disabled:opacity-100"
                          disabled={actionPolicy.primary.disabled}
                          aria-busy={busy}
                          onClick={runPrimaryAction}
                        >
                          {busy ? (
                            <Spinner data-icon="inline-start" />
                          ) : (
                            <HugeiconsIcon
                              icon={primaryActionIcon}
                              data-icon="inline-start"
                              aria-hidden="true"
                            />
                          )}
                          {primaryActionLabel}
                        </Button>
                      </span>
                    </TooltipTrigger>
                    <TooltipContent>{primaryActionTooltip}</TooltipContent>
                  </Tooltip>
                  <ContextMenu open={commitActionsMenuOpen} onOpenChange={setCommitActionsMenuOpen}>
                    <ContextMenuTrigger asChild>
                      <Button
                        variant="outline"
                        size="icon-sm"
                        className="rounded-l-none! border-l-0"
                        aria-label={t('sourceControl.moreActions')}
                        title={t('sourceControl.moreActions')}
                        aria-haspopup="menu"
                        aria-expanded={commitActionsMenuOpen}
                        onClick={toggleCommitActionsMenu}
                      >
                        <HugeiconsIcon icon={ArrowDown01Icon} strokeWidth={2} />
                      </Button>
                    </ContextMenuTrigger>
                    <ContextMenuContent className="w-max max-w-[calc(100vw-1rem)] [&_[data-slot=context-menu-item]]:pr-8">
                      <ContextMenuGroup>
                        <ContextMenuItem
                          disabled={!actionPolicy.menu.commitAll}
                          onSelect={() => commit(true)}
                        >
                          <HugeiconsIcon icon={GitCommitHorizontalIcon} />
                          {t('sourceControl.commitAll')}
                          <SourceControlCommandHint>add -A + commit</SourceControlCommandHint>
                        </ContextMenuItem>
                        <ContextMenuItem
                          disabled={!actionPolicy.menu.commitPush}
                          onSelect={() => commit(false, 'push')}
                        >
                          <HugeiconsIcon icon={CloudUploadIcon} />
                          {t('sourceControl.commitPush')}
                          <SourceControlCommandHint>commit + push</SourceControlCommandHint>
                        </ContextMenuItem>
                        <ContextMenuItem
                          disabled={!actionPolicy.menu.commitSync}
                          onSelect={() => commit(false, 'sync')}
                        >
                          <HugeiconsIcon icon={CloudSyncIcon} />
                          {t('sourceControl.commitSync')}
                          <SourceControlCommandHint>commit + pull + push</SourceControlCommandHint>
                        </ContextMenuItem>
                      </ContextMenuGroup>
                      <ContextMenuSeparator />
                      <ContextMenuGroup>
                        <ContextMenuCheckboxItem
                          disabled={!actionPolicy.menu.amend}
                          checked={amend}
                          onCheckedChange={(value) => setAmend(value === true)}
                        >
                          <HugeiconsIcon icon={PencilEdit01Icon} />
                          {t('sourceControl.amend')}
                          <SourceControlCommandHint>commit --amend</SourceControlCommandHint>
                        </ContextMenuCheckboxItem>
                        <ContextMenuCheckboxItem
                          disabled={!actionPolicy.menu.signoff}
                          checked={signoff}
                          onCheckedChange={(value) => setSignoff(value === true)}
                        >
                          <HugeiconsIcon icon={SignatureIcon} />
                          {t('sourceControl.signoff')}
                          <SourceControlCommandHint>commit --signoff</SourceControlCommandHint>
                        </ContextMenuCheckboxItem>
                      </ContextMenuGroup>
                      <ContextMenuSeparator />
                      <ContextMenuGroup>
                        <ContextMenuItem
                          disabled={!actionPolicy.menu.push}
                          onSelect={() => runRemote('push')}
                        >
                          <HugeiconsIcon icon={CloudUploadIcon} />
                          {t('sourceControl.push')}
                          <SourceControlCommandHint>push</SourceControlCommandHint>
                        </ContextMenuItem>
                        <ContextMenuItem
                          disabled={!actionPolicy.menu.forcePush}
                          onSelect={() => runRemote('force-push')}
                        >
                          <HugeiconsIcon icon={ArrowUpDoubleIcon} />
                          {t('sourceControl.forcePush')}
                          <SourceControlCommandHint>
                            push --force-with-lease
                          </SourceControlCommandHint>
                        </ContextMenuItem>
                        <ContextMenuItem disabled>
                          <HugeiconsIcon icon={GitPullRequestCreateIcon} />
                          {t('sourceControl.createPr')}
                        </ContextMenuItem>
                        <ContextMenuItem disabled>
                          <HugeiconsIcon icon={GitPullRequestCreateArrowIcon} />
                          {t('sourceControl.pushBeforePr')}
                        </ContextMenuItem>
                      </ContextMenuGroup>
                      <ContextMenuSeparator />
                      <ContextMenuGroup>
                        <ContextMenuItem
                          disabled={!actionPolicy.menu.pull}
                          onSelect={() => runRemote('pull')}
                        >
                          <HugeiconsIcon icon={CloudDownloadIcon} />
                          {t('sourceControl.pull')}
                          <SourceControlCommandHint>pull</SourceControlCommandHint>
                        </ContextMenuItem>
                        <ContextMenuItem
                          disabled={!actionPolicy.menu.fastForward}
                          onSelect={() => runRemote('fast-forward')}
                        >
                          <HugeiconsIcon icon={GitFastForwardIcon} />
                          {t('sourceControl.fastForward')}
                          <SourceControlCommandHint>pull --ff-only</SourceControlCommandHint>
                        </ContextMenuItem>
                        <ContextMenuItem
                          disabled={!actionPolicy.menu.sync}
                          onSelect={() => runRemote('sync')}
                        >
                          <HugeiconsIcon icon={CloudSyncIcon} />
                          {t('sourceControl.sync')}
                          <SourceControlCommandHint>pull + push</SourceControlCommandHint>
                        </ContextMenuItem>
                        <ContextMenuItem
                          disabled={!actionPolicy.menu.rebase}
                          onSelect={() =>
                            target && runBranch({ workspaceId, action: 'rebase', branch: target })
                          }
                        >
                          <HugeiconsIcon icon={GitRebaseIcon} />
                          {t('sourceControl.rebaseFrom', { branch: target ?? '' })}
                          <SourceControlCommandHint>rebase</SourceControlCommandHint>
                        </ContextMenuItem>
                        <ContextMenuItem
                          disabled={!actionPolicy.menu.fetch}
                          onSelect={() => runRemote('fetch')}
                        >
                          <HugeiconsIcon icon={Download04Icon} />
                          {t('sourceControl.fetch')}
                          <SourceControlCommandHint>fetch --prune</SourceControlCommandHint>
                        </ContextMenuItem>
                        <ContextMenuItem
                          disabled={
                            !actionPolicy.branch.enabled ||
                            !status.branch ||
                            !status.head ||
                            !remotes.length
                          }
                          title={
                            !status.branch ? t('sourceControl.localBranchRequired') : undefined
                          }
                          onSelect={() =>
                            setRemoteDialog({
                              kind: 'push-to',
                              branch: status.branch!,
                              hasUpstream: Boolean(status.upstream),
                            })
                          }
                        >
                          <HugeiconsIcon icon={CloudUploadIcon} />
                          {t('sourceControl.pushTo')}
                          <SourceControlCommandHint>push</SourceControlCommandHint>
                        </ContextMenuItem>
                        <ContextMenuItem
                          disabled={!actionPolicy.menu.publish}
                          onSelect={() => runRemote('publish')}
                        >
                          <HugeiconsIcon icon={CloudPublishIcon} />
                          {t('sourceControl.publishBranch')}
                          <SourceControlCommandHint>push --set-upstream</SourceControlCommandHint>
                        </ContextMenuItem>
                      </ContextMenuGroup>
                    </ContextMenuContent>
                  </ContextMenu>
                </ButtonGroup>
              </div>
              {!snapshot.status ? (
                <div className="p-3">
                  <Skeleton className="h-16" />
                </div>
              ) : rows.length ? (
                <VirtualTreeViewport
                  ref={changesViewportRef}
                  adapter={rowAdapter}
                  rows={rows}
                  horizontalScroll={false}
                  rowHeight={CHANGE_ROW_HEIGHT}
                  overscan={CHANGE_TREE_OVERSCAN}
                  lookAhead={CHANGE_TREE_LOOK_AHEAD}
                  role="tree"
                  tabIndex={0}
                  className="min-h-32 min-w-0 flex-1 overflow-hidden p-1 outline-none data-[scrolling=true]:[&_[data-slot=source-control-tree-item]]:animate-none data-[scrolling=true]:[&_[data-slot=source-control-tree-item]]:transition-none"
                  onClick={handleChangesClick}
                  onWheelCapture={finishChangeRowAnimations}
                  onScrollCapture={finishChangeRowAnimations}
                  onRowsBound={animateChangeRows}
                />
              ) : (
                <div className="p-4 text-center text-xs text-muted-foreground">
                  {t('sourceControl.clean')}
                </div>
              )}
            </>
          )}
        </SourceSection>

        <SourceSection
          error={snapshot.errors.historyContext ?? snapshot.errors.count ?? historyError}
          onRetry={() => {
            setHistoryError(undefined);
            if (snapshot.errors.historyContext || snapshot.errors.count) void refresh();
            else void loadHistory(true);
          }}
          id="commits"
          title={t('sourceControl.commits')}
          count={historyTotalCount === undefined ? '…' : formatNumber(historyTotalCount)}
          collapsed={collapsed.has('commits')}
          onCollapsedChange={setCollapsed}
          className="min-h-40 flex-1"
          height={resolveSectionHeight('commits')}
          resizeHandle={renderSectionResizeHandle('commits', 'changes')}
          actions={
            <div className="flex items-center">
              <SourceControlHistoryScope
                disabled={preferences?.historyFollowComparison ?? true}
                filter={preferences?.historyRefFilter ?? { mode: 'auto' }}
                refs={historyContext?.refs ?? []}
                onChange={setHistoryRefFilter}
              />
              <Tooltip>
                <TooltipTrigger asChild>
                  <Toggle
                    size="icon-xs"
                    pressed={preferences?.historyFollowComparison ?? true}
                    aria-label={t('sourceControl.historyFollowComparison')}
                    onPressedChange={setHistoryFollowComparison}
                  >
                    <HugeiconsIcon icon={GitCompareArrowsIcon} aria-hidden="true" />
                  </Toggle>
                </TooltipTrigger>
                <TooltipContent side="top" sideOffset={6}>
                  {target ? (
                    <span className="inline-flex items-center gap-1.5">
                      <span>{t('sourceControl.historyFollowingComparison')}</span>
                      <span className="inline-flex items-center gap-1 rounded-sm bg-primary px-1.5 py-0.5 font-medium text-primary-foreground">
                        <HugeiconsIcon
                          icon={GitBranchIcon}
                          aria-hidden="true"
                          className="size-3"
                          strokeWidth={2}
                        />
                        <span>{target}</span>
                      </span>
                    </span>
                  ) : (
                    t('sourceControl.historyFollowingCurrent')
                  )}
                </TooltipContent>
              </Tooltip>
              <ContextMenu open={commitsMenuOpen} onOpenChange={setCommitsMenuOpen}>
                <SourceControlTooltip
                  content={t('sourceControl.moreActions')}
                  open={commitsMenuOpen ? false : undefined}
                >
                  <ContextMenuTrigger asChild>
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-sm"
                      aria-label={t('sourceControl.moreActions')}
                      aria-haspopup="menu"
                      aria-expanded={commitsMenuOpen}
                      onClick={toggleCommitsMenu}
                    >
                      <HugeiconsIcon
                        icon={MoreHorizontalIcon}
                        data-icon="inline-start"
                        aria-hidden="true"
                      />
                    </Button>
                  </ContextMenuTrigger>
                </SourceControlTooltip>
                <ContextMenuContent className="w-48">
                  <ContextMenuGroup>
                    <ContextMenuRadioGroup
                      value={preferences.historyViewMode}
                      onValueChange={(value) => {
                        if (value === 'tree' || value === 'list')
                          void setPreferences({ ...preferences, historyViewMode: value });
                      }}
                    >
                      <ContextMenuRadioItem value="tree">
                        <HugeiconsIcon icon={FolderTreeIcon} />
                        {t('sourceControl.treeView')}
                      </ContextMenuRadioItem>
                      <ContextMenuRadioItem value="list">
                        <HugeiconsIcon icon={ListIcon} />
                        {t('sourceControl.listView')}
                      </ContextMenuRadioItem>
                    </ContextMenuRadioGroup>
                  </ContextMenuGroup>
                </ContextMenuContent>
              </ContextMenu>
            </div>
          }
        >
          {() => (
            <>
              <SourceControlHistoryFilter
                query={historyQuery}
                onQueryChange={setHistoryQuery}
                authors={historyAuthors}
                authorsLoading={historyAuthorsLoading}
                selectedAuthorEmails={selectedAuthorEmails}
                onSelectedAuthorEmailsChange={setSelectedAuthorEmails}
                datePreset={historyDatePreset}
                onDatePresetChange={setHistoryDatePreset}
                customAfter={historyCustomAfter}
                customBefore={historyCustomBefore}
                onCustomAfterChange={setHistoryCustomAfter}
                onCustomBeforeChange={setHistoryCustomBefore}
                onFilterOpen={loadHistoryAuthors}
                onClear={clearHistoryFilters}
              />
              {!historyContext || (historyLoading && history.length === 0) ? (
                <div className="flex min-h-32 flex-1 items-center justify-center">
                  <Spinner />
                </div>
              ) : historyDisplayRows.length ? (
                <VirtualRows
                  items={historyDisplayRows}
                  estimateSize={32}
                  viewportRef={historyViewportRef}
                  className="source-control-commit-panel min-h-32 min-w-0 flex-1 overflow-x-hidden"
                  onEndReached={historyCursor && !historyLoading ? autoLoadMoreHistory : undefined}
                  render={(row) =>
                    row.kind === 'load-more' ? (
                      <div className="flex h-full items-center justify-center">
                        <Button
                          variant="ghost"
                          size="sm"
                          disabled={historyLoading}
                          onClick={loadMoreHistory}
                        >
                          {historyLoading ? <Spinner data-icon="inline-start" /> : null}
                          {t('sourceControl.loadMore')}
                        </Button>
                      </div>
                    ) : (
                      <CommitHistoryRow
                        row={row}
                        expanded={
                          row.kind === 'commit'
                            ? expandedHistoryCommits.has(row.graph.item.id)
                            : row.kind === 'boundary' &&
                              row.boundary === 'worktree' &&
                              worktreeHistoryExpanded
                        }
                        metrics={historyGraphMetrics}
                        locale={locale}
                        remoteNames={historyRemoteNames}
                        gitHubCommitUrl={
                          row.kind === 'commit'
                            ? getGitHubCommitUrl(remotes, row.graph.item.id)
                            : undefined
                        }
                        onToggle={toggleHistoryRow}
                        onOpenFile={openHistoryFile}
                        onCopyCommitHash={(item) =>
                          copyCommitText(item.id, t('sourceControl.commitHashCopied'))
                        }
                        onCopyCommitMessage={(item) =>
                          copyCommitText(item.subject, t('sourceControl.commitMessageCopied'))
                        }
                        onCreateTag={openCreateTag}
                        onOpenGitHubCommit={openGitHubCommit}
                      />
                    )
                  }
                />
              ) : (
                <Empty className="min-h-32 border-0">
                  <EmptyHeader>
                    <EmptyTitle>{t('sourceControl.historyNoResults')}</EmptyTitle>
                    <EmptyDescription>
                      {t('sourceControl.historyNoResultsDescription')}
                    </EmptyDescription>
                  </EmptyHeader>
                </Empty>
              )}
            </>
          )}
        </SourceSection>

        <SourceSection
          error={snapshot.errors.branches ?? snapshot.errors.divergence}
          onRetry={() => void refresh()}
          id="branches"
          title={t('sourceControl.branches')}
          count={snapshot.branches ? formatNumber(branches.length) : '…'}
          collapsed={collapsed.has('branches')}
          onCollapsedChange={setCollapsed}
          className="min-h-40 flex-1"
          height={resolveSectionHeight('branches')}
          resizeHandle={renderSectionResizeHandle('branches', 'commits')}
          actions={
            <SourceControlTooltip
              content={t(
                status.head ? 'sourceControl.createBranch' : 'sourceControl.firstCommitRequired',
              )}
              disabled={!actionPolicy.branch.enabled || !status.head}
            >
              <Button
                disabled={!actionPolicy.branch.enabled || !status.head}
                variant="ghost"
                size="icon-sm"
                aria-label={t('sourceControl.createBranch')}
                onClick={() => {
                  if (!status.head) return;
                  setBranchDialog({
                    kind: 'create',
                    branch: {
                      name: 'HEAD',
                      fullName: 'HEAD',
                      kind: 'local',
                      current: true,
                      target: status.head,
                      upstream: null,
                      ahead: null,
                      behind: null,
                      subject: '',
                      checkedOutWorkspaceId: null,
                    },
                  });
                  setBranchValue('');
                }}
              >
                <HugeiconsIcon icon={GitBranchPlusIcon} strokeWidth={2} />
              </Button>
            </SourceControlTooltip>
          }
        >
          {() => (
            <>
              {!snapshot.branches ? (
                <div className="p-3">
                  <Skeleton className="h-16" />
                </div>
              ) : null}
              <VirtualRows
                items={branches}
                onVisibleItems={loadVisibleBranchDetails}
                className="min-h-32 flex-1"
                render={(baseBranch) => {
                  const detail = snapshot.divergence.get(baseBranch.fullName);
                  const branch = detail
                    ? { ...baseBranch, ahead: detail.ahead, behind: detail.behind }
                    : baseBranch;
                  return (
                    <ContextMenu>
                      <ContextMenuTrigger asChild>
                        <div className="flex h-full items-center gap-2 rounded-lg px-2 hover:bg-state-hover data-[state=open]:bg-state-hover">
                          <HugeiconsIcon
                            icon={GitBranchIcon}
                            className="size-3.5"
                            strokeWidth={2}
                          />
                          <span
                            className={cn(
                              'min-w-0 flex-1 truncate',
                              branch.current && 'font-medium text-primary',
                            )}
                          >
                            {branch.name}
                          </span>
                          {branch.upstream && branch.ahead === null ? (
                            <span
                              className="text-xs text-muted-foreground"
                              title={
                                detail?.unavailable
                                  ? t('sourceControl.unavailable')
                                  : t('sourceControl.refreshing')
                              }
                            >
                              {detail?.unavailable ? '—' : '…'}
                            </span>
                          ) : null}
                          {(['ahead', 'behind'] as const).map((direction) => {
                            const count = branch[direction];
                            if (!count || !branch.upstream) return null;
                            const label = t(
                              direction === 'ahead'
                                ? 'sourceControl.branchAhead'
                                : 'sourceControl.branchBehind',
                              {
                                count,
                                formattedCount: formatNumber(count),
                                upstream: branch.upstream,
                              },
                            );
                            return (
                              <Tooltip key={direction}>
                                <TooltipTrigger asChild>
                                  <span
                                    role="img"
                                    tabIndex={0}
                                    aria-label={label}
                                    className={cn(
                                      'inline-flex shrink-0 items-center gap-1 rounded-full bg-well px-1.5 py-0.5 text-xs font-medium tabular-nums focus-ring-inset',
                                      direction === 'ahead'
                                        ? 'text-git-added'
                                        : 'text-git-modified',
                                    )}
                                  >
                                    <HugeiconsIcon
                                      icon={direction === 'ahead' ? ArrowUp02Icon : ArrowDown02Icon}
                                      className="size-3.5 shrink-0"
                                      aria-hidden="true"
                                      strokeWidth={2}
                                    />
                                    {formatNumber(count)}
                                  </span>
                                </TooltipTrigger>
                                <TooltipContent side="top" align="end" sideOffset={6}>
                                  <div className="flex flex-col gap-1">
                                    <span>{label}</span>
                                    <span>{t('sourceControl.branchComparisonHint')}</span>
                                  </div>
                                </TooltipContent>
                              </Tooltip>
                            );
                          })}
                          {branch.checkedOutWorkspaceId && !branch.current ? (
                            <Tooltip>
                              <TooltipTrigger asChild>
                                <span
                                  role="img"
                                  tabIndex={0}
                                  aria-label={t('sourceControl.branchInUseDescription')}
                                  className="inline-flex size-6 shrink-0 items-center justify-center rounded-full bg-well text-muted-foreground focus-ring-inset"
                                >
                                  <HugeiconsIcon
                                    icon={FolderLockIcon}
                                    className="size-3.5"
                                    aria-hidden="true"
                                    strokeWidth={2}
                                  />
                                </span>
                              </TooltipTrigger>
                              <TooltipContent side="top" align="end" sideOffset={6}>
                                {t('sourceControl.branchInUseDescription')}
                              </TooltipContent>
                            </Tooltip>
                          ) : null}
                        </div>
                      </ContextMenuTrigger>
                      <ContextMenuContent className="w-52">
                        <ContextMenuItem
                          disabled={
                            !actionPolicy.branch.enabled ||
                            branch.current ||
                            Boolean(branch.checkedOutWorkspaceId)
                          }
                          onSelect={() => {
                            if (branch.kind === 'local')
                              void runBranch({
                                workspaceId,
                                action: 'switch',
                                branch: branch.name,
                              });
                            else {
                              const remote = remotes
                                .toSorted((left, right) => right.name.length - left.name.length)
                                .find((item) =>
                                  branch.fullName.startsWith(`refs/remotes/${item.name}/`),
                                );
                              if (remote)
                                openTrackingCheckout(
                                  remote,
                                  branch.fullName.slice(`refs/remotes/${remote.name}/`.length),
                                );
                            }
                          }}
                        >
                          <HugeiconsIcon icon={ArrowLeftRightIcon} />
                          {t(
                            branch.kind === 'remote'
                              ? 'sourceControl.checkoutTracking'
                              : 'sourceControl.switch',
                          )}
                        </ContextMenuItem>
                        <ContextMenuItem
                          disabled={!actionPolicy.branch.enabled}
                          onSelect={() => {
                            setBranchDialog({ kind: 'create', branch });
                            setBranchValue('');
                          }}
                        >
                          <HugeiconsIcon icon={GitBranchPlusIcon} />
                          {t('sourceControl.createFrom')}
                        </ContextMenuItem>
                        <ContextMenuSeparator />
                        <ContextMenuItem
                          disabled={!actionPolicy.branch.enabled || branch.current}
                          onSelect={() =>
                            runBranch({ workspaceId, action: 'merge', branch: branch.name })
                          }
                        >
                          <HugeiconsIcon icon={GitMergeIcon} />
                          {t('sourceControl.merge')}
                        </ContextMenuItem>
                        <ContextMenuItem
                          disabled={!actionPolicy.branch.rebase || branch.current}
                          onSelect={() =>
                            runBranch({ workspaceId, action: 'rebase', branch: branch.name })
                          }
                        >
                          <HugeiconsIcon icon={GitRebaseIcon} />
                          {t('sourceControl.rebase')}
                        </ContextMenuItem>
                        {branch.kind === 'local' ? (
                          <>
                            <ContextMenuItem
                              disabled={!actionPolicy.branch.enabled || !remotes.length}
                              onSelect={() =>
                                setRemoteDialog({
                                  kind: 'upstream',
                                  branch: branch.fullName.slice('refs/heads/'.length),
                                })
                              }
                            >
                              {t('sourceControl.setUpstream')}
                            </ContextMenuItem>
                            <ContextMenuItem
                              disabled={!actionPolicy.branch.enabled || !branch.upstream}
                              onSelect={() =>
                                void runBranch({
                                  workspaceId,
                                  action: 'unset-upstream',
                                  branch: branch.fullName.slice('refs/heads/'.length),
                                })
                              }
                            >
                              {t('sourceControl.unsetUpstream')}
                            </ContextMenuItem>
                            <ContextMenuSeparator />
                            <ContextMenuItem
                              disabled={!actionPolicy.branch.enabled}
                              onSelect={() => {
                                setBranchDialog({ kind: 'rename', branch });
                                setBranchValue(branch.name);
                              }}
                            >
                              <HugeiconsIcon icon={PencilEdit01Icon} strokeWidth={2} />
                              {t('sourceControl.rename')}
                            </ContextMenuItem>
                            <ContextMenuItem
                              variant="destructive"
                              disabled={
                                !actionPolicy.branch.enabled ||
                                branch.current ||
                                Boolean(branch.checkedOutWorkspaceId)
                              }
                              onSelect={() =>
                                setDestructiveRequest({
                                  kind: 'delete-branch',
                                  label: branch.name,
                                  branch,
                                })
                              }
                            >
                              <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                              {t('common.delete')}
                            </ContextMenuItem>
                          </>
                        ) : null}
                      </ContextMenuContent>
                    </ContextMenu>
                  );
                }}
              />
            </>
          )}
        </SourceSection>

        <SourceSection
          error={snapshot.errors.remotes}
          onRetry={() => void refresh()}
          id="remotes"
          title={t('sourceControl.remotes')}
          count={snapshot.remotes ? formatNumber(remotes.length) : '…'}
          collapsed={collapsed.has('remotes')}
          onCollapsedChange={setCollapsed}
          className="min-h-36 flex-1"
          height={resolveSectionHeight('remotes')}
          resizeHandle={renderSectionResizeHandle('remotes', 'branches')}
          actions={
            <>
              <SourceControlTooltip
                content={t('sourceControl.addRemote')}
                disabled={!actionPolicy.branch.enabled}
              >
                <Button
                  variant="ghost"
                  size="icon-sm"
                  disabled={!actionPolicy.branch.enabled}
                  aria-label={t('sourceControl.addRemote')}

                  onClick={() => setRemoteDialog({ kind: 'add' })}
                >
                  <HugeiconsIcon icon={Add01Icon} strokeWidth={2} />
                </Button>
              </SourceControlTooltip>
              <SourceControlTooltip
                content={t('sourceControl.fetchAll')}
                disabled={!actionPolicy.menu.fetch}
              >
                <Button
                  variant="ghost"
                  size="icon-sm"
                  disabled={!actionPolicy.menu.fetch}
                  aria-label={t('sourceControl.fetchAll')}

                  onClick={() => void runRemoteInput({ workspaceId, action: 'fetch-all' })}
                >
                  <HugeiconsIcon icon={Download04Icon} strokeWidth={2} />
                </Button>
              </SourceControlTooltip>
            </>
          }
        >
          {() => (
            <>
              {!snapshot.remotes ? (
                <div className="p-3">
                  <Skeleton className="h-16" />
                </div>
              ) : null}
              <VirtualRows
                items={remotes.flatMap((remote) => [
                  { remote, branch: null as string | null },
                  ...remote.branches.map((branch) => ({ remote, branch })),
                ])}
                className="min-h-32 flex-1"
                render={(item) => (
                  <ContextMenu>
                    <ContextMenuTrigger asChild>
                      <button
                        type="button"
                        aria-haspopup="menu"
                        aria-label={
                          item.branch ? `${item.remote.name}/${item.branch}` : item.remote.name
                        }
                        className="flex h-full w-full items-center gap-2 rounded-lg px-2 text-left hover:bg-state-hover data-[state=open]:bg-state-hover focus-ring-inset"
                      >
                        {item.branch ? (
                          <>
                            <span className="w-3" />
                            <HugeiconsIcon
                              icon={GitBranchIcon}
                              className="size-3.5 text-muted-foreground"
                              strokeWidth={2}
                            />
                            <span className="truncate">{item.branch}</span>
                          </>
                        ) : (
                          <>
                            <HugeiconsIcon icon={CloudIcon} className="size-3.5" strokeWidth={2} />
                            <span className="truncate font-medium">{item.remote.name}</span>
                            <span className="ms-auto truncate text-xs text-muted-foreground">
                              {item.remote.headBranch}
                            </span>
                          </>
                        )}
                      </button>
                    </ContextMenuTrigger>

                    <ContextMenuContent>
                      <ContextMenuGroup>
                        {item.branch ? (
                          <>
                            <ContextMenuItem
                              disabled={!actionPolicy.branch.enabled || item.branch === 'HEAD'}
                              onSelect={() => openTrackingCheckout(item.remote, item.branch!)}
                            >
                              {t('sourceControl.checkoutTracking')}
                            </ContextMenuItem>
                            <ContextMenuItem
                              variant="destructive"
                              disabled={!actionPolicy.branch.enabled || item.branch === 'HEAD'}
                              onSelect={() =>
                                setRemoteDialog({
                                  kind: 'delete-branch',
                                  remote: item.remote,
                                  branch: item.branch!,
                                })
                              }
                            >
                              {t('sourceControl.deleteRemoteBranch')}
                            </ContextMenuItem>
                          </>
                        ) : (
                          <>
                            <ContextMenuItem
                              disabled={!actionPolicy.menu.fetch}
                              onSelect={() =>
                                void runRemoteInput({
                                  workspaceId,
                                  action: 'fetch',
                                  remote: item.remote.name,
                                })
                              }
                            >
                              {t('sourceControl.fetch')}
                            </ContextMenuItem>
                            <ContextMenuItem
                              disabled={!actionPolicy.branch.enabled}
                              onSelect={() =>
                                setRemoteDialog({ kind: 'edit', remote: item.remote })
                              }
                            >
                              {t('sourceControl.editRemote')}
                            </ContextMenuItem>
                            <ContextMenuItem
                              disabled={!actionPolicy.branch.enabled}
                              onSelect={() =>
                                setRemoteDialog({ kind: 'rename', remote: item.remote })
                              }
                            >
                              {t('sourceControl.renameRemote')}
                            </ContextMenuItem>
                            <ContextMenuItem
                              variant="destructive"
                              disabled={!actionPolicy.branch.enabled}
                              onSelect={() =>
                                setRemoteDialog({ kind: 'remove', remote: item.remote })
                              }
                            >
                              {t('sourceControl.removeRemote')}
                            </ContextMenuItem>
                          </>
                        )}
                      </ContextMenuGroup>
                    </ContextMenuContent>
                  </ContextMenu>
                )}
              />
            </>
          )}
        </SourceSection>
      </div>

      {remoteDialog ? (
        <SourceControlRemoteDialog
          dialog={remoteDialog}
          workspaceId={workspaceId}
          remotes={remotes}
          busy={busy}
          validated={snapshot.validated}
          onClose={() => setRemoteDialog(undefined)}
          runRemote={runRemoteInput}
          runBranch={runBranch}
        />
      ) : null}

      <Dialog open={publishDialogOpen} onOpenChange={(open) => !busy && setPublishDialogOpen(open)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('sourceControl.publishBranch')}</DialogTitle>
            <DialogDescription>{t('sourceControl.publishRemoteDescription')}</DialogDescription>
          </DialogHeader>
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="source-control-publish-remote">
                {t('sourceControl.publishRemote')}
              </FieldLabel>
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button id="source-control-publish-remote" variant="outline" disabled={busy}>
                    {publishRemote || t('sourceControl.selectPublishRemote')}
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent>
                  <DropdownMenuRadioGroup value={publishRemote} onValueChange={setPublishRemote}>
                    {remotes.map((remote) => (
                      <DropdownMenuRadioItem key={remote.name} value={remote.name}>
                        {remote.name}
                      </DropdownMenuRadioItem>
                    ))}
                  </DropdownMenuRadioGroup>
                </DropdownMenuContent>
              </DropdownMenu>
            </Field>
          </FieldGroup>
          <DialogFooter>
            <Button variant="outline" disabled={busy} onClick={() => setPublishDialogOpen(false)}>
              {t('common.cancel')}
            </Button>
            <Button
              disabled={
                !actionPolicy.menu.publish ||
                !remotes.some((remote) => remote.name === publishRemote)
              }
              onClick={async () => {
                const succeeded = await mutate(() =>
                  window.hearth.git.remote({
                    workspaceId,
                    action: 'publish',
                    remote: publishRemote,
                  }),
                );
                if (succeeded) setPublishDialogOpen(false);
              }}
            >
              {t('sourceControl.publishBranch')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog
        open={Boolean(branchDialog)}
        onOpenChange={(open) => !open && !busy && setBranchDialog(undefined)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>
              {branchDialog?.kind === 'create'
                ? t('sourceControl.createBranch')
                : t('sourceControl.renameBranch')}
            </DialogTitle>
            <DialogDescription>
              {branchDialog?.kind === 'create'
                ? t('sourceControl.createBranchDescription', { branch: branchDialog?.branch.name })
                : t('sourceControl.renameBranchDescription')}
            </DialogDescription>
          </DialogHeader>
          <Input
            autoFocus
            disabled={!actionPolicy.branch.enabled}
            value={branchValue}
            onChange={(event) => setBranchValue(event.target.value)}
          />
          <DialogFooter>
            <Button variant="outline" disabled={busy} onClick={() => setBranchDialog(undefined)}>
              {t('common.cancel')}
            </Button>
            <Button
              disabled={!actionPolicy.branch.enabled || !branchValue.trim()}
              onClick={async () => {
                if (!branchDialog) return;
                const value = branchValue.trim();
                const succeeded = await runBranch(
                  branchDialog.kind === 'create'
                    ? {
                        workspaceId,
                        action: 'create',
                        branch: value,
                        startPoint: branchDialog.branch.name,
                      }
                    : {
                        workspaceId,
                        action: 'rename',
                        branch: branchDialog.branch.name,
                        newName: value,
                      },
                );
                if (succeeded) setBranchDialog(undefined);
              }}
            >
              {t('common.confirm')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog
        open={Boolean(tagDialogCommit)}
        onOpenChange={(open) => {
          if (open) return;
          setTagDialogCommit(undefined);
          setTagName('');
          setTagMessage('');
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('sourceControl.createTag')}</DialogTitle>
            <DialogDescription>
              {t('sourceControl.createTagDescription', {
                commit: tagDialogCommit?.id.slice(0, 8) ?? '',
              })}
            </DialogDescription>
          </DialogHeader>
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor={tagNameId}>{t('sourceControl.tagName')}</FieldLabel>
              <Input
                id={tagNameId}
                autoFocus
                disabled={busy}
                value={tagName}
                onChange={(event) => setTagName(event.target.value)}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor={tagMessageId}>{t('sourceControl.tagMessage')}</FieldLabel>
              <Textarea
                id={tagMessageId}
                disabled={busy}
                value={tagMessage}
                onChange={(event) => setTagMessage(event.target.value)}
              />
            </Field>
          </FieldGroup>
          <DialogFooter>
            <Button variant="outline" disabled={busy} onClick={() => setTagDialogCommit(undefined)}>
              {t('common.cancel')}
            </Button>
            <Button disabled={busy || !tagName.trim()} onClick={createTag}>
              {t('sourceControl.createTag')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <AlertDialog
        open={Boolean(destructiveRequest)}
        onOpenChange={(open) => !open && !busy && setDestructiveRequest(undefined)}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {destructiveRequest?.kind === 'discard'
                ? t('sourceControl.discardTitle')
                : t('sourceControl.deleteBranchTitle')}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t('sourceControl.destructiveDescription', { name: destructiveRequest?.label })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy}>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={
                busy ||
                !snapshot.validated ||
                (destructiveRequest?.kind === 'delete-branch' && !actionPolicy.branch.enabled)
              }
              onClick={() => {
                const request = destructiveRequest;
                setDestructiveRequest(undefined);
                if (request?.kind === 'discard' && request.area && request.paths?.length) {
                  const { area, paths } = request;
                  void mutate(() =>
                    changeSourceControlPaths(window.hearth.git, {
                      workspaceId,
                      action: 'discard',
                      paths,
                      area,
                    }),
                  );
                } else if (request?.branch)
                  runBranch({ workspaceId, action: 'delete', branch: request.branch.name });
              }}
            >
              {t('common.confirm')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
