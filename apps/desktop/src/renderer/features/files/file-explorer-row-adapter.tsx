import { ArrowDown01Icon, Folder01Icon, FolderOpenIcon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { useCallback, useInsertionEffect, useMemo } from 'react';

import type { VirtualTreeRowAdapter } from '../../components/virtual-tree/virtual-tree';
import { bindFileTypeIcon, ensureFileTypeIconSprite } from '../../components/file-type-icon';
import type { FileExplorerRow } from './file-explorer-tree-model';
import type { FileExplorerGitDecoration } from './file-explorer-git-decoration';

const FILE_NAME_FONT = '14px ui-sans-serif, system-ui, sans-serif';
const TREE_RENAME_INPUT_WIDTH = 128;
/** Accounts for row padding, icons, gaps, and trailing scrollbar clearance. */
const TREE_ROW_FIXED_CONTENT_WIDTH = 68;
const TREE_STATUS_COLUMN_WIDTH = 24;

let textMeasureContext: CanvasRenderingContext2D | null | undefined;
const measuredTextWidths = new Map<string, number>();

interface FileExplorerRowSlot {
  chevron: HTMLElement;
  fileIcon: HTMLElement;
  folderIcon: HTMLElement;
  folderOpenIcon: HTMLElement;
  label: HTMLElement;
  name: HTMLElement;
  root: HTMLDivElement;
  status: HTMLElement;
}

interface FileExplorerRowAdapterOptions {
  contextItemId?: string;
  contextMenuOpen: boolean;
  expandedPaths: ReadonlySet<string>;
  focusedPath?: string;
  gitDecorations: ReadonlyMap<string, FileExplorerGitDecoration>;
  indent: number;
  interactiveRowKey?: string;
  renamingItem?: string;
  theme: 'light' | 'dark';
}

/** Returns a stable DOM id for active-descendant focus semantics. */
export function fileExplorerRowDomId(relativePath: string): string {
  return `file-explorer-row-${encodeURIComponent(relativePath)}`;
}

/** Returns the logical row identity without depending on presentation state. */
function getFileExplorerRowKey(row: FileExplorerRow): string {
  return row.key;
}

/** Measures label text without reading layout from a scrolling row. */
function measureFileName(name: string): number {
  const cached = measuredTextWidths.get(name);
  if (cached !== undefined) return cached;
  if (textMeasureContext === undefined) {
    textMeasureContext = document.createElement('canvas').getContext('2d');
    if (textMeasureContext) textMeasureContext.font = FILE_NAME_FONT;
  }
  const width = textMeasureContext?.measureText(name).width ?? name.length * 8;
  measuredTextWidths.set(name, width);
  return width;
}

/** Calculates row width without reading a mounted row or its scroll extent. */
export function calculateFileExplorerRowWidth(
  row: FileExplorerRow,
  indent: number,
  renamingItem: string | undefined,
  measureName: (name: string) => number = measureFileName,
): number {
  const usesInputWidth =
    row.type === 'create' || (row.type === 'entry' && row.entry.relativePath === renamingItem);
  const nameWidth = usesInputWidth ? TREE_RENAME_INPUT_WIDTH : measureName(row.entry.name);
  return (
    Math.ceil(nameWidth) +
    row.level * indent +
    TREE_ROW_FIXED_CONTENT_WIDTH +
    (row.type === 'entry' ? TREE_STATUS_COLUMN_WIDTH : 0)
  );
}

/** Renders the static display template reused by every physical File Explorer row. */
function renderFileExplorerRowSlot() {
  return (
    <div
      data-slot="tree-item-label"
      className="bg-background hover:bg-accent in-data-[focus=true]:bg-accent in-data-[focus=true]:text-accent-foreground flex h-8 w-max min-w-full items-center gap-1 whitespace-nowrap rounded-md px-2 py-1 text-sm transition-colors not-in-data-[folder=true]:ps-7 [&_svg]:pointer-events-none [&_svg]:shrink-0"
    >
      <span data-pool-chevron>
        <HugeiconsIcon
          icon={ArrowDown01Icon}
          strokeWidth={2}
          className="size-4 text-muted-foreground"
        />
      </span>
      <span data-pool-folder>
        <HugeiconsIcon
          icon={Folder01Icon}
          strokeWidth={1.6}
          className="size-4 text-muted-foreground"
        />
      </span>
      <span data-pool-folder-open>
        <HugeiconsIcon
          icon={FolderOpenIcon}
          strokeWidth={1.6}
          className="size-4 text-muted-foreground"
        />
      </span>
      <span data-pool-file className="size-4 shrink-0" />
      <span data-pool-name className="shrink-0" />
      <span data-pool-status className="ms-auto w-4 shrink-0 text-center text-xs font-medium" />
    </div>
  );
}

/** Resolves the fixed descendants once so scrolling never queries the row DOM. */
function connectFileExplorerRowSlot(root: HTMLDivElement): FileExplorerRowSlot {
  const select = (selector: string): HTMLElement => {
    const element = root.querySelector<HTMLElement>(selector);
    if (!element) throw new Error(`Missing File Explorer row element: ${selector}`);
    return element;
  };
  return {
    root,
    label: select('[data-slot="tree-item-label"]'),
    chevron: select('[data-pool-chevron]'),
    folderIcon: select('[data-pool-folder]'),
    folderOpenIcon: select('[data-pool-folder-open]'),
    fileIcon: select('[data-pool-file]'),
    name: select('[data-pool-name]'),
    status: select('[data-pool-status]'),
  };
}

/** Creates the File Explorer adapter while keeping presentation changes outside the generic viewport. */
export function useFileExplorerRowAdapter(
  options: FileExplorerRowAdapterOptions,
): VirtualTreeRowAdapter<FileExplorerRow, FileExplorerRowSlot> {
  const {
    contextItemId,
    contextMenuOpen,
    expandedPaths,
    focusedPath,
    gitDecorations,
    indent,
    interactiveRowKey,
    renamingItem,
    theme,
  } = options;
  useInsertionEffect(ensureFileTypeIconSprite, []);

  /** Binds one flattened file row to an existing physical slot. */
  const bindSlot = useCallback(
    (slot: FileExplorerRowSlot, row: FileExplorerRow): boolean => {
      if (row.type !== 'entry' || row.key === interactiveRowKey) {
        slot.root.removeAttribute('id');
        slot.root.removeAttribute('data-file-entry-id');
        return false;
      }

      const itemId = row.entry.relativePath;
      const isDirectory = row.entry.kind === 'directory';
      const expanded = isDirectory && expandedPaths.has(itemId);
      const contextActive = contextMenuOpen && contextItemId === itemId;
      slot.root.id = fileExplorerRowDomId(itemId);
      slot.root.dataset.fileEntryId = itemId;
      slot.root.dataset.focus = focusedPath === itemId ? 'true' : '';
      slot.root.dataset.folder = isDirectory ? 'true' : '';
      slot.root.setAttribute('role', 'treeitem');
      slot.root.setAttribute('aria-level', String(row.level + 1));
      if (isDirectory) slot.root.setAttribute('aria-expanded', String(expanded));
      else slot.root.removeAttribute('aria-expanded');
      slot.root.style.paddingInlineStart = `${row.level * indent}px`;
      slot.label.dataset.ignored = row.entry.ignored ? 'true' : '';
      slot.label.classList.toggle('bg-accent', contextActive);
      slot.label.classList.toggle('text-accent-foreground', contextActive);
      slot.label.classList.toggle('text-muted-foreground/60', row.entry.ignored);
      slot.chevron.hidden = !isDirectory;
      slot.chevron.classList.toggle('-rotate-90', isDirectory && !expanded);
      slot.folderIcon.hidden = !isDirectory || expanded;
      slot.folderOpenIcon.hidden = !isDirectory || !expanded;
      slot.fileIcon.hidden = isDirectory;
      if (!isDirectory) bindFileTypeIcon(slot.fileIcon, row.entry.relativePath, theme);
      const decoration = gitDecorations.get(itemId);
      slot.name.textContent = row.entry.name;
      slot.name.className = `shrink-0 ${decoration?.className ?? ''}`;
      slot.status.textContent = decoration?.label ?? '';
      slot.status.className = `ms-auto w-4 shrink-0 text-center text-xs font-medium ${decoration?.className ?? ''}`;
      return true;
    },
    [
      contextItemId,
      contextMenuOpen,
      expandedPaths,
      focusedPath,
      gitDecorations,
      indent,
      interactiveRowKey,
      theme,
    ],
  );

  /** Calculates the horizontal extent, including the active inline editor. */
  const getRowWidth = useCallback(
    (row: FileExplorerRow): number => calculateFileExplorerRowWidth(row, indent, renamingItem),
    [indent, renamingItem],
  );

  return useMemo(
    () => ({
      bindSlot,
      connectSlot: connectFileExplorerRowSlot,
      getRowKey: getFileExplorerRowKey,
      getRowWidth,
      renderSlot: renderFileExplorerRowSlot,
    }),
    [bindSlot, getRowWidth],
  );
}
