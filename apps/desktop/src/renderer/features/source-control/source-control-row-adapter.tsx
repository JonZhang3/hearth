import {
  Add01Icon,
  ArrowDown01Icon,
  Delete01Icon,
  Folder01Icon,
  FolderOpenIcon,
  MinusSignIcon,
  Undo02Icon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import type { GitFileArea, GitFileStatus } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { useCallback, useInsertionEffect, useMemo, useRef, useState } from 'react';

import type { VirtualTreeRowAdapter } from '../../components/virtual-tree/virtual-tree';
import {
  TREE_DISCLOSURE_COLUMN_WIDTH,
  TREE_LEVEL_INDENT,
  TREE_ROW_INLINE_PADDING,
} from '../../components/virtual-tree/tree-layout';
import { bindFileTypeIcon, ensureFileTypeIconSprite } from '../../components/file-type-icon';
import { useTheme } from '../../theme/theme-provider';
import type { SourceControlTreeRow } from './source-control-tree-model';

const SOURCE_CONTROL_ROW_FONT = '14px ui-sans-serif, system-ui, sans-serif';
const SOURCE_CONTROL_ROW_FIXED_WIDTH = 158;

const STATUS_LABELS: Record<GitFileStatus, string> = {
  added: 'A',
  copied: 'C',
  deleted: 'D',
  modified: 'M',
  renamed: 'R',
  'type-changed': 'T',
  unmerged: 'U',
  unknown: '?',
};

const STATUS_CLASSES: Record<GitFileStatus, string> = {
  added: 'text-git-added',
  copied: 'text-git-renamed',
  deleted: 'text-git-deleted',
  modified: 'text-git-modified',
  renamed: 'text-git-renamed',
  'type-changed': 'text-git-modified',
  unmerged: 'text-git-conflict',
  unknown: 'text-muted-foreground',
};

let textMeasureContext: CanvasRenderingContext2D | null | undefined;
const measuredTextWidths = new Map<string, number>();

export interface SourceControlRowLabels {
  areas: Record<GitFileArea, string>;
  delete: string;
  discard: string;
  discardAll: string;
  stage: string;
  stageAll: string;
  unstage: string;
}

interface SourceControlRowSlot {
  actionDelete: HTMLButtonElement;
  actionDiscard: HTMLButtonElement;
  actionOverlay: HTMLElement;
  actionStage: HTMLButtonElement;
  actionUnstage: HTMLButtonElement;
  additions: HTMLElement;
  chevron: HTMLElement;
  count: HTMLElement;
  deletions: HTMLElement;
  fileIcon: HTMLElement;
  folderClosedIcon: HTMLElement;
  folderOpenIcon: HTMLElement;
  label: HTMLElement;
  name: HTMLElement;
  root: HTMLDivElement;
  secondaryLabel: HTMLElement;
  status: HTMLElement;
}

interface SourceControlRowAdapterOptions {
  busy: boolean;
  closingAreas: ReadonlySet<GitFileArea>;
  formatNumber: (value: number) => string;
  labels: SourceControlRowLabels;
  openingAreas: ReadonlySet<GitFileArea>;
}

/** Measures row labels without querying recycled slot layout. */
function measureLabel(label: string): number {
  const cached = measuredTextWidths.get(label);
  if (cached !== undefined) return cached;
  if (textMeasureContext === undefined) {
    textMeasureContext = document.createElement('canvas').getContext('2d');
    if (textMeasureContext) textMeasureContext.font = SOURCE_CONTROL_ROW_FONT;
  }
  const width = textMeasureContext?.measureText(label).width ?? label.length * 8;
  measuredTextWidths.set(label, width);
  return width;
}

/** Renders one tooltip-enabled action whose row binding is supplied by the adapter. */
function SourceControlRowAction({
  action,
  icon,
  label,
}: {
  action: 'delete' | 'discard' | 'stage' | 'unstage';
  icon: typeof Add01Icon;
  label: string;
}) {
  const buttonRef = useRef<HTMLButtonElement>(null);
  const [tooltipLabel, setTooltipLabel] = useState(label);

  return (
    <Tooltip
      onOpenChange={(open) => {
        // Read the current row binding because virtual slots are recycled.
        if (open) setTooltipLabel(buttonRef.current?.getAttribute('aria-label') ?? label);
      }}
    >
      <TooltipTrigger asChild>
        <Button
          ref={buttonRef}
          type="button"
          variant="ghost"
          size="icon-xs"
          data-change-action={action}
          aria-label={label}
        >
          <HugeiconsIcon
            icon={icon}
            data-icon="inline-start"
            strokeWidth={1.75}
            aria-hidden="true"
          />
        </Button>
      </TooltipTrigger>
      <TooltipContent side="bottom" sideOffset={6}>
        {tooltipLabel}
      </TooltipContent>
    </Tooltip>
  );
}

/** Renders the fixed descendant structure reused by every physical Changes row. */
function renderSourceControlRowSlot(labels: SourceControlRowLabels) {
  return (
    <div
      data-slot="source-control-tree-item"
      className="group relative flex h-8 w-full min-w-0 items-center gap-1 overflow-hidden whitespace-nowrap rounded-md pe-4 text-sm transition-colors hover:bg-accent"
    >
      <span
        data-row-chevron
        className="inline-flex transition-transform duration-[160ms] ease-[cubic-bezier(0.22,1,0.36,1)] motion-reduce:transition-none"
      >
        <HugeiconsIcon
          icon={ArrowDown01Icon}
          strokeWidth={2}
          className="size-4 text-muted-foreground"
        />
      </span>
      <span data-row-folder-closed>
        <HugeiconsIcon
          icon={Folder01Icon}
          strokeWidth={1.6}
          className="size-4 text-muted-foreground"
        />
      </span>
      <span data-row-folder-open>
        <HugeiconsIcon
          icon={FolderOpenIcon}
          strokeWidth={1.6}
          className="size-4 text-muted-foreground"
        />
      </span>
      <span data-row-file className="size-4 shrink-0" />
      <span className="flex min-w-0 flex-1 items-center gap-1">
        <span data-row-name className="min-w-0 truncate" />
        <span data-row-secondary-label className="min-w-0 flex-1 truncate text-muted-foreground" />
      </span>
      <span data-row-count className="shrink-0 text-xs tabular-nums text-muted-foreground" />
      <span data-row-additions className="shrink-0 text-xs tabular-nums text-git-added" />
      <span data-row-deletions className="shrink-0 text-xs tabular-nums text-git-deleted" />
      <span data-row-status className="w-4 shrink-0 text-center text-xs font-medium" />
      <span
        data-row-actions
        className="pointer-events-auto absolute inset-y-0 right-2 flex items-center rounded-r-md bg-accent px-1 opacity-100 transition-opacity can-hover:pointer-events-none can-hover:opacity-0 group-hover:pointer-events-auto group-hover:opacity-100 focus-within:pointer-events-auto focus-within:opacity-100"
      >
        <SourceControlRowAction action="delete" icon={Delete01Icon} label={labels.delete} />
        <SourceControlRowAction action="discard" icon={Undo02Icon} label={labels.discard} />
        <SourceControlRowAction action="stage" icon={Add01Icon} label={labels.stage} />
        <SourceControlRowAction action="unstage" icon={MinusSignIcon} label={labels.unstage} />
      </span>
    </div>
  );
}

/** Resolves fixed slot descendants once so scrolling only mutates retained nodes. */
function connectSourceControlRowSlot(root: HTMLDivElement): SourceControlRowSlot {
  const select = <T extends HTMLElement>(selector: string): T => {
    const element = root.querySelector<T>(selector);
    if (!element) throw new Error(`Missing Source Control row element: ${selector}`);
    return element;
  };
  return {
    root,
    label: select('[data-slot="source-control-tree-item"]'),
    chevron: select('[data-row-chevron]'),
    folderClosedIcon: select('[data-row-folder-closed]'),
    folderOpenIcon: select('[data-row-folder-open]'),
    fileIcon: select('[data-row-file]'),
    name: select('[data-row-name]'),
    secondaryLabel: select('[data-row-secondary-label]'),
    count: select('[data-row-count]'),
    additions: select('[data-row-additions]'),
    deletions: select('[data-row-deletions]'),
    status: select('[data-row-status]'),
    actionOverlay: select('[data-row-actions]'),
    actionDelete: select('[data-change-action="delete"]'),
    actionDiscard: select('[data-change-action="discard"]'),
    actionStage: select('[data-change-action="stage"]'),
    actionUnstage: select('[data-change-action="unstage"]'),
  };
}

/** Applies accessible disabled semantics without disabling Tooltip pointer events. */
function bindAction(
  button: HTMLButtonElement,
  visible: boolean,
  busy: boolean,
  label: string,
): void {
  button.hidden = !visible;
  button.setAttribute('aria-label', label);
  button.setAttribute('aria-disabled', String(busy));
  button.classList.toggle('cursor-not-allowed', busy);
  button.classList.toggle('opacity-50', busy);
}

/** Creates the Source Control adapter while retaining stable viewport callbacks. */
export function useSourceControlRowAdapter({
  busy,
  closingAreas,
  formatNumber,
  labels,
  openingAreas,
}: SourceControlRowAdapterOptions): VirtualTreeRowAdapter<
  SourceControlTreeRow,
  SourceControlRowSlot
> {
  const { resolvedTheme } = useTheme();
  useInsertionEffect(ensureFileTypeIconSprite, []);
  const bindSlot = useCallback(
    (slot: SourceControlRowSlot, row: SourceControlTreeRow, index: number): boolean => {
      const isArea = row.kind === 'area';
      const isDirectory = row.kind === 'directory';
      const isFile = row.kind === 'file';
      const hasSecondaryLabel = row.secondaryLabel.length > 0;
      const isExpandable = isArea || isDirectory;
      const hasGroupSpacing = isArea && index > 0;
      const expanded = row.expanded && !(isArea && closingAreas.has(row.area));
      const change = row.change;
      const hasDelete = row.area === 'untracked' && row.actions.discard.length > 0;
      const hasDiscard = row.area !== 'untracked' && row.actions.discard.length > 0;
      const hasStage = row.actions.stage.length > 0;
      const hasUnstage = row.actions.unstage.length > 0;

      slot.root.dataset.changeRowId = row.id;
      slot.root.setAttribute('role', 'treeitem');
      slot.root.setAttribute('aria-level', String(row.depth + 1));
      slot.root.style.paddingInlineStart = `${row.depth * TREE_LEVEL_INDENT}px`;
      slot.label.style.paddingInlineStart = `${TREE_ROW_INLINE_PADDING + (row.treeView && !isExpandable ? TREE_DISCLOSURE_COLUMN_WIDTH : 0)}px`;
      if (isExpandable) slot.root.setAttribute('aria-expanded', String(expanded));
      else slot.root.removeAttribute('aria-expanded');
      slot.label.classList.toggle('h-8', !hasGroupSpacing);
      slot.label.classList.toggle('h-[30px]', hasGroupSpacing);
      slot.label.classList.toggle('mt-0.5', hasGroupSpacing);
      slot.name.classList.toggle('text-muted-foreground', isArea);
      if (!isArea && openingAreas.has(row.area)) slot.label.dataset.areaMotion = 'opening';
      else if (!isArea && closingAreas.has(row.area)) slot.label.dataset.areaMotion = 'closing';
      else delete slot.label.dataset.areaMotion;
      slot.chevron.hidden = !isExpandable;
      slot.chevron.classList.toggle('-rotate-90', isExpandable && !expanded);
      slot.folderClosedIcon.hidden = !isDirectory || row.expanded;
      slot.folderOpenIcon.hidden = !isDirectory || !row.expanded;
      slot.fileIcon.hidden = !isFile;
      if (isFile)
        bindFileTypeIcon(
          slot.fileIcon,
          row.path || row.label,
          resolvedTheme === 'dark' ? 'dark' : 'light',
        );
      slot.name.textContent = isArea ? (labels.areas[row.area] ?? row.label) : row.label;
      slot.name.title = row.path || slot.name.textContent;
      slot.secondaryLabel.hidden = !hasSecondaryLabel;
      slot.secondaryLabel.textContent = row.secondaryLabel;
      slot.secondaryLabel.title = row.path;
      slot.count.hidden = isFile;
      slot.count.textContent = isFile ? '' : formatNumber(row.fileCount);
      slot.additions.hidden = !isFile || !change?.additions;
      slot.additions.textContent = change?.additions ? `+${formatNumber(change.additions)}` : '';
      slot.deletions.hidden = !isFile || !change?.deletions;
      slot.deletions.textContent = change?.deletions ? `-${formatNumber(change.deletions)}` : '';
      slot.status.hidden = !isFile;
      slot.status.textContent = change ? STATUS_LABELS[change.status] : '';
      slot.status.className = `w-4 shrink-0 text-center text-xs font-medium ${change ? STATUS_CLASSES[change.status] : 'text-muted-foreground'}`;
      slot.actionOverlay.hidden = !hasDelete && !hasDiscard && !hasStage && !hasUnstage;
      bindAction(slot.actionDelete, hasDelete, busy, labels.delete);
      bindAction(
        slot.actionDiscard,
        hasDiscard,
        busy,
        isArea && row.area === 'unstaged' ? labels.discardAll : labels.discard,
      );
      bindAction(
        slot.actionStage,
        hasStage,
        busy,
        isArea && row.area === 'unstaged' ? labels.stageAll : labels.stage,
      );
      bindAction(slot.actionUnstage, hasUnstage, busy, labels.unstage);
      return true;
    },
    [busy, closingAreas, formatNumber, labels, openingAreas, resolvedTheme],
  );

  const getRowWidth = useCallback(
    (row: SourceControlTreeRow): number => {
      const statsWidth =
        (row.change?.additions ? formatNumber(row.change.additions).length * 8 + 12 : 0) +
        (row.change?.deletions ? formatNumber(row.change.deletions).length * 8 + 12 : 0);
      const secondaryLabelWidth = row.secondaryLabel ? measureLabel(row.secondaryLabel) + 4 : 0;
      return (
        Math.ceil(measureLabel(row.label) + secondaryLabelWidth) +
        row.depth * TREE_LEVEL_INDENT +
        (row.treeView && row.kind === 'file' ? TREE_DISCLOSURE_COLUMN_WIDTH : 0) +
        SOURCE_CONTROL_ROW_FIXED_WIDTH +
        statsWidth
      );
    },
    [formatNumber],
  );
  const renderSlot = useCallback(() => renderSourceControlRowSlot(labels), [labels]);

  return useMemo(
    () => ({
      bindSlot,
      connectSlot: connectSourceControlRowSlot,
      getRowKey: (row: SourceControlTreeRow) => row.id,
      getRowWidth,
      renderSlot,
    }),
    [bindSlot, getRowWidth, renderSlot],
  );
}
