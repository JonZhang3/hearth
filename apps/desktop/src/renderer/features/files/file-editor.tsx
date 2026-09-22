import type { FileDiskBaseline, FileReadResult, FileTab } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@hearth/ui/components/dialog';
import { lazy, Suspense, useCallback, useEffect, useRef, useState } from 'react';
import { toast } from '@hearth/ui/components/sonner';

import { useAppStore } from '../../store/app-store';
import { desktopI18n } from '../../i18n';
import { matchesKeyboardShortcut } from '../shortcuts/shortcut-registry';
import { absoluteFilePath } from './file-path';
import { detectLanguage, editorKind } from './language';
import { MarkdownPreview } from './markdown-preview';
import { consumeFileRead, invalidateFileResource } from './file-resource-cache';
import { disposeFileModels, ensureMonacoLanguage, FileMonacoEditor } from './monaco-editor';

const MermaidViewer = lazy(() =>
  import('./mermaid-viewer').then((module) => ({ default: module.MermaidViewer })),
);
const CsvViewer = lazy(() =>
  import('./csv-viewer').then((module) => ({ default: module.CsvViewer })),
);
const NotebookViewer = lazy(() =>
  import('./notebook-viewer').then((module) => ({ default: module.NotebookViewer })),
);
const ImageViewer = lazy(() =>
  import('./image-viewer').then((module) => ({ default: module.ImageViewer })),
);
const PdfViewer = lazy(() =>
  import('./pdf-viewer').then((module) => ({ default: module.PdfViewer })),
);
const FileDiffViewer = lazy(() =>
  import('./diff-viewer').then((module) => ({ default: module.FileDiffViewer })),
);
const MAX_MARKDOWN_PREVIEW_BYTES = 300 * 1024;

interface ConflictState {
  diskContent: string;
  baseline: FileDiskBaseline;
}

/** Converts one text read into the lightweight disk baseline used by saves. */
function readBaseline(result: Extract<FileReadResult, { kind: 'text' }>): FileDiskBaseline {
  return { kind: 'existing', mtime: result.mtime, size: result.size, etag: result.etag };
}

/** Coordinates one FileTab's load, draft, save, external-change, and specialized-view lifecycle. */
export function FileEditor({ tab, workspacePath }: { tab: FileTab; workspacePath: string }) {
  const updateTab = useAppStore((state) => state.updateFileTab);
  const saveFileTab = useAppStore((state) => state.saveFileTab);
  const autoSaveMode = useAppStore((state) => state.autoSaveMode);
  const workingCopy = useAppStore((state) => state.fileWorkingCopies[tab.id]);
  const navigationTarget = useAppStore((state) => state.fileNavigationTargets[tab.id]);
  const initializeWorkingCopy = useAppStore((state) => state.initializeFileWorkingCopy);
  const updateWorkingCopy = useAppStore((state) => state.updateFileWorkingCopy);
  const replaceWorkingCopy = useAppStore((state) => state.replaceFileWorkingCopy);
  const resolveWorkingCopyConflict = useAppStore((state) => state.resolveWorkingCopyConflict);
  const [result, setResult] = useState<FileReadResult>();
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string>();
  const [conflict, setConflict] = useState<ConflictState>();
  const [compareOpen, setCompareOpen] = useState(false);
  const generationRef = useRef(0);
  const tabRef = useRef(tab);
  const persistTimerRef = useRef<number | undefined>(undefined);
  tabRef.current = tab;
  const content = workingCopy?.content ?? tab.dirtyDraftContent ?? '';
  const baseContent = workingCopy?.savedContent ?? '';
  const kind = editorKind(tab.relativePath);
  const language = detectLanguage(tab.relativePath);
  const modelPath = `file:///hearth/${encodeURIComponent(tab.workspaceId)}/${tab.relativePath.split('/').map(encodeURIComponent).join('/')}`;
  const hasSpecialView = kind !== 'text';
  const dirty = result?.kind === 'text' && content !== baseContent;
  const fullPath = absoluteFilePath(workspacePath, tab.relativePath);
  const markdownPreviewTooLarge =
    kind === 'markdown' && result?.kind === 'text' && result.size > MAX_MARKDOWN_PREVIEW_BYTES;

  const load = useCallback(
    async (reason: 'initial' | 'external' | 'reload' = 'initial') => {
      const generation = ++generationRef.current;
      if (reason !== 'external') setLoading(true);
      try {
        if (reason !== 'initial') invalidateFileResource(tab.workspaceId, tab.relativePath);
        const next = await consumeFileRead(tab.workspaceId, tab.relativePath);
        if (generation !== generationRef.current) return;
        setResult(next);
        setError(undefined);
        if (next.kind === 'text') {
          const baseline = readBaseline(next);
          initializeWorkingCopy(tabRef.current, next.content, baseline);
          const state = useAppStore.getState();
          const currentTab =
            state.workspaceSession?.tabs.find(
              (candidate): candidate is FileTab =>
                candidate.id === tab.id &&
                candidate.kind === 'file' &&
                candidate.status === 'ready',
            ) ?? tabRef.current;
          const liveCopy = state.fileWorkingCopies[tab.id];
          const liveDirty = liveCopy
            ? liveCopy.content !== liveCopy.savedContent
            : currentTab.dirtyDraftContent !== undefined;
          if (reason === 'external' && liveDirty) {
            if (
              !currentTab.diskBaseline ||
              currentTab.diskBaseline.kind !== 'existing' ||
              next.etag !== currentTab.diskBaseline.etag
            ) {
              setConflict({ diskContent: next.content, baseline });
            }
          } else if (reason === 'initial' && liveDirty) {
            if (
              !currentTab.diskBaseline ||
              currentTab.diskBaseline.kind !== 'existing' ||
              currentTab.diskBaseline.etag !== next.etag
            ) {
              setConflict({ diskContent: next.content, baseline });
            }
          } else {
            replaceWorkingCopy(tab.id, next.content, baseline);
            setConflict(undefined);
            void updateTab(tab.id, { dirtyDraftContent: undefined, diskBaseline: baseline });
          }
        }
      } catch (reasonValue) {
        if (generation === generationRef.current) {
          const liveConflict = useAppStore.getState().fileWorkingCopies[tab.id]?.conflict;
          if (reason === 'external' && liveConflict?.kind === 'missing') {
            setConflict({ diskContent: '', baseline: liveConflict });
            setError(undefined);
          } else {
            setError(reasonValue instanceof Error ? reasonValue.message : String(reasonValue));
          }
        }
      } finally {
        if (generation === generationRef.current) setLoading(false);
      }
    },
    [
      initializeWorkingCopy,
      replaceWorkingCopy,
      tab.id,
      tab.relativePath,
      tab.workspaceId,
      updateTab,
    ],
  );

  useEffect(() => {
    void load();
  }, [load]);
  useEffect(() => {
    if (!hasSpecialView || tab.viewMode === 'source' || markdownPreviewTooLarge)
      void ensureMonacoLanguage(language).catch(() => undefined);
  }, [hasSpecialView, language, markdownPreviewTooLarge, tab.viewMode]);
  useEffect(
    () =>
      window.hearth.files.onChanged((event) => {
        if (event.workspaceId !== tab.workspaceId) return;
        if (
          event.overflow ||
          event.changes.some((change) => change.relativePath === tab.relativePath)
        )
          void load('external');
      }),
    [load, tab.relativePath, tab.workspaceId],
  );
  useEffect(() => {
    if (workingCopy?.conflict) void load('external');
  }, [load, workingCopy?.conflict]);

  useEffect(() => {
    if (persistTimerRef.current) window.clearTimeout(persistTimerRef.current);
    if (result?.kind !== 'text') return;
    persistTimerRef.current = window.setTimeout(() => {
      void updateTab(tab.id, { dirtyDraftContent: dirty ? content : undefined });
    }, 400);
    return () => {
      if (persistTimerRef.current) window.clearTimeout(persistTimerRef.current);
    };
  }, [content, dirty, result, tab.id, updateTab]);

  useEffect(
    () => () => {
      if (persistTimerRef.current) window.clearTimeout(persistTimerRef.current);
      const current = useAppStore.getState().fileWorkingCopies[tab.id];
      if (current?.content !== current?.savedContent)
        void updateTab(tab.id, { dirtyDraftContent: current?.content });
      window.setTimeout(() => {
        const stillOpen = useAppStore
          .getState()
          .workspaceSession?.tabs.some((candidate) => candidate.id === tab.id);
        if (!stillOpen) disposeFileModels(modelPath);
      });
    },
    [modelPath, tab.id, updateTab],
  );

  const applyContentChange = useCallback(
    (update: string | ((currentContent: string) => string)): string => {
      return (
        updateWorkingCopy(tab.id, update) ??
        useAppStore.getState().fileWorkingCopies[tab.id]?.content ??
        ''
      );
    },
    [tab.id, updateWorkingCopy],
  );

  const save = useCallback(async (): Promise<boolean> => {
    const saved = await saveFileTab(tab.id);
    if (saved) setConflict(undefined);
    return saved;
  }, [saveFileTab, tab.id]);
  const saveOnFocusChange = useCallback(() => {
    if (autoSaveMode === 'on-focus-change' && dirty) void save();
  }, [autoSaveMode, dirty, save]);

  useEffect(() => {
    const platform = window.hearth.getPlatform();
    const handleSaveShortcut = (event: KeyboardEvent): void => {
      if (!matchesKeyboardShortcut('file.save', event, platform)) return;
      event.preventDefault();
      if (result?.kind === 'text' && dirty) void save();
    };
    window.addEventListener('keydown', handleSaveShortcut, true);
    return () => window.removeEventListener('keydown', handleSaveShortcut, true);
  }, [dirty, result?.kind, save]);

  const preview =
    result?.kind === 'text' && kind === 'markdown' && !markdownPreviewTooLarge ? (
      <MarkdownPreview
        workspaceId={tab.workspaceId}
        relativePath={tab.relativePath}
        content={content}
        stateKey={`${tab.workspaceId}:${tab.id}:markdown`}
      />
    ) : kind === 'mermaid' ? (
      <MermaidViewer content={content} stateKey={`${tab.workspaceId}:${tab.id}:mermaid`} />
    ) : kind === 'csv' ? (
      <CsvViewer
        content={content}
        filePath={tab.relativePath}
        stateKey={`${tab.workspaceId}:${tab.id}:csv`}
      />
    ) : kind === 'notebook' ? (
      <NotebookViewer
        workspaceId={tab.workspaceId}
        relativePath={tab.relativePath}
        modelPath={modelPath}
        stateKey={`${tab.workspaceId}:${tab.id}:notebook`}
        content={content}
        onChange={applyContentChange}
        onSave={save}
      />
    ) : null;
  const showingPreview = tab.viewMode === 'preview' && preview !== null;

  let body;
  if (loading && !result)
    body = <div className="h-full animate-pulse bg-muted/20" aria-label="Loading file" />;
  else if (error)
    body = (
      <div className="flex h-full flex-col items-center justify-center gap-3 p-4 text-sm text-destructive">
        <span>{error}</span>
        <Button variant="outline" size="sm" onClick={() => void load('reload')}>
          Retry
        </Button>
      </div>
    );
  else if (!result) body = null;
  else if (result.kind === 'unsupported-binary')
    body = (
      <div className="flex h-full items-center justify-center text-sm text-muted-foreground">
        Binary file preview is not supported.
      </div>
    );
  else if (result.kind === 'binary-preview')
    body = (
      <Suspense fallback={<ViewerFallback />}>
        {result.mimeType === 'application/pdf' ? (
          <PdfViewer
            contentBase64={result.contentBase64}
            stateKey={`${tab.workspaceId}:${tab.id}:pdf`}
          />
        ) : (
          <ImageViewer
            contentBase64={result.contentBase64}
            mimeType={result.mimeType}
            filePath={tab.relativePath}
            stateKey={`${tab.workspaceId}:${tab.id}:image`}
          />
        )}
      </Suspense>
    );
  else if (showingPreview && kind === 'markdown') body = preview;
  else
    body = showingPreview ? (
      <Suspense fallback={<ViewerFallback />}>{preview}</Suspense>
    ) : (
      <FileMonacoEditor
        modelPath={modelPath}
        language={language}
        content={content}
        navigationTarget={navigationTarget}
        onChange={applyContentChange}
        onBlur={saveOnFocusChange}
      />
    );

  return (
    <div className="file-editor-surface relative flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-background text-foreground">
      <div className="flex h-10 shrink-0 items-center gap-2 border-b px-2">
        <span
          className="file-scroll-surface min-w-0 flex-1 overflow-x-auto whitespace-nowrap text-xs text-muted-foreground"
          title={fullPath}
        >
          {fullPath}
        </span>
        <div className="ml-auto flex items-center">
          {hasSpecialView && result?.kind === 'text' ? (
            <Button
              variant="ghost"
              size="sm"
              disabled={markdownPreviewTooLarge}
              title={
                markdownPreviewTooLarge ? 'Markdown preview is disabled above 300 KB.' : undefined
              }
              onClick={() =>
                void updateTab(tab.id, { viewMode: showingPreview ? 'source' : 'preview' })
              }
            >
              {showingPreview ? 'View source' : 'View preview'}
            </Button>
          ) : null}
        </div>
      </div>
      {conflict ? (
        <div className="flex items-center gap-2 border-b bg-muted px-3 py-2 text-xs">
          <span className="mr-auto">{desktopI18n.t('editor.saveConflict')}</span>
          <Button variant="outline" size="sm" onClick={() => setCompareOpen(true)}>
            Compare
          </Button>
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              const previous = content;
              void resolveWorkingCopyConflict(
                tab.id,
                'reload',
                conflict.diskContent,
                conflict.baseline,
              );
              setConflict(undefined);
              void updateTab(tab.id, {
                dirtyDraftContent: undefined,
                diskBaseline: conflict.baseline,
              });
              toast('Reloaded from disk', {
                action: { label: 'Undo', onClick: () => applyContentChange(previous) },
                duration: 8_000,
              });
            }}
          >
            Reload
          </Button>
          <Button
            variant="ghost"
            size="sm"
            onClick={() => {
              void resolveWorkingCopyConflict(
                tab.id,
                'keep',
                conflict.diskContent,
                conflict.baseline,
              );
              setConflict(undefined);
              void updateTab(tab.id, {
                dirtyDraftContent: content,
                diskBaseline: conflict.baseline,
              });
            }}
          >
            Keep My Edits
          </Button>
        </div>
      ) : null}
      <div className="min-h-0 min-w-0 flex-1 overflow-hidden">{body}</div>
      <Dialog open={compareOpen} onOpenChange={setCompareOpen}>
        <DialogContent className="file-editor-surface flex h-[80vh] w-[90vw] max-w-5xl flex-col gap-0 overflow-hidden bg-background p-0 text-foreground">
          <DialogHeader className="border-b p-4">
            <DialogTitle>File changed on disk</DialogTitle>
            <DialogDescription>
              Disk version on the left, your unsaved edits on the right.
            </DialogDescription>
          </DialogHeader>
          <div className="min-h-0 flex-1">
            {conflict ? (
              <Suspense fallback={<ViewerFallback />}>
                <FileDiffViewer
                  original={conflict.diskContent}
                  modified={content}
                  language={language}
                  modelPath={modelPath}
                />
              </Suspense>
            ) : null}
          </div>
          <DialogFooter className="border-t p-4">
            <Button variant="outline" onClick={() => setCompareOpen(false)}>
              Close
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}

function ViewerFallback() {
  return (
    <div
      className="flex h-full items-center justify-center bg-muted/20 text-xs text-muted-foreground"
      role="status"
    >
      Loading preview...
    </div>
  );
}
