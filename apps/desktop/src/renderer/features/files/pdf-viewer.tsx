import { userErrorMessage } from '../../user-error-message';
import { FILE_PREVIEW_CHUNK_BYTES, type WorkspaceId } from '@hearth/contracts';
import {
  openFilePreview,
  usePreviewRuntimeRevision,
  type OpenFilePreview,
} from './file-preview-resource';
import { Search01Icon, ZoomInAreaIcon, ZoomOutAreaIcon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { Button } from '@hearth/ui/components/button';
import { Input } from '@hearth/ui/components/input';
import * as pdfjs from 'pdfjs-dist';
import {
  EventBus,
  PDFFindController,
  PDFLinkService,
  PDFViewer as PdfJsViewer,
} from 'pdfjs-dist/web/pdf_viewer.mjs';
import 'pdfjs-dist/web/pdf_viewer.css';
import workerUrl from 'pdfjs-dist/build/pdf.worker.min.mjs?url';
import { useEffect, useMemo, useRef, useState } from 'react';
import { readPdfViewerSessionState, writePdfViewerSessionState } from './file-viewer-session-state';

pdfjs.GlobalWorkerOptions.workerSrc = workerUrl;
const MIN_SCALE = 0.25;
const MAX_SCALE = 5;
/** Renders PDF.js with local workers and tears down document, search, and layout resources. */
export function PdfViewer({
  workspaceId,
  relativePath,
  version,
  stateKey,
  openPreview,
}: {
  workspaceId: WorkspaceId;
  relativePath: string;
  version: string;
  stateKey: string;
  openPreview?: () => Promise<import('./file-preview-resource').OpenFilePreview>;
}) {
  const runtimeRevision = usePreviewRuntimeRevision();
  const restored = useMemo(() => readPdfViewerSessionState(stateKey), [stateKey]);
  const containerRef = useRef<HTMLDivElement>(null);
  const viewerRef = useRef<HTMLDivElement>(null);
  const pdfViewerRef = useRef<PdfJsViewer | null>(null);
  const findRef = useRef<PDFFindController | null>(null);
  const [scale, setScale] = useState(restored?.scale ?? 1);
  const [query, setQuery] = useState(restored?.query ?? '');
  const [error, setError] = useState<string>();
  const queryRef = useRef(query);
  const scaleRef = useRef(scale);
  queryRef.current = query;
  scaleRef.current = scale;

  useEffect(() => {
    setError(undefined);
    const container = containerRef.current;
    const viewerElement = viewerRef.current;
    if (!container || !viewerElement) return;
    let cancelled = false;
    const saved = readPdfViewerSessionState(stateKey) ?? restored;
    const eventBus = new EventBus();
    const linkService = new PDFLinkService({ eventBus });
    const find = new PDFFindController({ eventBus, linkService });
    const viewer = new PdfJsViewer({
      container,
      viewer: viewerElement,
      eventBus,
      linkService,
      findController: find,
      textLayerMode: 1,
    });
    linkService.setViewer(viewer);
    findRef.current = find;
    pdfViewerRef.current = viewer;
    let loadingTask: pdfjs.PDFDocumentLoadingTask | undefined;
    let preview: OpenFilePreview | undefined;
    const opening = (openPreview ? openPreview() : openFilePreview(workspaceId, relativePath)).then(
      async (opened) => {
        preview = opened;
        if (cancelled) {
          await opened.close();
          return;
        }
        const fail = (reason: unknown) => {
          if (!cancelled) setError(userErrorMessage(reason, 'userErrors.preview'));
          void loadingTask?.destroy();
          void opened.close();
        };
        const range = new pdfjs.PDFDataRangeTransport(opened.resource.size, null);
        range.requestDataRange = (begin, end) => {
          void (async () => {
            for (let offset = begin; offset < end; offset += FILE_PREVIEW_CHUNK_BYTES) {
              const chunk = await opened.read(
                offset,
                Math.min(FILE_PREVIEW_CHUNK_BYTES, end - offset),
              );
              if (cancelled) return;
              range.onDataRange(offset, chunk);
            }
          })().catch(fail);
        };
        range.abort = () => {
          void opened.close();
        };
        loadingTask = pdfjs.getDocument({
          range,
          rangeChunkSize: FILE_PREVIEW_CHUNK_BYTES,
          disableAutoFetch: true,
          disableStream: true,
        });
        return loadingTask.promise;
      },
    );
    const onScroll = (): void =>
      writePdfViewerSessionState(stateKey, {
        page: viewer.currentPageNumber,
        top: container.scrollTop,
        query: queryRef.current,
        scale: viewer.currentScale,
      });
    container.addEventListener('scroll', onScroll, { passive: true });
    const observer = new ResizeObserver(() => {
      if (container.clientWidth > 0 && viewer.pdfDocument) viewer.currentScaleValue = 'page-width';
    });
    observer.observe(container);
    void opening
      .then((document) => {
        if (!document) return;
        if (cancelled) return loadingTask?.destroy();
        viewer.setDocument(document);
        linkService.setDocument(document);
        find.setDocument(document);
        if (saved) viewer.currentScale = saved.scale;
        else viewer.currentScaleValue = 'page-width';
        if (saved)
          requestAnimationFrame(() => {
            if (cancelled) return;
            viewer.currentPageNumber = Math.min(saved.page, document.numPages);
            container.scrollTop = saved.top;
          });
        setScale(viewer.currentScale);
        return undefined;
      })
      .catch((reason) => {
        if (!cancelled) setError(userErrorMessage(reason, 'userErrors.preview'));
        void loadingTask?.destroy();
        void preview?.close();
      });
    return () => {
      cancelled = true;
      writePdfViewerSessionState(stateKey, {
        page: viewer.currentPageNumber,
        top: container.scrollTop,
        query: queryRef.current,
        scale: viewer.currentScale || scaleRef.current,
      });
      observer.disconnect();
      viewer.cleanup();
      linkService.setDocument(null);
      container.removeEventListener('scroll', onScroll);
      void loadingTask?.destroy();
      void preview?.close();
      pdfViewerRef.current = null;
      findRef.current = null;
    };
  }, [openPreview, runtimeRevision, workspaceId, relativePath, version, restored, stateKey]);

  const zoom = (factor: number): void => {
    const viewer = pdfViewerRef.current;
    if (!viewer) return;
    const next = Math.min(MAX_SCALE, Math.max(MIN_SCALE, viewer.currentScale * factor));
    viewer.currentScale = next;
    setScale(next);
  };
  const find = (): void => {
    if (!findRef.current) return;
    const viewer = pdfViewerRef.current;
    viewer?.eventBus.dispatch('find', {
      source: viewer,
      type: '',
      query,
      caseSensitive: false,
      entireWord: false,
      highlightAll: true,
      findPrevious: false,
      matchDiacritics: false,
    });
  };
  return (
    <div className="relative flex h-full min-h-0 flex-col">
      {error ? (
        <div className="absolute inset-0 z-10 flex items-center justify-center bg-background p-4 text-sm text-destructive">
          {error}
        </div>
      ) : null}
      <div className="flex items-center gap-2 border-b px-3 py-1.5">
        <Input
          className="h-8 max-w-64"
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === 'Enter') find();
          }}
          placeholder="Find in PDF"
        />
        <Button variant="ghost" size="icon-sm" aria-label="Find" onClick={find}>
          <HugeiconsIcon icon={Search01Icon} />
        </Button>
        <div className="ml-auto flex items-center gap-1">
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label="Zoom out"
            onClick={() => zoom(1 / 1.25)}
          >
            <HugeiconsIcon icon={ZoomOutAreaIcon} />
          </Button>
          <span className="w-12 text-center text-xs tabular-nums">{Math.round(scale * 100)}%</span>
          <Button variant="ghost" size="icon-sm" aria-label="Zoom in" onClick={() => zoom(1.25)}>
            <HugeiconsIcon icon={ZoomInAreaIcon} />
          </Button>
          <Button
            variant="ghost"
            size="sm"
            onClick={() => {
              if (pdfViewerRef.current) pdfViewerRef.current.currentScaleValue = 'page-width';
            }}
          >
            Fit width
          </Button>
        </div>
      </div>
      <div
        ref={containerRef}
        className="absolute inset-x-0 bottom-0 top-11 overflow-auto bg-muted/20"
      >
        <div ref={viewerRef} className="pdfViewer" />
      </div>
    </div>
  );
}
