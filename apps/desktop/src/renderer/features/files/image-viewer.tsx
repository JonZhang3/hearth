import { userErrorMessage } from '../../user-error-message';
import { useTranslation } from 'react-i18next';
import { toast } from '@hearth/ui/components/sonner';
import {
  Cancel01Icon,
  Image01Icon,
  ZoomInAreaIcon,
  ZoomOutAreaIcon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { Button } from '@hearth/ui/components/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
} from '@hearth/ui/components/dialog';
import type { WorkspaceId } from '@hearth/contracts';
import {
  openFilePreview,
  readPreviewBlob,
  usePreviewRuntimeRevision,
} from './file-preview-resource';
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import {
  readImageViewerSessionState,
  writeImageViewerSessionState,
} from './file-viewer-session-state';

const MIN_ZOOM = 0.25;
const MAX_ZOOM = 8;
const ZOOM_STEP = 1.25;

/** Displays a bounded binary image with shared inline and modal zoom controls. */
export function ImageViewer({
  workspaceId,
  version,
  filePath,
  stateKey,
  openPreview,
}: {
  workspaceId: WorkspaceId;
  version: string;
  filePath: string;
  stateKey: string;
  openPreview?: () => Promise<import('./file-preview-resource').OpenFilePreview>;
}) {
  const { t } = useTranslation();
  const runtimeRevision = usePreviewRuntimeRevision();
  const restored = useMemo(() => readImageViewerSessionState(stateKey), [stateKey]);
  const [zoom, setZoom] = useState(restored?.zoom ?? 1);
  const [open, setOpen] = useState(false);
  const viewportRef = useRef<HTMLDivElement>(null);
  const zoomRef = useRef(zoom);
  zoomRef.current = zoom;
  useLayoutEffect(() => {
    if (restored) {
      viewportRef.current?.scrollTo({ left: restored.scroll.left, top: restored.scroll.top });
    }
    return () =>
      writeImageViewerSessionState(stateKey, {
        scroll: {
          left: viewportRef.current?.scrollLeft ?? 0,
          top: viewportRef.current?.scrollTop ?? 0,
        },
        zoom: zoomRef.current,
      });
  }, [restored, stateKey]);
  const [source, setSource] = useState<string>();
  useEffect(() => {
    const controller = new AbortController();
    let url: string | undefined;
    setSource(undefined);
    void (openPreview ? openPreview() : openFilePreview(workspaceId, filePath))
      .then((preview) => readPreviewBlob(preview, controller.signal))
      .then((blob) => {
        if (controller.signal.aborted) return;
        url = URL.createObjectURL(blob);
        setSource(url);
      })
      .catch((reason) => {
        if (!controller.signal.aborted)
          toast.error(userErrorMessage(reason, 'userErrors.preview'), {
            id: `image-preview:${stateKey}`,
          });
      });
    return () => {
      controller.abort();
      if (url) URL.revokeObjectURL(url);
    };
  }, [openPreview, runtimeRevision, workspaceId, filePath, version]);
  const name = filePath.replaceAll('\\', '/').split('/').at(-1) ?? filePath;
  const adjust = (factor: number): void =>
    setZoom((current) => Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, current * factor)));
  const controls = (
    <div className="flex items-center gap-1">
      <Button
        variant="ghost"
        size="icon-sm"
        aria-label="Zoom out"
        onClick={() => adjust(1 / ZOOM_STEP)}
      >
        <HugeiconsIcon icon={ZoomOutAreaIcon} />
      </Button>
      <span className="w-12 text-center text-xs tabular-nums">{Math.round(zoom * 100)}%</span>
      <Button variant="ghost" size="icon-sm" aria-label="Zoom in" onClick={() => adjust(ZOOM_STEP)}>
        <HugeiconsIcon icon={ZoomInAreaIcon} />
      </Button>
      <Button variant="ghost" size="sm" onClick={() => setZoom(1)}>
        Reset
      </Button>
    </div>
  );
  const image = (
    <div className="flex min-h-full min-w-full items-center justify-center p-4">
      {source ? (
        <img
          src={source}
          alt={name}
          onError={() =>
            toast.error(t('chatResponse.imageUnavailable'), { id: `image-preview:${stateKey}` })
          }
          className="block max-w-none object-contain"
          style={{ width: `${zoom * 100}%`, maxHeight: zoom <= 1 ? '100%' : undefined }}
        />
      ) : null}
    </div>
  );
  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="flex items-center justify-between border-b px-3 py-1.5">
        <div className="flex min-w-0 items-center gap-2 text-sm">
          <HugeiconsIcon icon={Image01Icon} />
          <span className="truncate">{name}</span>
        </div>
        {controls}
        <Button variant="ghost" size="sm" onClick={() => setOpen(true)}>
          Open
        </Button>
      </div>
      <div ref={viewportRef} className="min-h-0 flex-1 overflow-auto">
        {image}
      </div>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent
          className="file-editor-surface flex h-[80vh] w-[70vw] max-w-[70vw] flex-col gap-0 overflow-hidden bg-background p-0 text-foreground"
          showCloseButton={false}
        >
          <DialogTitle className="sr-only">{name}</DialogTitle>
          <DialogDescription className="sr-only">Full-size image preview</DialogDescription>
          <div className="flex items-center justify-between border-b px-3 py-2">
            <span className="truncate text-sm font-medium">{name}</span>
            <Button variant="ghost" size="sm" onClick={() => setOpen(false)}>
              <HugeiconsIcon icon={Cancel01Icon} data-icon="inline-start" />
              Close
            </Button>
          </div>
          <div className="min-h-0 flex-1 overflow-auto">{image}</div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
