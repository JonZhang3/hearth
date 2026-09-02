import { Search01Icon, ZoomInAreaIcon, ZoomOutAreaIcon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { Button } from '@hearth/ui/components/button';
import { Input } from '@hearth/ui/components/input';
import * as pdfjs from 'pdfjs-dist';
import { EventBus, PDFFindController, PDFLinkService, PDFViewer as PdfJsViewer } from 'pdfjs-dist/web/pdf_viewer.mjs';
import 'pdfjs-dist/web/pdf_viewer.css';
import workerUrl from 'pdfjs-dist/build/pdf.worker.min.mjs?url';
import { useEffect, useMemo, useRef, useState } from 'react';

pdfjs.GlobalWorkerOptions.workerSrc = workerUrl;
const MIN_SCALE = 0.25;
const MAX_SCALE = 5;
const positions = new Map<string, { page: number; top: number }>();

function rememberPosition(key: string, value: { page: number; top: number }): void {
  positions.delete(key);
  positions.set(key, value);
  while (positions.size > 20) positions.delete(positions.keys().next().value!);
}

/** Renders PDF.js with local workers and tears down document, search, and layout resources. */
export function PdfViewer({ contentBase64, filePath }: { contentBase64: string; filePath: string }) {
  const containerRef = useRef<HTMLDivElement>(null);
  const viewerRef = useRef<HTMLDivElement>(null);
  const pdfViewerRef = useRef<PdfJsViewer | null>(null);
  const findRef = useRef<PDFFindController | null>(null);
  const [scale, setScale] = useState(1);
  const [query, setQuery] = useState('');
  const [error, setError] = useState<string>();
  const bytes = useMemo(() => {
    const binary = atob(contentBase64.replace(/\s/g, ''));
    return Uint8Array.from(binary, (char) => char.charCodeAt(0));
  }, [contentBase64]);

  useEffect(() => {
    const container = containerRef.current;
    const viewerElement = viewerRef.current;
    if (!container || !viewerElement) return;
    let cancelled = false;
    const eventBus = new EventBus();
    const linkService = new PDFLinkService({ eventBus });
    const find = new PDFFindController({ eventBus, linkService });
    const viewer = new PdfJsViewer({ container, viewer: viewerElement, eventBus, linkService, findController: find, textLayerMode: 1 });
    linkService.setViewer(viewer);
    findRef.current = find;
    pdfViewerRef.current = viewer;
    const loadingTask = pdfjs.getDocument({ data: bytes });
    const onScroll = (): void => rememberPosition(filePath, { page: viewer.currentPageNumber, top: container.scrollTop });
    container.addEventListener('scroll', onScroll, { passive: true });
    const observer = new ResizeObserver(() => {
      if (container.clientWidth > 0 && viewer.pdfDocument) viewer.currentScaleValue = 'page-width';
    });
    observer.observe(container);
    void loadingTask.promise.then((document) => {
      if (cancelled) return loadingTask.destroy();
      viewer.setDocument(document);
      linkService.setDocument(document);
      find.setDocument(document);
      viewer.currentScaleValue = 'page-width';
      const saved = positions.get(filePath);
      if (saved) requestAnimationFrame(() => { viewer.currentPageNumber = Math.min(saved.page, document.numPages); container.scrollTop = saved.top; });
      setScale(viewer.currentScale);
      return undefined;
    }).catch((reason) => { if (!cancelled) setError(reason instanceof Error ? reason.message : String(reason)); });
    return () => {
      cancelled = true;
      rememberPosition(filePath, { page: viewer.currentPageNumber, top: container.scrollTop });
      observer.disconnect();
      container.removeEventListener('scroll', onScroll);
      void loadingTask.destroy();
      pdfViewerRef.current = null;
      findRef.current = null;
    };
  }, [bytes, filePath]);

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
  if (error) return <div className="flex h-full items-center justify-center p-4 text-sm text-destructive">{error}</div>;
  return <div className="relative flex h-full min-h-0 flex-col">
    <div className="flex items-center gap-2 border-b px-3 py-1.5"><Input className="h-8 max-w-64" value={query} onChange={(event) => setQuery(event.target.value)} onKeyDown={(event) => { if (event.key === 'Enter') find(); }} placeholder="Find in PDF" /><Button variant="ghost" size="icon-sm" aria-label="Find" onClick={find}><HugeiconsIcon icon={Search01Icon} /></Button><div className="ml-auto flex items-center gap-1"><Button variant="ghost" size="icon-sm" aria-label="Zoom out" onClick={() => zoom(1 / 1.25)}><HugeiconsIcon icon={ZoomOutAreaIcon} /></Button><span className="w-12 text-center text-xs tabular-nums">{Math.round(scale * 100)}%</span><Button variant="ghost" size="icon-sm" aria-label="Zoom in" onClick={() => zoom(1.25)}><HugeiconsIcon icon={ZoomInAreaIcon} /></Button><Button variant="ghost" size="sm" onClick={() => { if (pdfViewerRef.current) pdfViewerRef.current.currentScaleValue = 'page-width'; }}>Fit width</Button></div></div>
    <div ref={containerRef} className="absolute inset-x-0 bottom-0 top-11 overflow-auto bg-muted/20"><div ref={viewerRef} className="pdfViewer" /></div>
  </div>;
}
