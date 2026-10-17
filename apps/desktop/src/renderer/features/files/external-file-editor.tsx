import { userErrorMessage } from '../../user-error-message';
import { MarkdownPreview } from './markdown-preview';
import type { ExternalFileAccess, FileTab } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { toast } from '@hearth/ui/components/sonner';
import { Skeleton } from '@hearth/ui/components/skeleton';
import { lazy, Suspense, useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useAppStore } from '../../store/app-store';
import { consumeExternalFileAccess, useExternalFileAccessRevision } from './external-file-resource';
import { openExternalFilePreview, usePreviewRuntimeRevision } from './file-preview-resource';
import { detectLanguage, editorKind } from './language';
import { disposeFileModels } from './monaco-lazy';

const FileMonacoEditor = lazy(() =>
  import('./monaco-editor').then((module) => ({ default: module.FileMonacoEditor })),
);
const ImageViewer = lazy(() =>
  import('./image-viewer').then((module) => ({ default: module.ImageViewer })),
);
const PdfViewer = lazy(() =>
  import('./pdf-viewer').then((module) => ({ default: module.PdfViewer })),
);
const CsvViewer = lazy(() =>
  import('./csv-viewer').then((module) => ({ default: module.CsvViewer })),
);
const NotebookViewer = lazy(() =>
  import('./notebook-viewer').then((module) => ({ default: module.NotebookViewer })),
);
const MermaidViewer = lazy(() =>
  import('./mermaid-viewer').then((module) => ({ default: module.MermaidViewer })),
);
const ignoreChange = () => {};

/** External tabs own read-only access independently of workspace working copies and save queues. */
export function ExternalFileEditor({ tab }: { tab: FileTab }) {
  const { t } = useTranslation();
  const [access, setAccess] = useState<ExternalFileAccess>();
  const [failed, setFailed] = useState(false);
  const [retry, setRetry] = useState(0);
  const revision = usePreviewRuntimeRevision();
  const accessRevision = useExternalFileAccessRevision(tab.id);
  const navigationTarget = useAppStore((state) => state.fileNavigationTargets[tab.id]);
  const updateTab = useAppStore((state) => state.updateFileTab);
  const modelPath = `file:///hearth/${encodeURIComponent(tab.workspaceId)}/external/${tab.id}`;
  useEffect(() => {
    let active = true;
    let owned: ExternalFileAccess | undefined;
    setAccess(undefined);
    setFailed(false);
    const pending = consumeExternalFileAccess(tab.id);
    void (
      pending
        ? Promise.resolve(pending)
        : window.hearth.files.external.open(tab.workspaceId, tab.externalPath!)
    )
      .then((value) => {
        if (!value) {
          if (active) {
            setFailed(true);
            toast.error(t('chatFileLink.accessCancelled'), { id: `external-file:${tab.id}` });
          }
          return;
        }
        owned = value;
        if (active) {
          setAccess(value);
          if (value.result.kind === 'unsupported-binary')
            toast.error(t('chatFileLink.unsupportedBinary'), { id: `external-file:${tab.id}` });
        } else void window.hearth.files.external.close(value.accessId).catch(() => undefined);
      })
      .catch((reason) => {
        if (active) {
          setFailed(true);
          toast.error(userErrorMessage(reason, 'userErrors.files'), {
            id: `external-file:${tab.id}`,
          });
        }
      });
    return () => {
      active = false;
      if (owned) void window.hearth.files.external.close(owned.accessId).catch(() => undefined);
    };
  }, [accessRevision, retry, revision, tab.id, tab.externalPath, tab.workspaceId, t]);
  useEffect(
    () => () => {
      window.setTimeout(() => {
        if (!useAppStore.getState().workspaceSession?.tabs.some((entry) => entry.id === tab.id))
          disposeFileModels(modelPath);
      });
    },
    [modelPath, tab.id],
  );
  const openPreview = useCallback(() => {
    if (!access) throw new Error('External file access expired.');
    return openExternalFilePreview(access.accessId);
  }, [access]);
  const result = access?.result;
  const kind = editorKind(tab.externalPath!);
  const hasPreview =
    result?.kind === 'text' &&
    (kind === 'csv' ||
      kind === 'mermaid' ||
      kind === 'notebook' ||
      (kind === 'markdown' && result.size <= 300 * 1024));
  const fallback = <Skeleton className="h-full w-full rounded-none" />;
  let body;
  if (failed)
    body = (
      <div className="flex h-full items-center justify-center p-4">
        <Button variant="outline" size="sm" onClick={() => setRetry((value) => value + 1)}>
          {t('chatFileLink.retry')}
        </Button>
      </div>
    );
  else if (!result) body = fallback;
  else if (result.kind === 'unsupported-binary') body = null;
  else if (result.kind === 'binary-preview')
    body =
      result.mimeType === 'application/pdf' ? (
        <PdfViewer
          workspaceId={tab.workspaceId}
          relativePath={tab.relativePath}
          version={result.etag}
          stateKey={`${tab.workspaceId}:${tab.id}:pdf`}
          openPreview={openPreview}
        />
      ) : (
        <ImageViewer
          workspaceId={tab.workspaceId}
          filePath={tab.externalPath!}
          version={result.etag}
          stateKey={`${tab.workspaceId}:${tab.id}:image`}
          openPreview={openPreview}
        />
      );
  else if (hasPreview && tab.viewMode === 'preview')
    body =
      kind === 'markdown' ? (
        <MarkdownPreview
          workspaceId={tab.workspaceId}
          relativePath={tab.relativePath}
          externalPath={tab.externalPath}
          content={result.content}
          stateKey={`${tab.workspaceId}:${tab.id}:markdown`}
        />
      ) : kind === 'notebook' ? (
        <NotebookViewer
          workspaceId={tab.workspaceId}
          relativePath={tab.relativePath}
          externalPath={tab.externalPath}
          modelPath={modelPath}
          stateKey={`${tab.workspaceId}:${tab.id}:notebook`}
          content={result.content}
          readOnly
          onChange={() => result.content}
          onSave={async () => false}
        />
      ) : kind === 'csv' ? (
        <CsvViewer
          content={result.content}
          filePath={tab.externalPath!}
          stateKey={`${tab.workspaceId}:${tab.id}:csv`}
        />
      ) : (
        <MermaidViewer content={result.content} stateKey={`${tab.workspaceId}:${tab.id}:mermaid`} />
      );
  else
    body = (
      <FileMonacoEditor
        modelPath={modelPath}
        language={detectLanguage(tab.externalPath!)}
        content={result.content}
        readOnly
        workspaceFileContext={false}
        navigationTarget={navigationTarget}
        onChange={ignoreChange}
      />
    );
  return (
    <div
      data-editor-shortcut-surface
      data-workspace-tab-anchor={tab.id}
      className="file-editor-surface flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-background text-foreground"
    >
      <div className="flex h-10 shrink-0 items-center gap-2 border-b px-2">
        <span className="min-w-0 flex-1 truncate text-muted-foreground" title={tab.externalPath}>
          {tab.externalPath}
        </span>
        <span className="shrink-0 text-muted-foreground">{t('chatFileLink.readOnly')}</span>
        {hasPreview && (
          <Button
            variant="ghost"
            size="sm"
            onClick={() =>
              void updateTab(tab.id, { viewMode: tab.viewMode === 'source' ? 'preview' : 'source' })
            }
          >
            {t(tab.viewMode === 'source' ? 'chatFileLink.viewPreview' : 'chatFileLink.viewSource')}
          </Button>
        )}
      </div>
      <Suspense fallback={fallback}>{body}</Suspense>
    </div>
  );
}
