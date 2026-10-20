import { useHostEnvironment } from '@hearth/ui/lib/host-environment';
import { useLayoutEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Cancel01Icon,
  Download01Icon,
  ZoomInAreaIcon,
  ZoomOutAreaIcon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { Button } from '@hearth/ui/components/button';
import {
  Dialog,
  DialogOverlay,
  DialogPortal,
  DialogSurface,
  DialogTitle,
} from '@hearth/ui/components/dialog';
import {
  clampImageTransform,
  fitImage,
  INITIAL_IMAGE_TRANSFORM,
  isImageDrag,
  MAX_IMAGE_ZOOM,
  MIN_IMAGE_ZOOM,
  zoomImage,
  type ImageSize,
  type ImageTransform,
} from './chat-image-transform';

interface ChatImageLightboxProps {
  open: boolean;
  onOpenChange(open: boolean): void;
  source: string;
  name: string;
}

/** A Chat-only image dialog; mounting a fresh stage resets each preview session. */
export function ChatImageLightbox(props: ChatImageLightboxProps) {
  return (
    <Dialog open={props.open} onOpenChange={props.onOpenChange}>
      {props.open ? (
        <DialogPortal>
          <DialogOverlay className="bg-neutral-950/90" />
          <ImageStage {...props} />
        </DialogPortal>
      ) : null}
    </Dialog>
  );
}

function ImageStage({ source, name, onOpenChange }: ChatImageLightboxProps) {
  const { document } = useHostEnvironment();
  const { t } = useTranslation();
  const surfaceRef = useRef<HTMLDivElement>(null);
  const stageRef = useRef<HTMLDivElement>(null);
  const returnFocus = useRef(document.activeElement);
  const [naturalSize, setNaturalSize] = useState<ImageSize>({ width: 0, height: 0 });
  const [stageSize, setStageSize] = useState<ImageSize>({ width: 0, height: 0 });
  const [transform, setTransform] = useState<ImageTransform>(INITIAL_IMAGE_TRANSFORM);
  const [dragging, setDragging] = useState(false);
  const fitted = fitImage(naturalSize, stageSize);
  const geometry = useRef({ fitted, stageSize });
  geometry.current = { fitted, stageSize };
  const drag = useRef<{ id: number; x: number; y: number; transform: ImageTransform } | null>(null);
  const suppressClick = useRef(false);

  useLayoutEffect(() => {
    const stage = stageRef.current;
    if (!stage) return;
    const observer = new ResizeObserver(() => {
      const { width, height } = stage.getBoundingClientRect();
      setStageSize({ width, height });
    });
    observer.observe(stage);
    return () => observer.disconnect();
  }, []);

  useLayoutEffect(() => {
    setTransform((current) => clampImageTransform(current, fitted, stageSize));
  }, [fitted.width, fitted.height, stageSize.width, stageSize.height]);

  useLayoutEffect(() => {
    const surface = surfaceRef.current;
    if (!surface) return;
    // Chromium exposes trackpad pinch as Ctrl+wheel. Cancel its default page zoom locally.
    const wheel = (event: WheelEvent) => {
      event.preventDefault();
      const { fitted: image, stageSize: stage } = geometry.current;
      if (event.ctrlKey) {
        const bounds = stageRef.current!.getBoundingClientRect();
        const delta =
          event.deltaY * (event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? stage.height : 1);
        setTransform((current) =>
          zoomImage(
            current,
            Math.exp(-delta * 0.01),
            {
              x: event.clientX - bounds.left - bounds.width / 2,
              y: event.clientY - bounds.top - bounds.height / 2,
            },
            image,
            stage,
          ),
        );
      } else {
        const unit = event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? stage.height : 1;
        setTransform((current) =>
          clampImageTransform(
            {
              ...current,
              x: current.x - event.deltaX * unit,
              y: current.y - event.deltaY * unit,
            },
            image,
            stage,
          ),
        );
      }
    };
    surface.addEventListener('wheel', wheel, { passive: false });
    return () => surface.removeEventListener('wheel', wheel);
  }, []);

  const adjust = (factor: number) =>
    setTransform((current) => zoomImage(current, factor, { x: 0, y: 0 }, fitted, stageSize));
  const dismissBackdrop = (event: React.MouseEvent<HTMLDivElement>) => {
    if (suppressClick.current) {
      suppressClick.current = false;
      return;
    }
    if (event.target === event.currentTarget) onOpenChange(false);
  };
  const download = () => {
    const link = document.createElement('a');
    link.href = source;
    link.download = name;
    link.click();
  };
  const controlClass =
    'rounded-full bg-neutral-50 text-neutral-900 hover:bg-neutral-200 focus-visible:ring-neutral-50';

  return (
    <DialogSurface
      ref={surfaceRef}
      aria-describedby={undefined}
      data-chat-image-lightbox
      className="fixed inset-0 z-50 flex touch-none items-center justify-center overflow-hidden px-12 py-20 text-[length:var(--ui-font-size)] outline-none"
      onClick={dismissBackdrop}
      onCloseAutoFocus={(event) => {
        event.preventDefault();
        if (returnFocus.current instanceof HTMLElement && returnFocus.current.isConnected)
          returnFocus.current.focus();
      }}
    >
      <DialogTitle className="sr-only">{name}</DialogTitle>
      <div
        ref={stageRef}
        data-image-stage
        className="relative h-full w-full"
        onClick={dismissBackdrop}
      >
        <img
          src={source}
          alt={name}
          draggable={false}
          onLoad={(event) =>
            setNaturalSize({
              width: event.currentTarget.naturalWidth,
              height: event.currentTarget.naturalHeight,
            })
          }
          className="absolute top-1/2 left-1/2 max-w-none touch-none rounded-lg select-none"
          style={{
            width: fitted.width,
            height: fitted.height,
            // Keep continuous pinch updates composited to avoid stale fractional-scale edges.
            willChange: 'transform',
            transform: `translate(-50%, -50%) translate(${transform.x}px, ${transform.y}px) scale(${transform.zoom})`,
            cursor: transform.zoom > 1 ? (dragging ? 'grabbing' : 'grab') : 'default',
          }}
          onPointerDown={(event) => {
            if (event.button !== 0 || transform.zoom <= 1) return;
            suppressClick.current = false;
            drag.current = { id: event.pointerId, x: event.clientX, y: event.clientY, transform };
            event.currentTarget.setPointerCapture(event.pointerId);
            setDragging(true);
            event.preventDefault();
          }}
          onPointerMove={(event) => {
            const start = drag.current;
            if (!start || start.id !== event.pointerId) return;
            if (isImageDrag(start, { x: event.clientX, y: event.clientY }))
              suppressClick.current = true;
            setTransform(
              clampImageTransform(
                {
                  ...start.transform,
                  x: start.transform.x + event.clientX - start.x,
                  y: start.transform.y + event.clientY - start.y,
                },
                fitted,
                stageSize,
              ),
            );
          }}
          onPointerUp={(event) => {
            if (drag.current?.id !== event.pointerId) return;
            drag.current = null;
            setDragging(false);
            event.currentTarget.releasePointerCapture(event.pointerId);
          }}
          onLostPointerCapture={() => {
            drag.current = null;
            setDragging(false);
          }}
        />
      </div>
      <div className="absolute top-4 right-4 flex gap-2">
        <Button
          className={controlClass}
          size="icon"
          onClick={download}
          aria-label={t('chatImagePreview.download')}
          title={t('chatImagePreview.download')}
        >
          <HugeiconsIcon icon={Download01Icon} />
        </Button>
        <Button
          className={controlClass}
          size="icon"
          onClick={() => onOpenChange(false)}
          aria-label={t('chatComposer.close')}
          title={t('chatComposer.close')}
        >
          <HugeiconsIcon icon={Cancel01Icon} />
        </Button>
      </div>
      <div className="absolute bottom-6 left-1/2 flex -translate-x-1/2 items-center gap-1 rounded-full bg-neutral-50 p-1 text-neutral-900">
        <Button
          className="rounded-full text-neutral-900 hover:bg-neutral-200"
          variant="ghost"
          size="icon"
          disabled={transform.zoom <= MIN_IMAGE_ZOOM}
          onClick={() => adjust(1 / 1.25)}
          aria-label={t('browser.zoomOut')}
        >
          <HugeiconsIcon icon={ZoomOutAreaIcon} />
        </Button>
        <Button
          variant="ghost"
          className="min-w-16 rounded-full text-[length:var(--ui-font-size)] tabular-nums text-neutral-900 hover:bg-neutral-200"
          onClick={() => setTransform(INITIAL_IMAGE_TRANSFORM)}
          aria-label={t('browser.resetZoom')}
          title={t('browser.resetZoom')}
        >
          {Math.round(transform.zoom * 100)}%
        </Button>
        <Button
          className="rounded-full text-neutral-900 hover:bg-neutral-200"
          variant="ghost"
          size="icon"
          disabled={transform.zoom >= MAX_IMAGE_ZOOM}
          onClick={() => adjust(1.25)}
          aria-label={t('browser.zoomIn')}
        >
          <HugeiconsIcon icon={ZoomInAreaIcon} />
        </Button>
      </div>
    </DialogSurface>
  );
}
