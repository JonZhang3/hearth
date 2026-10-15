import { FileDiff, useVirtualizer, type FileDiffProps } from '@pierre/diffs/react';
import type { FileDiffMetadata, SelectedLineRange } from '@pierre/diffs';
import { VirtualizedFileDiff } from '@pierre/diffs';
import { createPortal } from 'react-dom';
import { ContentFindBar } from '../shortcuts/content-find-bar';
import { useShortcutHandler } from '../shortcuts/shortcut-dispatch';
import { findDiffLines, nextDiffIndex, type DiffSearchMatch } from './diff-navigation';
import { DiffHighlightPool } from './diff-highlight-pool';
import { getColorTheme } from '@hearth/ui/lib/color-themes';
import { Skeleton } from '@hearth/ui/components/skeleton';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowDown01Icon,
  ArrowUp01Icon,
  ArrowRight01Icon,
  File01Icon,
  LayoutTwoColumnIcon,
  LayoutTwoRowIcon,
  TextWrapIcon,
} from '@hugeicons/core-free-icons';
import {
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
} from 'react';
import './diff-disclosure.css';
import { scheduleDiffMount } from './diff-mount-queue';
import { useTranslation } from 'react-i18next';
import { useTheme } from '../../theme/theme-provider';
import { useAppStore } from '../../store/app-store';
import { FileTypeIcon } from '../../components/file-type-icon';
import { CopyFeedbackButton } from '../../components/copy-feedback-button';
import { parseDiff, type DiffInput } from './diff-parser';
import type { SyntaxLanguageId } from './language';
import { DiffButton, DiffTooltip, type DiffDisplayOptions } from './diff-controls';
import type { DiffLayoutPreference } from './git-diff-preferences';

const cardPreferences = new Map<string, { layout?: 'unified' | 'split'; wrap: boolean }>();

export interface GitDiffToolbarConfig {
  defaultLayout: DiffLayoutPreference;
  sourceLabel: string;
  tabId: string;
  viewStateKey?: string;
  onOpenFile(): void;
}

/** Read-only file card shared by workspace, historical and inline diffs. */
export function DiffCard({
  path,
  original,
  modified,
  patch,
  label,
  onOpenFile,
  defaultOpen = true,
  open: controlledOpen,
  onOpenChange,
  loading = false,
  showHunkNavigation = false,
  stateKey,
  responsive = true,
  summaryStats,
  message,
  onRetry,
  display,
}: DiffInput & {
  display?: DiffDisplayOptions;
  summaryStats?: { add: number; del: number };
  message?: string;
  onRetry?: () => void;
  responsive?: boolean;
  stateKey?: string;
  showHunkNavigation?: boolean;
  loading?: boolean;
  label?: string;
  onOpenFile?: () => void;
  defaultOpen?: boolean;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
}) {
  const { t } = useTranslation();
  const { resolvedTheme } = useTheme();
  const series = useAppStore((state) => state.appearance.series);
  const [internalOpen, setOpen] = useState(defaultOpen);
  const open = controlledOpen ?? internalOpen;
  const panelId = useId();
  // Parse lazily and retain metadata/selection independently of the animated body.
  const [hasOpened, setHasOpened] = useState(open);
  const toggleOpen = () => {
    setOpen(!open);
    onOpenChange?.(!open);
  };
  const [files, setFiles] = useState<FileDiffMetadata[]>();
  const [rawStats, setRawStats] = useState<{ add: number; del: number }>();
  const [error, setError] = useState(false);
  const defaultLayout = useAppStore((state) => state.defaultDiffLayout);
  const [layout, setLayout] = useState<'unified' | 'split' | undefined>(() =>
    stateKey ? cardPreferences.get(stateKey)?.layout : undefined,
  );
  const effectiveLayout =
    display?.layout ??
    layout ??
    (!responsive ? 'unified' : defaultLayout === 'side-by-side' ? 'split' : 'unified');
  const [wrap, setWrap] = useState(() =>
    stateKey ? (cardPreferences.get(stateKey)?.wrap ?? true) : true,
  );
  const [selection, setSelection] = useState<SelectedLineRange | null>(null);
  const selectedFile = useRef<FileDiffMetadata | undefined>(undefined);
  const hunkCursor = useRef(-1);
  const virtualizer = useVirtualizer();
  useEffect(() => {
    if (!stateKey) return;
    cardPreferences.set(stateKey, { layout, wrap });
    if (cardPreferences.size > 128) cardPreferences.delete(cardPreferences.keys().next().value!);
  }, [stateKey, layout, wrap]);
  const host = useRef<HTMLDivElement>(null);
  const [findOpen, setFindOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [matchIndex, setMatchIndex] = useState(0);
  const pendingReveal = useRef<DiffSearchMatch | undefined>(undefined);
  const revealers = useMemo(() => new Map<FileDiffMetadata, () => void>(), [files]);
  const matches = useMemo(() => findDiffLines(files ?? [], query), [files, query]);
  useShortcutHandler('editor.find', (context) => {
    const element = host.current;
    const surface = context.target?.closest('[data-editor-shortcut-surface]');
    if (!element || !surface) return false;
    const searchOwner = context.target?.closest<HTMLElement>('[data-diff-find-owner]');
    const target =
      context.target?.closest('[data-diff-search]') ?? surface.querySelector('[data-diff-search]');
    if (searchOwner ? searchOwner.dataset.diffFindOwner !== panelId : target !== element)
      return false;
    surface.dispatchEvent(new CustomEvent('diff-find-open', { detail: element }));
    if (findOpen) {
      const input = surface.querySelector<HTMLInputElement>('[role="search"] input');
      input?.focus();
      input?.select();
    }
    setFindOpen(true);
    setOpen(true);
    onOpenChange?.(true);
    return true;
  });
  useEffect(() => {
    const surface = host.current?.closest('[data-editor-shortcut-surface]');
    const closeOther = (event: Event) => {
      if ((event as CustomEvent).detail !== host.current) setFindOpen(false);
    };
    surface?.addEventListener('diff-find-open', closeOther);
    return () => surface?.removeEventListener('diff-find-open', closeOther);
  }, []);
  useEffect(() => {
    const match = findOpen ? matches[matchIndex] : undefined;
    pendingReveal.current = match;
    if (!match) return;
    selectedFile.current = match.file;
    setSelection({ start: match.line, end: match.line, side: match.side });
    const frame = requestAnimationFrame(() => revealers.get(match.file)?.());
    return () => cancelAnimationFrame(frame);
  }, [findOpen, matches, matchIndex, revealers]);
  const [bodyMounted, setBodyMounted] = useState(open);
  const [animateExpansion, setAnimateExpansion] = useState(true);
  useEffect(() => {
    if (bodyMounted) setHasOpened(true);
    else revealers.clear();
  }, [bodyMounted, revealers]);
  useLayoutEffect(() => {
    if (open) {
      if (!bodyMounted)
        return scheduleDiffMount(() => {
          const element = host.current;
          if (!element) return;
          const bounds = element.getBoundingClientRect();
          const viewport = element.closest('.app-scrollbar')?.getBoundingClientRect();
          setAnimateExpansion(
            bounds.bottom > (viewport?.top ?? 0) &&
              bounds.top < (viewport?.bottom ?? window.innerHeight),
          );
          setBodyMounted(true);
        });
      return;
    }
    const element = host.current;
    if (!element || !bodyMounted) return;
    const bounds = element.getBoundingClientRect();
    const viewport = element.closest('.app-scrollbar')?.getBoundingClientRect();
    const visible =
      bounds.bottom > (viewport?.top ?? 0) && bounds.top < (viewport?.bottom ?? window.innerHeight);
    const reducedMotion = window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    if (!visible || reducedMotion) {
      setBodyMounted(false);
      return;
    }
    // Only visible bodies need an exit animation. Keeping every closed Pierre
    // instance mounted makes the virtualizer paint newly compressed files together.
    const duration = parseFloat(getComputedStyle(element).getPropertyValue('--acc-collapse'));
    const timer = setTimeout(() => setBodyMounted(false), duration || 250);
    return () => clearTimeout(timer);
  }, [open, bodyMounted]);
  useEffect(() => {
    if (!hasOpened || loading || message) return;
    let active = true;
    setFiles(undefined);
    setError(false);
    const input = { path, original, modified, patch };
    void parseDiff(input)
      .then((raw) => {
        if (active)
          setRawStats(
            raw.reduce(
              (sum, file) => {
                for (const hunk of file.hunks) {
                  sum.add += hunk.additionLines;
                  sum.del += hunk.deletionLines;
                }
                return sum;
              },
              { add: 0, del: 0 },
            ),
          );
        return display?.ignoreWhitespace && patch === undefined
          ? parseDiff({ ...input, ignoreWhitespace: true })
          : raw;
      })
      .then(
        (value) => {
          if (active) {
            if (selectedFile.current) {
              selectedFile.current = value.find((file) => file.name === selectedFile.current?.name);
              if (!selectedFile.current) setSelection(null);
            }
            setFiles(value);
          }
        },
        () => {
          if (active) setError(true);
        },
      );
    return () => {
      active = false;
    };
  }, [path, original, modified, patch, hasOpened, loading, message, display?.ignoreWhitespace]);
  const theme = getColorTheme(series)[resolvedTheme].syntax;
  const options = useMemo<FileDiffProps<undefined, undefined>['options']>(
    () => ({
      theme,
      themeType: resolvedTheme,
      diffStyle: effectiveLayout,
      disableFileHeader: true,
      overflow: (display?.wrap ?? wrap) ? 'wrap' : 'scroll',
      expansionLineCount: 20,
      enableLineSelection: true,
      expandUnchanged: (findOpen && !!query) || (display?.fullFile ?? false),
      lineDiffType:
        display?.wordDiff === false ||
        (files &&
          files.reduce(
            (sum, file) =>
              sum + file.hunks.reduce((n, h) => n + Math.min(h.additionLines, h.deletionLines), 0),
            0,
          ) > 320)
          ? 'none'
          : 'word',
    }),
    [theme, resolvedTheme, effectiveLayout, wrap, files, display, findOpen, query],
  );
  const stats =
    summaryStats ??
    rawStats ??
    files?.reduce(
      (sum, file) => {
        for (const hunk of file.hunks) {
          sum.add += hunk.additionLines;
          sum.del += hunk.deletionLines;
        }
        return sum;
      },
      { add: 0, del: 0 },
    );
  const navigateHunk = (direction: number) => {
    const hunks = files?.flatMap((file) => file.hunks.map((hunk) => ({ file, hunk }))) ?? [];
    if (!hunks.length) return;
    hunkCursor.current = nextDiffIndex(hunkCursor.current, direction, hunks.length);
    const { file, hunk } = hunks[hunkCursor.current]!;
    const change = hunk.hunkContent.find((block) => block.type === 'change');
    if (!change) return;
    const side = change.additions ? 'additions' : 'deletions';
    const line =
      side === 'additions'
        ? hunk.additionStart + change.additionLineIndex - hunk.additionLineIndex
        : hunk.deletionStart + change.deletionLineIndex - hunk.deletionLineIndex;
    selectedFile.current = file;
    setSelection({ start: line, end: line, side });
    // Line numbers overlap between sides; use Pierre's measured side-aware position.
    pendingReveal.current = { file, line, side };
    setOpen(true);
    onOpenChange?.(true);
    requestAnimationFrame(() => revealers.get(file)?.());
  };
  // Disclosure updates must not rerun Pierre's layout effect for every file.
  const renderedFiles = useMemo(
    () => (
      <DiffHighlightPool theme={theme} mode={options?.lineDiffType === 'none' ? 'none' : 'word'}>
        {/* Pierre captures the worker pool on mount; rebind when its highlight mode changes. */}
        {files?.map((file, index) => (
          <FileDiff
            key={`${index}:${options?.lineDiffType}`}
            fileDiff={file}
            selectedLines={selectedFile.current === file ? selection : null}
            options={{
              ...options,
              onPostRender: (node, instance, phase) => {
                if (phase === 'unmount') {
                  revealers.delete(file);
                  return;
                }
                const reveal = () => {
                  const match = pendingReveal.current;
                  if (!node.isConnected || !match || match.file !== file) return;
                  const position =
                    instance instanceof VirtualizedFileDiff
                      ? instance.getLinePosition(match.line, match.side)
                      : undefined;
                  if (virtualizer && position) {
                    pendingReveal.current = undefined;
                    virtualizer.scrollTo({
                      top: virtualizer.getOffsetInScrollContainer(node) + position.top - 60,
                    });
                  } else if (!virtualizer) {
                    const column = effectiveLayout === 'split' ? match.side : 'unified';
                    const side =
                      effectiveLayout === 'split'
                        ? ''
                        : match.side === 'deletions'
                          ? '[data-line-type="change-deletion"]'
                          : ':not([data-line-type="change-deletion"])';
                    const selector = `[data-${column}] [data-line="${match.line}"]${side}`;
                    const row = node.shadowRoot?.querySelector(selector);
                    if (row) {
                      pendingReveal.current = undefined;
                      row.scrollIntoView({ block: 'center' });
                    }
                  }
                };
                revealers.set(file, reveal);
                reveal();
              },
              onLineSelected: (range) => {
                selectedFile.current = file;
                setSelection(range);
              },
            }}
          />
        ))}
      </DiffHighlightPool>
    ),
    [files, theme, options, selection, virtualizer, revealers],
  );
  return (
    <section
      ref={host}
      data-diff-search
      data-diff-pending={open && (!bodyMounted || loading || (!files && !message && !error))}
      data-open={open && bodyMounted}
      data-animate-expansion={animateExpansion}
      className="t-acc min-w-0 overflow-hidden rounded-lg border bg-background"
    >
      {findOpen &&
        host.current &&
        createPortal(
          <div data-diff-find-owner={panelId} className="contents">
            <ContentFindBar
              open={findOpen}
              query={query}
              current={matches.length ? matchIndex + 1 : 0}
              total={matches.length}
              onQueryChange={(value) => {
                setQuery(value);
                setMatchIndex(0);
              }}
              onNext={() => setMatchIndex((current) => nextDiffIndex(current, 1, matches.length))}
              onPrevious={() =>
                setMatchIndex((current) => nextDiffIndex(current, -1, matches.length))
              }
              onClose={() => {
                setFindOpen(false);
                setSelection(null);
              }}
            />
          </div>,
          host.current.closest('[data-editor-shortcut-surface]') ?? host.current,
        )}
      <header
        className="flex min-h-10 cursor-pointer items-center gap-2 px-2"
        onClick={(event) => {
          // Header actions keep their own behavior, including disabled controls.
          if ((event.target as Element).closest('button, a, [role="button"], [tabindex]')) return;
          toggleOpen();
        }}
      >
        <DiffButton
          variant="ghost"
          size="icon-sm"
          label={t(open ? 'diffViewer.collapseFile' : 'diffViewer.expandFile')}
          aria-expanded={open}
          aria-controls={panelId}
          onClick={toggleOpen}
        >
          <span className="diff-disclosure-chevron">
            <HugeiconsIcon icon={ArrowRight01Icon} />
          </span>
        </DiffButton>
        <FileTypeIcon path={path} />
        <span className="min-w-0 flex-1 truncate text-sm" title={path}>
          {path}
        </span>
        {label && <span className="text-xs text-muted-foreground">{label}</span>}
        {stats && (
          <span className="shrink-0 text-xs tabular-nums">
            <span className="text-emerald-500">+{stats.add}</span>{' '}
            <span className="text-destructive">−{stats.del}</span>
          </span>
        )}
        {showHunkNavigation && (
          <>
            <DiffButton
              variant="ghost"
              size="icon-sm"
              disabled={!files?.some((file) => file.hunks.length)}
              label={t('sourceControl.diffToolbar.previousChange')}
              onClick={() => navigateHunk(-1)}
            >
              <HugeiconsIcon icon={ArrowUp01Icon} />
            </DiffButton>
            <DiffButton
              variant="ghost"
              size="icon-sm"
              disabled={!files?.some((file) => file.hunks.length)}
              label={t('sourceControl.diffToolbar.nextChange')}
              onClick={() => navigateHunk(1)}
            >
              <HugeiconsIcon icon={ArrowDown01Icon} />
            </DiffButton>
          </>
        )}
        <DiffTooltip label={t('diffViewer.copyPath')}>
          <CopyFeedbackButton
            variant="ghost"
            size="icon-sm"
            aria-label={t('diffViewer.copyPath')}
            onCopy={() => window.hearth.clipboard.writeText(path)}
          />
        </DiffTooltip>
        {onOpenFile && (
          <DiffButton
            variant="ghost"
            size="icon-sm"
            label={t('sourceControl.diffToolbar.openFile')}
            onClick={onOpenFile}
          >
            <HugeiconsIcon icon={File01Icon} />
          </DiffButton>
        )}
        {!display && (
          <>
            <DiffButton
              label={t(effectiveLayout === 'split' ? 'diffViewer.inline' : 'diffViewer.split')}
              onClick={() => setLayout(effectiveLayout === 'split' ? 'unified' : 'split')}
            >
              <HugeiconsIcon
                icon={effectiveLayout === 'split' ? LayoutTwoColumnIcon : LayoutTwoRowIcon}
              />
            </DiffButton>
            <DiffButton
              label={t(wrap ? 'diffViewer.wrapOff' : 'diffViewer.wrapOn')}
              aria-pressed={wrap}
              onClick={() => setWrap(!wrap)}
            >
              <HugeiconsIcon icon={TextWrapIcon} />
            </DiffButton>
          </>
        )}
      </header>
      <div className="t-acc-panel" id={panelId} inert={!open} aria-hidden={!open}>
        <div className="t-acc-panel-inner">
          {bodyMounted && (
            <div className="border-t">
              {patch !== undefined && (display?.fullFile || display?.ignoreWhitespace) && (
                <p className="px-3 py-2 text-sm text-muted-foreground">
                  {t('diffViewer.partialOptions')}
                </p>
              )}
              <div
                style={
                  {
                    '--diffs-font-family': 'var(--code-font-family)',
                    '--diffs-font-size': 'var(--code-font-size)',
                    '--diffs-line-height': 'calc(var(--code-font-size) * 1.5)',
                    '--diffs-light-bg': 'var(--background)',
                    '--diffs-dark-bg': 'var(--background)',
                  } as CSSProperties
                }
              >
                {message ? (
                  <div className="p-3 text-sm text-muted-foreground">
                    {message}
                    {onRetry && (
                      <DiffButton
                        label={t('diffViewer.retry')}
                        variant="ghost"
                        size="sm"
                        onClick={onRetry}
                      >
                        {t('diffViewer.retry')}
                      </DiffButton>
                    )}
                  </div>
                ) : loading ? (
                  <Skeleton className="m-3 h-24" />
                ) : error ? (
                  <p className="p-3 text-sm text-muted-foreground">{t('diffViewer.invalid')}</p>
                ) : !files ? (
                  <Skeleton className="m-3 h-24" />
                ) : files.length === 0 ||
                  (display?.ignoreWhitespace && files.every((file) => file.hunks.length === 0)) ? (
                  <p className="p-3 text-sm text-muted-foreground">
                    {t(display?.ignoreWhitespace ? 'diffViewer.filteredEmpty' : 'diffViewer.empty')}
                  </p>
                ) : (
                  renderedFiles
                )}
              </div>
            </div>
          )}
        </div>
      </div>
    </section>
  );
}

export function UnifiedPatchViewer({
  patch,
  path = 'changes.diff',
}: {
  patch: string;
  path?: string;
}) {
  return <DiffCard path={path} patch={patch} />;
}

/** Compatibility wrapper for the ordinary editor's read-only disk/draft comparison. */
export function FileDiffViewer({
  original,
  modified,
  modelPath,
  toolbar,
}: {
  original: string;
  modified: string;
  language: SyntaxLanguageId;
  modelPath: string;
  toolbar?: GitDiffToolbarConfig;
}) {
  return (
    <div data-editor-shortcut-surface className="app-scrollbar relative h-full overflow-auto p-3">
      <DiffCard
        path={toolbar?.sourceLabel ?? modelPath}
        original={original}
        modified={modified}
        onOpenFile={toolbar?.onOpenFile}
      />
    </div>
  );
}
