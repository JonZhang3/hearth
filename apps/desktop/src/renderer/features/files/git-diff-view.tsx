import { DiffToolbar, type DiffEntry } from './diff-toolbar';
import {
  readDiffDisplayState,
  saveDiffDisplayState,
  resolveDiffDisplay,
} from './diff-toolbar-state';
import type { DiffDisplayOptions } from './diff-controls';
import { diffFileKey, diffCollectionKey, diffFocusRequest } from './diff-collection-state';
import { loadDiffFile } from './diff-load-queue';
import type { GitDiffTab, GitDiffSource, GitDiffResult } from '@hearth/contracts';
import { Virtualizer, useVirtualizer } from '@pierre/diffs/react';
import { Skeleton } from '@hearth/ui/components/skeleton';
import { Button } from '@hearth/ui/components/button';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useAppStore } from '../../store/app-store';
import { DiffCard } from './diff-viewer';
import { gitDiffSourceSummary } from './git-diff-preferences';

/** One scrolling surface for a whole immutable commit or the live uncommitted collection. */
const expandedFiles = new Map<string, Set<string>>();

export function GitDiffView({ tab }: { tab: GitDiffTab }) {
  const { t } = useTranslation();
  const openFile = useAppStore((state) => state.openFile);
  const defaultLayout = useAppStore((state) => state.defaultDiffLayout);
  const [preferences, setPreferences] = useState(() => readDiffDisplayState(tab.id));
  const display = useMemo(
    () => resolveDiffDisplay(preferences, defaultLayout),
    [preferences, defaultLayout],
  );
  useEffect(() => saveDiffDisplayState(tab.id, preferences), [tab.id, preferences]);
  const focusRequest = diffFocusRequest(tab);
  const [jump, setJump] = useState<GitDiffSource>();
  useEffect(() => setJump(undefined), [focusRequest]);
  const [sources, setSources] = useState<DiffEntry[]>();
  const [revision, setRevision] = useState(0);
  const [failed, setFailed] = useState(false);
  const [expanded, setExpanded] = useState<Set<string>>(
    () => expandedFiles.get(tab.id) ?? new Set([diffFileKey(tab.source)]),
  );
  useEffect(() => {
    expandedFiles.set(tab.id, expanded);
    if (expandedFiles.size > 32) expandedFiles.delete(expandedFiles.keys().next().value!);
  }, [tab.id, expanded]);
  const host = useRef<HTMLDivElement>(null);
  const identity = diffCollectionKey(tab);
  const sourceRef = useRef(tab.source);
  sourceRef.current = tab.source;
  const focus = diffFileKey(jump ?? tab.source);
  useEffect(
    () =>
      window.hearth.chat.onUpdated((event) => {
        const source = sourceRef.current;
        if (
          event.turnChanges &&
          source.kind === 'chat-activity' &&
          source.threadId === event.threadId &&
          source.turnId === event.turnChanges?.turnId
        )
          setRevision((value) => value + 1);
      }),
    [identity],
  );
  useEffect(() => {
    let active = true;
    setFailed(false);
    const source = sourceRef.current;
    const load = async (): Promise<DiffEntry[]> => {
      if (tab.collection === 'uncommitted') {
        const status = await window.hearth.git.status(tab.workspaceId);
        return status.entries.flatMap((entry) =>
          entry.area === 'committed'
            ? []
            : [
                {
                  kind: 'status' as const,
                  area: entry.area,
                  path: entry.path,
                  previousPath: entry.previousPath,
                  additions: entry.additions,
                  deletions: entry.deletions,
                },
              ],
        );
      }
      if (tab.collection === 'commit' && source.kind === 'commit') {
        const files = await window.hearth.git.commitFiles(tab.workspaceId, source.commit);
        return files.map((file) => ({
          kind: 'commit' as const,
          commit: source.commit,
          path: file.path,
          previousPath: file.previousPath,
          additions: file.additions,
          deletions: file.deletions,
        }));
      }
      if (tab.collection === 'turn' && source.kind === 'chat-activity' && source.turnId) {
        const [summary] = await window.hearth.git.turnChanges({
          workspaceId: tab.workspaceId,
          threadId: source.threadId,
          turnIds: [source.turnId],
        });
        return (
          summary?.files.map((file) => ({
            ...source,
            path: file.path,
            additions: file.additions,
            deletions: file.deletions,
          })) ?? []
        );
      }
      return [source];
    };
    void load().then(
      (value) => {
        if (active) setSources(value);
      },
      () => {
        if (active) setFailed(true);
      },
    );
    return () => {
      active = false;
    };
  }, [identity, revision]);
  useEffect(() => {
    if (tab.source.kind === 'commit' || tab.source.kind === 'chat-activity') return;
    let timer: ReturnType<typeof setTimeout>;
    const refresh = (event: { workspaceId: string }) => {
      if (event.workspaceId !== tab.workspaceId) return;
      clearTimeout(timer);
      timer = setTimeout(() => setRevision((value) => value + 1), 150);
    };
    const git = window.hearth.git.onChanged(refresh);
    const files = window.hearth.files.onChanged(refresh);
    return () => {
      git();
      files();
      clearTimeout(timer);
    };
  }, [identity]);
  useEffect(() => {
    setExpanded(
      (current) =>
        new Set([...current, ...(tab.expandAll ? (sources?.map(diffFileKey) ?? []) : [focus])]),
    );
  }, [focus, focusRequest, tab.expandAll, jump]);
  const initialized = useRef(false);
  useEffect(() => {
    if (!sources || initialized.current) return;
    initialized.current = true;
    if (tab.expandAll) setExpanded(new Set(sources.map(diffFileKey)));
  }, [sources, tab.expandAll]);
  const allExpanded =
    !!sources?.length && sources.every((source) => expanded.has(diffFileKey(source)));
  return (
    <div
      ref={host}
      data-editor-shortcut-surface
      data-workspace-tab-anchor={tab.id}
      className="relative flex h-full min-h-0 min-w-0 flex-1 flex-col"
    >
      <DiffToolbar
        tab={tab}
        sources={sources ?? []}
        display={display}
        setDisplay={(update) => setPreferences((current) => ({ ...current, ...update }))}
        expanded={allExpanded}
        onExpandAll={() =>
          setExpanded(allExpanded ? new Set() : new Set(sources?.map(diffFileKey)))
        }
        onRefresh={() => setRevision((value) => value + 1)}
        onJump={(source) => setJump({ ...source })}
      />
      {failed && (
        <div className="p-4 text-sm">
          {t('sourceControl.diff.loadFailed.description')}{' '}
          <Button variant="ghost" onClick={() => setRevision((value) => value + 1)}>
            {t('diffViewer.retry')}
          </Button>
        </div>
      )}
      {!sources ? (
        <Skeleton className="m-3 h-24" />
      ) : (
        <Virtualizer
          className="app-scrollbar min-h-0 flex-1 overflow-auto"
          contentClassName="flex flex-col gap-3 p-3"
        >
          <DiffScrollFocus
            focus={focus}
            host={host}
            identity={identity}
            request={jump ?? focusRequest}
            navigationRequest={focusRequest}
          />
          {sources.length === 0 && (
            <p className="text-sm text-muted-foreground">{t('diffViewer.empty')}</p>
          )}
          {sources.map((source) => (
            <DiffFile
              key={`${identity}:${diffFileKey(source)}`}
              display={display}
              source={source}
              workspaceId={tab.workspaceId}
              revision={revision}
              open={expanded.has(diffFileKey(source))}
              onOpenChange={(open) =>
                setExpanded((current) => {
                  const next = new Set(current);
                  if (open) next.add(diffFileKey(source));
                  else next.delete(diffFileKey(source));
                  return next;
                })
              }
              onOpenFile={() =>
                void openFile(source.path, source.path.split('/').at(-1) ?? source.path)
              }
            />
          ))}
        </Virtualizer>
      )}
    </div>
  );
}

function DiffFile({
  display,
  source,
  workspaceId,
  revision,
  open,
  onOpenChange,
  onOpenFile,
}: {
  display: DiffDisplayOptions;
  source: DiffEntry;
  workspaceId: GitDiffTab['workspaceId'];
  revision: number;
  open: boolean;
  onOpenChange(open: boolean): void;
  onOpenFile(): void;
}) {
  const { t } = useTranslation();
  const [data, setData] = useState<GitDiffResult>();
  const [error, setError] = useState(false);
  const [retry, setRetry] = useState(0);
  const sourceKey = JSON.stringify(source);
  const loadedRequest = useRef<string | undefined>(undefined);
  useEffect(() => {
    const request = JSON.stringify([workspaceId, sourceKey, revision, retry]);
    // A disclosure toggle does not invalidate file contents. Refresh and Git events do.
    if (!open || loadedRequest.current === request) return;
    let active = true;
    setError(false);
    const abort = new AbortController();
    void loadDiffFile(() => window.hearth.git.diff(workspaceId, source), abort.signal).then(
      (value) => {
        if (active && value) {
          loadedRequest.current = request;
          setData(value);
        }
      },
      () => {
        if (active) setError(true);
      },
    );
    return () => {
      active = false;
      abort.abort();
    };
  }, [workspaceId, sourceKey, revision, open, retry]);
  const summary = gitDiffSourceSummary(source);
  const label = 'values' in summary ? t(summary.key, summary.values) : t(summary.key);
  const unavailable = error || (data && data.state !== 'text' && data.state !== 'patch');
  return (
    <div data-diff-file={diffFileKey(source)}>
      <DiffCard
        display={display}
        message={
          unavailable
            ? error
              ? t('sourceControl.diff.loadFailed.description')
              : t(
                  `sourceControl.diff.${data!.state as 'binary' | 'too-large' | 'missing'}.description`,
                )
            : undefined
        }
        onRetry={error ? () => setRetry((value) => value + 1) : undefined}
        summaryStats={
          source.additions !== undefined && source.deletions !== undefined
            ? { add: source.additions, del: source.deletions }
            : undefined
        }
        stateKey={`${workspaceId}:${sourceKey}`}
        showHunkNavigation
        path={source.path}
        label={label}
        original={data?.original}
        modified={data?.modified}
        patch={data?.patch}
        open={open}
        onOpenChange={onOpenChange}
        onOpenFile={onOpenFile}
        loading={open && !data}
      />
    </div>
  );
}

const scrollPositions = new Map<string, { top: number; navigationRequest: string }>();
function DiffScrollFocus({
  request,
  focus,
  host,
  identity,
  navigationRequest,
}: {
  request: GitDiffSource | string;
  focus: string;
  host: { current: HTMLDivElement | null };
  identity: string;
  navigationRequest: string;
}) {
  const virtualizer = useVirtualizer();
  const initialized = useRef(false);
  useEffect(() => {
    const root = host.current;
    if (!virtualizer || !root) return;
    const previous = scrollPositions.get(identity);
    const restore = !initialized.current && previous?.navigationRequest === navigationRequest;
    let completed = false;
    let frame: number | undefined;
    let settleTimer: ReturnType<typeof setTimeout> | undefined;
    const scroller = root.querySelector<HTMLElement>('.app-scrollbar');
    const savePosition = (top: number) => {
      scrollPositions.set(identity, { top, navigationRequest });
      if (scrollPositions.size > 32) scrollPositions.delete(scrollPositions.keys().next().value!);
    };
    const onScroll = (event: Event) => {
      // Pierre clears its scroll state during unmount; retain the live viewport position.
      if (completed && event.target === scroller) savePosition(scroller!.scrollTop);
    };
    const schedule = () => {
      if (completed) return;
      if (frame !== undefined) cancelAnimationFrame(frame);
      if (settleTimer !== undefined) clearTimeout(settleTimer);
      // Parsed metadata can precede measured height. Wait for content size to settle first.
      settleTimer = setTimeout(() => {
        settleTimer = undefined;
        frame = requestAnimationFrame(() => {
          frame = requestAnimationFrame(() => {
            frame = undefined;
            const block = Array.from(root.querySelectorAll<HTMLElement>('[data-diff-file]')).find(
              (node) => node.dataset.diffFile === focus,
            );
            if (!restore && !block) return;
            const affectsPosition = (node: Element) =>
              restore ||
              !!(block!.compareDocumentPosition(node) & Node.DOCUMENT_POSITION_PRECEDING);
            if (
              Array.from(root.querySelectorAll('[data-diff-pending="true"]')).some(affectsPosition)
            )
              return;
            if (
              Array.from(root.querySelectorAll('.t-acc-panel')).some(
                (panel) =>
                  affectsPosition(panel) &&
                  panel.getAnimations().some((animation) => animation.playState === 'running'),
              )
            )
              return;
            const top = restore ? previous!.top : virtualizer.getOffsetInScrollContainer(block!);
            virtualizer.scrollTo({ top });
            initialized.current = true;
            completed = true;
            savePosition(top);
          });
        });
      }, 50);
    };
    const interrupt = () => {
      completed = true;
      initialized.current = true;
      if (frame !== undefined) cancelAnimationFrame(frame);
      if (settleTimer !== undefined) clearTimeout(settleTimer);
      if (scroller) savePosition(scroller.scrollTop);
    };
    const observer = new MutationObserver(schedule);
    observer.observe(root, {
      childList: true,
      subtree: true,
      attributes: true,
      attributeFilter: ['data-diff-pending'],
    });
    const resizeObserver = new ResizeObserver(schedule);
    if (scroller?.firstElementChild) resizeObserver.observe(scroller.firstElementChild);
    root.addEventListener('transitionend', schedule);
    root.addEventListener('wheel', interrupt, { passive: true });
    root.addEventListener('pointerdown', interrupt);
    root.addEventListener('scroll', onScroll, true);
    schedule();
    return () => {
      if (frame !== undefined) cancelAnimationFrame(frame);
      if (settleTimer !== undefined) clearTimeout(settleTimer);
      observer.disconnect();
      resizeObserver.disconnect();
      root.removeEventListener('transitionend', schedule);
      root.removeEventListener('wheel', interrupt);
      root.removeEventListener('pointerdown', interrupt);
      root.removeEventListener('scroll', onScroll, true);
    };
  }, [virtualizer, focus, identity, request, navigationRequest]);
  return null;
}
