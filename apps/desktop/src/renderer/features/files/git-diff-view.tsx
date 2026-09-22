import type { GitDiffTab } from '@hearth/contracts';
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from '@hearth/ui/components/empty';
import { Skeleton } from '@hearth/ui/components/skeleton';
import { Button } from '@hearth/ui/components/button';
import { Copy01Icon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { useCallback, useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';

import { useAppStore } from '../../store/app-store';
import { matchesKeyboardShortcut } from '../shortcuts/shortcut-registry';
import { detectLanguage } from './language';
import { FileDiffViewer, UnifiedPatchViewer } from './diff-viewer';
import { isEditableGitDiffSource } from './git-diff-edit-state';
import { gitDiffSourceSummary } from './git-diff-preferences';
import {
  gitDiffRequestIdentity,
  mergeGitDiffRefreshError,
  mergeGitDiffResult,
  type GitDiffViewState,
} from './git-diff-state';

/** Loads one bounded Git snapshot pair and renders it in the existing Monaco diff surface. */
export function GitDiffView({ tab }: { tab: GitDiffTab }) {
  const { t } = useTranslation();
  const defaultDiffLayout = useAppStore((store) => store.defaultDiffLayout);
  const openFile = useAppStore((store) => store.openFile);
  const workingCopy = useAppStore((store) => store.fileWorkingCopies[tab.id]);
  const syncWorkingCopy = useAppStore((store) => store.syncGitDiffWorkingCopy);
  const updateWorkingCopy = useAppStore((store) => store.updateFileWorkingCopy);
  const saveWorkingCopy = useAppStore((store) => store.saveFileTab);
  const resolveConflict = useAppStore((store) => store.resolveWorkingCopyConflict);
  const autoSaveMode = useAppStore((store) => store.autoSaveMode);
  const [state, setState] = useState<GitDiffViewState>({ status: 'loading' });
  const [conflictContent, setConflictContent] = useState<string>();
  const requestGenerationRef = useRef(0);
  const sourceRef = useRef(tab.source);
  const requestIdentity = gitDiffRequestIdentity(tab);
  sourceRef.current = tab.source;
  const editable = isEditableGitDiffSource(tab.source);

  /** Reloads mutable Git snapshots while discarding completions from an obsolete tab source. */
  const load = useCallback(
    (initial: boolean) => {
      const generation = requestGenerationRef.current + 1;
      requestGenerationRef.current = generation;
      if (initial) setState({ status: 'loading' });
      // Session preference writes reparse tab objects. Only a semantic source change may restart this request.
      const source = sourceRef.current;
      if (gitDiffRequestIdentity({ workspaceId: tab.workspaceId, source }) !== requestIdentity)
        return;
      void window.hearth.git
        .diff(tab.workspaceId, source)
        .then((result) => {
          if (requestGenerationRef.current !== generation) return;
          setState((current) => mergeGitDiffResult(current, result));
        })
        .catch(() => {
          if (requestGenerationRef.current !== generation) return;
          setState(mergeGitDiffRefreshError);
        });
      return () => {
        if (requestGenerationRef.current === generation) requestGenerationRef.current += 1;
      };
    },
    [requestIdentity],
  );

  useEffect(() => load(true), [load]);

  useEffect(() => {
    if (
      tab.source.kind === 'commit' ||
      tab.source.kind === 'chat-checkpoint' ||
      tab.source.kind === 'chat-activity'
    )
      return;
    let cancelLoad: (() => void) | undefined;
    let timer: number | undefined;
    const refresh = (): void => {
      window.clearTimeout(timer);
      timer = window.setTimeout(() => {
        cancelLoad?.();
        cancelLoad = load(false);
      }, 150);
    };
    const unsubscribeFiles =
      tab.source.kind === 'status'
        ? window.hearth.files.onChanged((event) => {
            if (event.workspaceId === tab.workspaceId) refresh();
          })
        : undefined;
    const unsubscribeGit = window.hearth.git.onChanged((event) => {
      if (event.workspaceId === tab.workspaceId) refresh();
    });
    return () => {
      unsubscribeFiles?.();
      unsubscribeGit();
      cancelLoad?.();
      window.clearTimeout(timer);
    };
  }, [load, tab.source.kind, tab.workspaceId]);

  useEffect(() => {
    if (editable && state.status === 'ready')
      syncWorkingCopy(tab, state.modified, state.modifiedBaseline);
  }, [editable, state, syncWorkingCopy, tab]);

  const dirty =
    editable && Boolean(workingCopy && workingCopy.content !== workingCopy.savedContent);

  useEffect(() => {
    if (!workingCopy?.conflict) {
      setConflictContent(undefined);
      return;
    }
    if (workingCopy.conflict.kind === 'missing') {
      setConflictContent('');
      return;
    }
    void window.hearth.files
      .read(tab.workspaceId, tab.source.path)
      .then((result) => {
        if (result.kind === 'text') setConflictContent(result.content);
      })
      .catch(() => setConflictContent(undefined));
  }, [tab.source.path, tab.workspaceId, workingCopy?.conflict]);
  const save = useCallback((): void => {
    if (dirty) void saveWorkingCopy(tab.id);
  }, [dirty, saveWorkingCopy, tab.id]);

  useEffect(() => {
    if (!editable) return;
    const platform = window.hearth.getPlatform();
    const handleSaveShortcut = (event: KeyboardEvent): void => {
      if (!matchesKeyboardShortcut('file.save', event, platform)) return;
      event.preventDefault();
      save();
    };
    window.addEventListener('keydown', handleSaveShortcut, true);
    return () => window.removeEventListener('keydown', handleSaveShortcut, true);
  }, [editable, save]);

  const sourceSummary = gitDiffSourceSummary(tab.source);
  const sourceLabel =
    sourceSummary.key === 'sourceControl.comparisonAgainst'
      ? t(sourceSummary.key, sourceSummary.values)
      : sourceSummary.key === 'sourceControl.diffToolbar.commitSource'
        ? t(sourceSummary.key, sourceSummary.values)
        : t(sourceSummary.key);

  if (state.status === 'loading') return <Skeleton className="m-4 min-h-0 flex-1" />;
  if (state.status === 'patch') {
    return (
      <div className="flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
        <header className="flex h-10 shrink-0 items-center gap-2 border-b border-border/60 px-2">
          <span
            className="min-w-0 flex-1 truncate px-1 text-xs text-muted-foreground"
            title={sourceLabel}
          >
            {sourceLabel}
          </span>
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            aria-label={t('chatResponse.copy')}
            onClick={() => void window.hearth.clipboard.writeText(state.patch)}
          >
            <HugeiconsIcon icon={Copy01Icon} className="size-4" aria-hidden="true" />
          </Button>
        </header>
        <div className="min-h-0 flex-1 overflow-hidden">
          <UnifiedPatchViewer patch={state.patch} />
        </div>
      </div>
    );
  }
  if (state.status !== 'ready') {
    const key = state.status === 'error' ? 'loadFailed' : state.kind;
    return (
      <Empty>
        <EmptyHeader>
          <EmptyTitle>{t(`sourceControl.diff.${key}.title`)}</EmptyTitle>
          <EmptyDescription>{t(`sourceControl.diff.${key}.description`)}</EmptyDescription>
        </EmptyHeader>
      </Empty>
    );
  }
  return (
    <div className="flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
      {workingCopy?.conflict && conflictContent !== undefined ? (
        <div className="flex shrink-0 items-center gap-2 border-b bg-muted px-3 py-2 text-xs">
          <span className="mr-auto">{t('editor.saveConflict')}</span>
          <Button
            size="sm"
            variant="outline"
            onClick={() =>
              void resolveConflict(tab.id, 'reload', conflictContent, workingCopy.conflict!)
            }
          >
            {t('editor.reloadFromDisk')}
          </Button>
          <Button
            size="sm"
            variant="ghost"
            onClick={() =>
              void resolveConflict(tab.id, 'keep', conflictContent, workingCopy.conflict!)
            }
          >
            {t('editor.keepDraft')}
          </Button>
        </div>
      ) : null}
      <div className="min-h-0 min-w-0 flex-1 overflow-hidden">
        <FileDiffViewer
          original={state.original}
          modified={editable ? (workingCopy?.content ?? state.modified) : state.modified}
          language={detectLanguage(tab.source.path)}
          modelPath={`hearth-git-diff://${tab.workspaceId}/${encodeURIComponent(tab.source.path)}/${tab.id}`}
          toolbar={{
            defaultLayout: defaultDiffLayout,
            sourceLabel,
            tabId: tab.id,
            onOpenFile: () => {
              const title = tab.source.path.split('/').at(-1) ?? tab.source.path;
              void openFile(tab.source.path, title);
            },
          }}
          editable={editable}
          onContentChange={editable ? (content) => updateWorkingCopy(tab.id, content) : undefined}
          onBlur={editable && autoSaveMode === 'on-focus-change' ? save : undefined}
        />
      </div>
    </div>
  );
}
