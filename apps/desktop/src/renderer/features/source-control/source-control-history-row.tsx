import {
  ArrowDown01Icon,
  CloudIcon,
  Copy01Icon,
  Folder01Icon,
  FolderOpenIcon,
  GitBranchIcon,
  LinkSquare01Icon,
  Tag01Icon,
  Target02Icon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import type { GitFileArea, GitFileStatus, GitHistoryItem, GitHistoryRef } from '@hearth/contracts';
import { Avatar, AvatarFallback, AvatarImage } from '@hearth/ui/components/avatar';
import { Badge } from '@hearth/ui/components/badge';
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuGroup,
  ContextMenuItem,
  ContextMenuSeparator,
  ContextMenuTrigger,
} from '@hearth/ui/components/context-menu';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { cn } from '@hearth/ui/lib/utils';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';

import { FileTypeIcon } from '../../components/file-type-icon';
import {
  getTreeRowContentInset,
  TREE_LEVEL_INDENT,
} from '../../components/virtual-tree/tree-layout';

import { getAuthorInitials, getGitHubAvatarUrl } from './source-control-history-actions';
import type {
  HistoryGraphColor,
  HistoryGraphLane,
  HistoryGraphRow,
} from './source-control-history-graph';
import { getDisplayHistoryRefs, getVisibleHistoryRefLimit } from './source-control-history-refs';

const GRAPH_ROW_HEIGHT = 32;

export type CommitHistoryDisplayRow =
  | { key: string; kind: 'commit'; graph: HistoryGraphRow }
  | {
      key: string;
      kind: 'directory';
      scope: string;
      path: string;
      label: string;
      depth: number;
      fileCount: number;
      expanded: boolean;
      collapseKeys: readonly string[];
      lanes: readonly HistoryGraphLane[];
    }
  | {
      key: string;
      kind: 'file';
      path: string;
      label?: string;
      secondaryLabel?: string;
      depth?: number;
      treeView?: boolean;
      previousPath?: string;
      status: GitFileStatus;
      area?: GitFileArea;
      commit?: string;
      lanes: readonly HistoryGraphLane[];
    }
  | {
      key: string;
      kind: 'boundary';
      boundary: 'worktree' | 'incoming' | 'outgoing';
      label: string;
      detail?: string;
      lanes: readonly HistoryGraphLane[];
      color: HistoryGraphColor;
      startsGraph?: boolean;
    }
  | { key: string; kind: 'gap'; label: string };

interface GraphMetrics {
  laneLimit: number;
  laneWidth: number;
}

interface CommitHistoryRowProps {
  row: CommitHistoryDisplayRow;
  expanded: boolean;
  metrics: GraphMetrics;
  locale: string;
  remoteNames: readonly string[];
  gitHubCommitUrl?: string;
  onToggle: (row: CommitHistoryDisplayRow) => void;
  onOpenFile: (row: Extract<CommitHistoryDisplayRow, { kind: 'file' }>) => void;
  onCopyCommitHash: (item: GitHistoryItem) => void;
  onCopyCommitMessage: (item: GitHistoryItem) => void;
  onCreateTag: (item: GitHistoryItem) => void;
  onOpenGitHubCommit: (url: string) => void;
}

const GRAPH_COLOR_VARIABLES: Record<HistoryGraphColor, string> = {
  current: 'var(--git-graph-current)',
  upstream: 'var(--git-graph-upstream)',
  base: 'var(--git-graph-base)',
  comparison: 'var(--git-graph-comparison)',
  'lane-1': 'var(--git-graph-lane-1)',
  'lane-2': 'var(--git-graph-lane-2)',
  'lane-3': 'var(--git-graph-lane-3)',
  'lane-4': 'var(--git-graph-lane-4)',
  'lane-5': 'var(--git-graph-lane-5)',
};

/** Selects the compact visual identity used inside one branch or tag badge. */
function getHistoryRefIcon(ref: GitHistoryRef) {
  if (ref.isHead) return Target02Icon;
  if (ref.kind === 'remote') return CloudIcon;
  if (ref.kind === 'tag') return Tag01Icon;
  return GitBranchIcon;
}

/** Collapses visual overflow lanes without discarding the complete topology model. */
function visibleLaneIndex(index: number, laneLimit: number): number {
  return Math.min(index, laneLimit - 1);
}

/** Draws the row-local segment of a continuous, responsive Git graph. */
function HistoryGraphSvg({
  graph,
  lanes,
  boundary,
  boundaryColor,
  startsGraph = false,
  gap = false,
  metrics,
}: {
  graph?: HistoryGraphRow;
  lanes?: readonly HistoryGraphLane[];
  boundary?: 'worktree' | 'incoming' | 'outgoing';
  boundaryColor?: HistoryGraphColor;
  startsGraph?: boolean;
  gap?: boolean;
  metrics: GraphMetrics;
}) {
  const inputLanes = graph?.inputLanes ?? lanes ?? [];
  const outputLanes = graph?.outputLanes ?? lanes ?? [];
  const laneCount = Math.max(inputLanes.length, outputLanes.length, 1);
  const visibleCount = Math.min(laneCount, metrics.laneLimit);
  const width = (visibleCount + 1) * metrics.laneWidth;
  const y = GRAPH_ROW_HEIGHT / 2;
  const paths: React.ReactNode[] = [];

  if (gap) {
    const x = metrics.laneWidth;
    paths.push(
      <path
        key="gap"
        d={`M ${x} 0 V ${GRAPH_ROW_HEIGHT}`}
        stroke="var(--git-graph-muted)"
        strokeDasharray="3 3"
      />,
    );
  } else if (graph) {
    inputLanes.forEach((lane, inputIndex) => {
      if (lane.id === graph.item.id) return;
      const matchingOutputIndex = outputLanes.findIndex(
        (candidate) => candidate.id === lane.id && candidate.color === lane.color,
      );
      const outputIndex =
        matchingOutputIndex === -1
          ? outputLanes.findIndex((candidate) => candidate.id === lane.id)
          : matchingOutputIndex;
      if (outputIndex === -1) return;
      const fromX = (visibleLaneIndex(inputIndex, metrics.laneLimit) + 1) * metrics.laneWidth;
      const toX = (visibleLaneIndex(outputIndex, metrics.laneLimit) + 1) * metrics.laneWidth;
      paths.push(
        <path
          key={`lane-${lane.id}-${inputIndex}`}
          d={`M ${fromX} 0 C ${fromX} ${y}, ${toX} ${y}, ${toX} ${GRAPH_ROW_HEIGHT}`}
          stroke={GRAPH_COLOR_VARIABLES[lane.color]}
        />,
      );
    });
    const nodeX = (visibleLaneIndex(graph.nodeLane, metrics.laneLimit) + 1) * metrics.laneWidth;
    inputLanes.forEach((lane, inputIndex) => {
      if (lane.id !== graph.item.id) return;
      const inputX = (visibleLaneIndex(inputIndex, metrics.laneLimit) + 1) * metrics.laneWidth;
      paths.push(
        <path
          key={`node-in-${inputIndex}`}
          d={`M ${inputX} 0 C ${inputX} ${y / 2}, ${nodeX} ${y / 2}, ${nodeX} ${y}`}
          stroke={GRAPH_COLOR_VARIABLES[lane.color]}
        />,
      );
    });
    graph.item.parentIds.forEach((parentId, parentIndex) => {
      const outputIndex = outputLanes.findIndex(
        (lane) => lane.id === parentId && lane.color === graph.nodeColor,
      );
      const fallbackOutputIndex =
        outputIndex === -1 ? outputLanes.findIndex((lane) => lane.id === parentId) : outputIndex;
      if (fallbackOutputIndex === -1) return;
      const outputX =
        (visibleLaneIndex(fallbackOutputIndex, metrics.laneLimit) + 1) * metrics.laneWidth;
      const color = outputLanes[fallbackOutputIndex]?.color ?? graph.nodeColor;
      paths.push(
        <path
          key={`parent-${parentId}-${parentIndex}`}
          d={`M ${nodeX} ${y} C ${nodeX} ${y * 1.5}, ${outputX} ${y * 1.5}, ${outputX} ${GRAPH_ROW_HEIGHT}`}
          stroke={GRAPH_COLOR_VARIABLES[color]}
        />,
      );
    });
  } else {
    outputLanes.forEach((lane, index) => {
      const x = (visibleLaneIndex(index, metrics.laneLimit) + 1) * metrics.laneWidth;
      paths.push(
        <path
          key={`continuation-${lane.id}-${index}`}
          d={`M ${x} ${startsGraph ? y : 0} V ${GRAPH_ROW_HEIGHT}`}
          stroke={GRAPH_COLOR_VARIABLES[lane.color]}
        />,
      );
    });
  }

  const boundaryLane = boundaryColor
    ? Math.max(
        0,
        outputLanes.findIndex((lane) => lane.color === boundaryColor),
      )
    : 0;
  const nodeX = graph
    ? (visibleLaneIndex(graph.nodeLane, metrics.laneLimit) + 1) * metrics.laneWidth
    : (visibleLaneIndex(boundaryLane, metrics.laneLimit) + 1) * metrics.laneWidth;
  const nodeColor = graph
    ? GRAPH_COLOR_VARIABLES[graph.nodeColor]
    : GRAPH_COLOR_VARIABLES[boundaryColor ?? (boundary === 'incoming' ? 'comparison' : 'current')];
  const isMerge = Boolean(graph && graph.item.parentIds.length > 1);

  return (
    <svg
      aria-hidden="true"
      className="shrink-0 overflow-visible"
      width={width}
      height={GRAPH_ROW_HEIGHT}
      viewBox={`0 0 ${width} ${GRAPH_ROW_HEIGHT}`}
    >
      <g
        fill="none"
        strokeLinecap="round"
        strokeLinejoin="round"
        strokeWidth="1.25"
        vectorEffect="non-scaling-stroke"
      >
        {paths}
      </g>
      {graph ? (
        graph.item.refs.some((ref) => ref.isHead) ? (
          <>
            <circle
              cx={nodeX}
              cy={y}
              r="5.5"
              fill={nodeColor}
              stroke="var(--background)"
              strokeWidth="1.5"
              vectorEffect="non-scaling-stroke"
            />
            <circle cx={nodeX} cy={y} r="1.75" fill="var(--background)" />
          </>
        ) : isMerge ? (
          <circle
            cx={nodeX}
            cy={y}
            r="4"
            fill="var(--background)"
            stroke={nodeColor}
            strokeWidth="2"
            vectorEffect="non-scaling-stroke"
          />
        ) : (
          <circle
            cx={nodeX}
            cy={y}
            r="3.5"
            fill={nodeColor}
            stroke="var(--background)"
            strokeWidth="1"
            vectorEffect="non-scaling-stroke"
          />
        )
      ) : boundary ? (
        <circle
          cx={nodeX}
          cy={y}
          r="5"
          fill="var(--background)"
          stroke={nodeColor}
          strokeDasharray="3 2"
          strokeWidth="1.5"
          vectorEffect="non-scaling-stroke"
        />
      ) : null}
    </svg>
  );
}

/** Renders one fixed-height virtual row with responsive metadata priority. */
export function CommitHistoryRow({
  row,
  expanded,
  metrics,
  locale,
  remoteNames,
  gitHubCommitUrl,
  onToggle,
  onOpenFile,
  onCopyCommitHash,
  onCopyCommitMessage,
  onCreateTag,
  onOpenGitHubCommit,
}: CommitHistoryRowProps) {
  const { t } = useTranslation();
  const [tooltipOpen, setTooltipOpen] = useState(false);
  const [contextMenuOpen, setContextMenuOpen] = useState(false);
  if (row.kind === 'gap') {
    return (
      <div className="flex h-full min-w-0 items-center text-muted-foreground">
        <HistoryGraphSvg gap metrics={metrics} />
        <span className="truncate">{row.label}</span>
      </div>
    );
  }
  if (row.kind === 'file') {
    const depth = row.depth ?? 0;
    return (
      <button
        type="button"
        className="flex h-full w-full min-w-0 items-center rounded-full text-left hover:bg-state-hover"
        onClick={() => onOpenFile(row)}
      >
        <HistoryGraphSvg lanes={row.lanes} metrics={metrics} />
        <span
          className={cn(
            'flex min-w-0 flex-1 items-center pe-2',
            row.treeView ? 'gap-1' : 'gap-1.5',
          )}
          style={{
            paddingInlineStart: row.treeView
              ? getTreeRowContentInset(depth, false)
              : depth * TREE_LEVEL_INDENT + 4,
          }}
        >
          <FileTypeIcon path={row.path} className={row.treeView ? 'size-4' : 'size-3.5'} />
          <span className="min-w-0 truncate" title={row.path}>
            {row.label ?? row.path}
          </span>
          {row.secondaryLabel ? (
            <span className="min-w-0 flex-1 truncate text-muted-foreground" title={row.path}>
              {row.secondaryLabel}
            </span>
          ) : (
            <span className="min-w-0 flex-1" />
          )}
          <span className="shrink-0 text-muted-foreground">
            {row.status.slice(0, 1).toUpperCase()}
          </span>
        </span>
      </button>
    );
  }
  if (row.kind === 'directory') {
    return (
      <button
        type="button"
        className="flex h-full w-full min-w-0 items-center rounded-full text-left hover:bg-state-hover"
        aria-expanded={row.expanded}
        onClick={() => onToggle(row)}
      >
        <HistoryGraphSvg lanes={row.lanes} metrics={metrics} />
        <span
          className="flex min-w-0 flex-1 items-center gap-1 pe-2"
          style={{ paddingInlineStart: `${getTreeRowContentInset(row.depth, true)}px` }}
        >
          <HugeiconsIcon
            icon={ArrowDown01Icon}
            aria-hidden="true"
            className={cn(
              'size-4 shrink-0 text-muted-foreground transition-transform',
              !row.expanded && '-rotate-90',
            )}
            strokeWidth={2}
          />
          <HugeiconsIcon
            icon={row.expanded ? FolderOpenIcon : Folder01Icon}
            aria-hidden="true"
            className="size-4 shrink-0 text-muted-foreground"
          />
          <span className="min-w-0 flex-1 truncate" title={row.path}>
            {row.label}
          </span>
          <span className="shrink-0 text-xs tabular-nums text-muted-foreground">
            {row.fileCount}
          </span>
        </span>
      </button>
    );
  }
  if (row.kind === 'boundary') {
    const content = (
      <>
        <HistoryGraphSvg
          lanes={row.lanes}
          boundary={row.boundary}
          boundaryColor={row.color}
          startsGraph={row.startsGraph}
          metrics={metrics}
        />
        <span className="min-w-0 flex-1 truncate">{row.label}</span>
        {row.detail ? (
          <span className="history-row-detail shrink-0 truncate pe-2">{row.detail}</span>
        ) : null}
      </>
    );
    if (row.boundary !== 'worktree') {
      return (
        <div className="flex h-full w-full min-w-0 items-center text-muted-foreground">
          {content}
        </div>
      );
    }
    return (
      <button
        type="button"
        className="flex h-full w-full min-w-0 items-center rounded-full text-left text-muted-foreground hover:bg-state-hover"
        onClick={() => onToggle(row)}
        aria-expanded={expanded}
      >
        {content}
      </button>
    );
  }

  const item: GitHistoryItem = row.graph.item;
  const displayRefs = getDisplayHistoryRefs(
    item.refs.filter((ref) => Object.hasOwn(row.graph.referenceColors, ref.fullName)),
    remoteNames,
  );
  const visibleRefs = displayRefs.slice(0, getVisibleHistoryRefLimit(metrics.laneLimit));
  const hiddenRefCount = displayRefs.length - visibleRefs.length;
  const date = new Intl.DateTimeFormat(locale, {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
  }).format(new Date(item.committedAt));
  const avatarUrl = getGitHubAvatarUrl(item.authorEmail);
  const commitRow = (
    <button
      type="button"
      className={cn(
        'flex h-full w-full min-w-0 items-center rounded-full text-left hover:bg-state-hover',
        contextMenuOpen && 'bg-state-hover',
      )}
      onClick={() => onToggle(row)}
      aria-expanded={expanded}
    >
      <HistoryGraphSvg graph={row.graph} metrics={metrics} />
      <span className="flex min-w-0 flex-1 items-center gap-1 pe-2 ps-0.5">
        <HugeiconsIcon
          icon={ArrowDown01Icon}
          aria-hidden="true"
          className={cn(
            'size-3 shrink-0 text-muted-foreground transition-transform',
            !expanded && '-rotate-90',
          )}
          strokeWidth={2}
        />
        <span className="min-w-0 flex-1 truncate">{item.subject}</span>
        <span className="history-row-author max-w-24 shrink-0 truncate text-muted-foreground">
          {item.author}
        </span>
        <span className="history-row-date shrink-0 text-muted-foreground">{date}</span>
        {visibleRefs.length || hiddenRefCount > 0 ? (
          <span className="history-row-refs flex min-w-0 max-w-[45%] shrink items-center gap-1 overflow-hidden">
            {visibleRefs.map(({ ref }) => {
              const refColor =
                GRAPH_COLOR_VARIABLES[
                  row.graph.referenceColors[ref.fullName] ?? row.graph.nodeColor
                ];
              return (
                <Badge
                  key={ref.fullName}
                  variant="default"
                  className="history-row-ref min-w-0 max-w-28 shrink px-1.5 text-[length:calc(var(--ui-font-size)-2px)]"
                  style={{
                    backgroundColor: refColor,
                    borderColor: refColor,
                    color: 'var(--background)',
                  }}
                  title={ref.name}
                  aria-label={ref.name}
                >
                  <HugeiconsIcon
                    icon={getHistoryRefIcon(ref)}
                    data-icon="inline-start"
                    aria-hidden="true"
                    strokeWidth={2}
                  />
                  <span className="min-w-0 truncate">{ref.name}</span>
                </Badge>
              );
            })}
            {hiddenRefCount > 0 ? (
              <Badge
                variant="secondary"
                className="history-row-ref shrink-0 px-1.5 text-[length:calc(var(--ui-font-size)-2px)] tabular-nums"
              >
                +{hiddenRefCount}
              </Badge>
            ) : null}
          </span>
        ) : null}
      </span>
    </button>
  );

  return (
    <ContextMenu
      open={contextMenuOpen}
      onOpenChange={(open) => {
        setContextMenuOpen(open);
        if (open) setTooltipOpen(false);
      }}
    >
      <Tooltip open={contextMenuOpen ? false : tooltipOpen} onOpenChange={setTooltipOpen}>
        <ContextMenuTrigger asChild>
          <TooltipTrigger asChild>{commitRow}</TooltipTrigger>
        </ContextMenuTrigger>
        <TooltipContent
          side="left"
          sideOffset={2}
          avoidCollisions={false}
          className="max-w-96 select-text whitespace-pre-wrap break-words"
        >
          {`${item.id}\n${item.author} <${item.authorEmail}>\n${date}\n${item.subject}`}
        </TooltipContent>
      </Tooltip>
      <ContextMenuContent className="w-80 max-w-[calc(100vw-1rem)]">
        <div role="presentation" className="relative z-10 min-w-0 px-2.5 py-2">
          <p className="break-words font-medium">{item.subject}</p>
          <div className="mt-1 flex min-w-0 items-center gap-1.5 text-muted-foreground">
            <Avatar size="sm">
              {avatarUrl ? (
                <AvatarImage src={avatarUrl} alt={item.author} referrerPolicy="no-referrer" />
              ) : null}
              <AvatarFallback>{getAuthorInitials(item.author)}</AvatarFallback>
            </Avatar>
            <p className="min-w-0 truncate">
              {item.author} &lt;{item.authorEmail}&gt;
            </p>
          </div>
          <p className="text-muted-foreground">{date}</p>
          <p className="break-all font-mono text-muted-foreground">{item.id}</p>
        </div>
        <ContextMenuSeparator />
        <ContextMenuGroup>
          <ContextMenuItem onSelect={() => onCopyCommitHash(item)}>
            <HugeiconsIcon icon={Copy01Icon} aria-hidden="true" />
            {t('sourceControl.copyCommitHash')}
          </ContextMenuItem>
          <ContextMenuItem onSelect={() => onCopyCommitMessage(item)}>
            <HugeiconsIcon icon={Copy01Icon} aria-hidden="true" />
            {t('sourceControl.copyCommitMessage')}
          </ContextMenuItem>
        </ContextMenuGroup>
        <ContextMenuSeparator />
        <ContextMenuGroup>
          <ContextMenuItem onSelect={() => onCreateTag(item)}>
            <HugeiconsIcon icon={Tag01Icon} aria-hidden="true" />
            {t('sourceControl.createTag')}
          </ContextMenuItem>
          {gitHubCommitUrl ? (
            <ContextMenuItem onSelect={() => onOpenGitHubCommit(gitHubCommitUrl)}>
              <HugeiconsIcon icon={LinkSquare01Icon} aria-hidden="true" />
              {t('sourceControl.openOnGitHub')}
            </ContextMenuItem>
          ) : null}
        </ContextMenuGroup>
      </ContextMenuContent>
    </ContextMenu>
  );
}
