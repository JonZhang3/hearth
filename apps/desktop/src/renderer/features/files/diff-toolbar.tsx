import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { GitDiffSource, GitDiffTab } from '@hearth/contracts';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  MoreHorizontalIcon,
  Search01Icon,
  RefreshIcon,
  TextWrapIcon,
  LayoutTwoColumnIcon,
  LayoutTwoRowIcon,
  UnfoldMoreIcon,
  UnfoldLessIcon,
} from '@hugeicons/core-free-icons';
import {
  ContextMenu,
  ContextMenuTrigger,
  ContextMenuContent,
  ContextMenuGroup,
  ContextMenuCheckboxItem,
  ContextMenuItem,
  ContextMenuSeparator,
} from '@hearth/ui/components/context-menu';
import { Popover, PopoverTrigger, PopoverContent } from '@hearth/ui/components/popover';
import {
  Command,
  CommandInput,
  CommandList,
  CommandEmpty,
  CommandGroup,
  CommandItem,
} from '@hearth/ui/components/command';
import { toast } from '@hearth/ui/components/sonner';
import { Toggle } from '@hearth/ui/components/toggle';
import { FileTypeIcon } from '../../components/file-type-icon';
import { DiffButton, DiffTooltip, type DiffDisplayOptions } from './diff-controls';
import { diffApplyCommand, type DiffDisplayState } from './diff-toolbar-state';
import { diffFileKey } from './diff-collection-state';
import { gitDiffSourceSummary } from './git-diff-preferences';

export type DiffEntry = GitDiffSource & { additions?: number; deletions?: number };

export function DiffToolbar({
  tab,
  sources,
  display,
  setDisplay,
  expanded,
  onExpandAll,
  onRefresh,
  onJump,
}: {
  tab: GitDiffTab;
  sources: DiffEntry[];
  display: DiffDisplayOptions;
  setDisplay(update: Partial<DiffDisplayState>): void;
  expanded: boolean;
  onExpandAll(): void;
  onRefresh(): void;
  onJump(source: GitDiffSource): void;
}) {
  const { t } = useTranslation();
  const [jumpOpen, setJumpOpen] = useState(false);
  const [moreOpen, setMoreOpen] = useState(false);
  const [copying, setCopying] = useState(false);
  const completeStats =
    sources.length > 0 &&
    sources.every((file) => file.additions !== undefined && file.deletions !== undefined);
  const stats = sources.reduce(
    (sum, file) => ({ add: sum.add + (file.additions ?? 0), del: sum.del + (file.deletions ?? 0) }),
    { add: 0, del: 0 },
  );
  const sourceLabel = (source: GitDiffSource) => {
    const label = gitDiffSourceSummary(source);
    return 'values' in label ? t(label.key, label.values) : t(label.key);
  };
  const copy = async () => {
    setCopying(true);
    try {
      const result = await window.hearth.git.exportPatch({
        workspaceId: tab.workspaceId,
        source: tab.source,
        collection: tab.collection,
      });
      if (result.state === 'unavailable') {
        toast.error(t(`diffViewer.export.${result.reason}`));
        return;
      }
      await window.hearth.clipboard.writeText(diffApplyCommand(result.patch));
      toast.success(t('diffViewer.copiedCommand'));
    } catch {
      toast.error(t('diffViewer.export.failed'));
    } finally {
      setCopying(false);
    }
  };
  return (
    <div
      role="toolbar"
      aria-label={t('diffViewer.toolbar')}
      className="flex min-h-11 shrink-0 items-center gap-2 border-b px-3"
    >
      <div className="flex min-w-0 flex-1 items-center gap-2 text-sm">
        <span className="truncate" title={tab.title}>
          {tab.collection === 'uncommitted' ? t('diffViewer.uncommitted') : tab.title}
        </span>
        <span className="shrink-0 text-muted-foreground tabular-nums">{sources.length}</span>
        {completeStats && (
          <span className="shrink-0 tabular-nums">
            <span className="text-git-added">+{stats.add}</span>{' '}
            <span className="text-git-deleted">−{stats.del}</span>
          </span>
        )}
        {!completeStats && sources.length > 0 && (
          <DiffTooltip label={t('diffViewer.statsUnavailable')}>
            <span className="text-muted-foreground">—</span>
          </DiffTooltip>
        )}
      </div>
      <div className="flex shrink-0 items-center gap-0.5">
        <ContextMenu open={moreOpen} onOpenChange={setMoreOpen}>
          <ContextMenuTrigger asChild>
            <DiffButton
              label={t('diffViewer.more')}
              aria-haspopup="menu"
              aria-expanded={moreOpen}
              onClick={(event) => {
                if (moreOpen) {
                  setMoreOpen(false);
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
              }}
            >
              <HugeiconsIcon icon={MoreHorizontalIcon} />
            </DiffButton>
          </ContextMenuTrigger>
          <ContextMenuContent side="bottom" align="end" className="w-max max-w-[calc(100vw-1rem)]">
            <ContextMenuGroup>
              {(['fullFile', 'wordDiff', 'ignoreWhitespace'] as const).map((key) => (
                <ContextMenuCheckboxItem
                  key={key}
                  checked={display[key]}
                  onCheckedChange={(checked) => setDisplay({ [key]: checked })}
                >
                  {t(`diffViewer.${key}`)}
                </ContextMenuCheckboxItem>
              ))}
              <ContextMenuSeparator />
              <ContextMenuItem
                disabled={copying || sources.length === 0}
                onSelect={() => void copy()}
              >
                {t(copying ? 'diffViewer.copyingCommand' : 'diffViewer.copyCommand')}
              </ContextMenuItem>
            </ContextMenuGroup>
          </ContextMenuContent>
        </ContextMenu>
        <Popover open={jumpOpen} onOpenChange={setJumpOpen}>
          <PopoverTrigger asChild>
            <DiffButton label={t('diffViewer.jump')} disabled={!sources.length}>
              <HugeiconsIcon icon={Search01Icon} />
            </DiffButton>
          </PopoverTrigger>
          <PopoverContent align="end" className="w-[min(30rem,calc(100vw-2rem))] p-0">
            <Command>
              <CommandInput placeholder={t('diffViewer.jump')} />
              <CommandList>
                <CommandEmpty>{t('diffViewer.noFiles')}</CommandEmpty>
                <CommandGroup>
                  {sources.map((source) => (
                    <CommandItem
                      key={diffFileKey(source)}
                      value={`${diffFileKey(source)} ${sourceLabel(source)}`}
                      onSelect={() => {
                        onJump(source);
                        setJumpOpen(false);
                      }}
                    >
                      <FileTypeIcon path={source.path} />
                      <span className="shrink-0">{source.path.split('/').at(-1)}</span>
                      <span className="min-w-0 flex-1 truncate text-muted-foreground">
                        {source.path.split('/').slice(0, -1).join('/')}
                      </span>
                      {source.kind === 'status' && (
                        <span className="text-muted-foreground">{sourceLabel(source)}</span>
                      )}
                    </CommandItem>
                  ))}
                </CommandGroup>
              </CommandList>
            </Command>
          </PopoverContent>
        </Popover>
        <DiffButton label={t('diffViewer.refresh')} onClick={onRefresh}>
          <HugeiconsIcon icon={RefreshIcon} />
        </DiffButton>
        <DiffTooltip label={t(display.wrap ? 'diffViewer.wrapOff' : 'diffViewer.wrapOn')}>
          <Toggle
            size="icon-sm"
            aria-label={t(display.wrap ? 'diffViewer.wrapOff' : 'diffViewer.wrapOn')}
            pressed={display.wrap}
            onPressedChange={(wrap) => setDisplay({ wrap })}
          >
            <HugeiconsIcon icon={TextWrapIcon} aria-hidden="true" />
          </Toggle>
        </DiffTooltip>
        <DiffButton
          label={t(expanded ? 'diffViewer.collapseAll' : 'diffViewer.expandAll')}
          disabled={!sources.length}
          onClick={onExpandAll}
        >
          <HugeiconsIcon icon={expanded ? UnfoldLessIcon : UnfoldMoreIcon} />
        </DiffButton>
        <DiffButton
          label={t(display.layout === 'split' ? 'diffViewer.inline' : 'diffViewer.split')}
          aria-pressed={display.layout === 'split'}
          onClick={() => setDisplay({ layout: display.layout === 'split' ? 'unified' : 'split' })}
        >
          <HugeiconsIcon
            icon={display.layout === 'split' ? LayoutTwoColumnIcon : LayoutTwoRowIcon}
          />
        </DiffButton>
      </div>
    </div>
  );
}
