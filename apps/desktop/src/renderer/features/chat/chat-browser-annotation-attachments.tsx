import { useEffect, useRef, useState } from 'react';
import {
  Attachment01Icon,
  Cancel01Icon,
  Delete02Icon,
  Edit02Icon,
  Tick02Icon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import type { ChatContext, ChatImage, ThreadId } from '@hearth/contracts';
import { Badge } from '@hearth/ui/components/badge';
import { Button } from '@hearth/ui/components/button';
import { Popover, PopoverAnchor, PopoverContent } from '@hearth/ui/components/popover';
import { Textarea } from '@hearth/ui/components/textarea';
import { useTranslation } from 'react-i18next';

interface BrowserAnnotationAttachmentsProps {
  threadId: ThreadId;
  contexts: ChatContext[];
  images: ChatImage[];
  onEdit?: (contextId: string, comment: string) => void;
  onRemove?: (contextId: string) => void;
}

/** Groups durable Browser annotations while retaining access to each comment and screenshot. */
export function BrowserAnnotationAttachments({
  threadId,
  contexts,
  images,
  onEdit,
  onRemove,
}: BrowserAnnotationAttachmentsProps) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [editValue, setEditValue] = useState('');
  const closeTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  useEffect(
    () => () => {
      if (closeTimer.current) clearTimeout(closeTimer.current);
    },
    [],
  );
  const cancelClose = () => {
    if (closeTimer.current) clearTimeout(closeTimer.current);
    closeTimer.current = null;
  };
  const scheduleClose = () => {
    cancelClose();
    if (editingId) return;
    closeTimer.current = setTimeout(() => setOpen(false), 150);
  };
  if (!contexts.length) return null;
  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (!next) setEditingId(null);
      }}
    >
      <PopoverAnchor asChild>
        <Button
          type="button"
          variant="outline"
          size="sm"
          className="h-9 shrink-0 rounded-xl"
          aria-haspopup="dialog"
          aria-expanded={open}
          onClick={() => setOpen(true)}
          onFocus={() => setOpen(true)}
          onPointerEnter={() => {
            cancelClose();
            setOpen(true);
          }}
          onPointerLeave={scheduleClose}
        >
          <HugeiconsIcon icon={Attachment01Icon} data-icon="inline-start" />
          {t('chatComposer.annotationCount', { count: contexts.length })}
        </Button>
      </PopoverAnchor>
      <PopoverContent
        side="top"
        align="start"
        sideOffset={8}
        className="app-scrollbar max-h-[min(520px,calc(100vh-80px))] w-[min(480px,calc(100vw-32px))] gap-0 overflow-y-auto p-2"
        onPointerEnter={cancelClose}
        onPointerLeave={scheduleClose}
        onOpenAutoFocus={(event) => event.preventDefault()}
      >
        {contexts.map((context, index) => {
          const annotation = context.browserAnnotation!;
          const image = images.find(({ id }) => id === annotation.imageId);
          const editing = editingId === context.id;
          return (
            <div
              key={context.id}
              className={index ? 'border-t border-border/70 px-2 py-3' : 'px-2 pb-3 pt-1'}
            >
              <div className="flex min-w-0 items-start gap-2">
                {image ? <BrowserAnnotationThumbnail threadId={threadId} image={image} /> : null}
                <Badge variant="outline" className="mt-1 max-w-32 font-mono">
                  <span className="truncate">{annotation.targetLabel}</span>
                </Badge>
                {onEdit && onRemove ? (
                  <div className="ml-auto flex shrink-0 gap-1">
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-xs"
                      aria-label={t('chatComposer.editAnnotation')}
                      onClick={() => {
                        setEditingId(context.id);
                        setEditValue(annotation.comment);
                      }}
                    >
                      <HugeiconsIcon icon={Edit02Icon} />
                    </Button>
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-xs"
                      aria-label={t('chatComposer.removeAnnotation')}
                      onClick={() => {
                        onRemove(context.id);
                        if (contexts.length === 1) setOpen(false);
                      }}
                    >
                      <HugeiconsIcon icon={Delete02Icon} />
                    </Button>
                  </div>
                ) : null}
              </div>
              {editing && onEdit ? (
                <div className="mt-2 flex flex-col gap-2">
                  <Textarea
                    autoFocus
                    value={editValue}
                    maxLength={16_384}
                    aria-label={t('chatComposer.editAnnotation')}
                    onChange={(event) => setEditValue(event.target.value)}
                    onKeyDown={(event) => {
                      if (event.key === 'Escape') {
                        event.stopPropagation();
                        setEditingId(null);
                      }
                    }}
                  />
                  <div className="flex justify-end gap-1">
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      onClick={() => setEditingId(null)}
                    >
                      <HugeiconsIcon icon={Cancel01Icon} data-icon="inline-start" />
                      {t('chatComposer.cancelAnnotationEdit')}
                    </Button>
                    <Button
                      type="button"
                      size="sm"
                      onClick={() => {
                        onEdit(context.id, editValue);
                        setEditingId(null);
                      }}
                    >
                      <HugeiconsIcon icon={Tick02Icon} data-icon="inline-start" />
                      {t('chatComposer.saveAnnotationEdit')}
                    </Button>
                  </div>
                </div>
              ) : (
                <p className="mt-2 whitespace-pre-wrap break-words text-[length:var(--ui-font-size)]">
                  {annotation.comment || context.label}
                </p>
              )}
            </div>
          );
        })}
      </PopoverContent>
    </Popover>
  );
}

function BrowserAnnotationThumbnail({ threadId, image }: { threadId: ThreadId; image: ChatImage }) {
  const [url, setUrl] = useState('');
  useEffect(() => {
    let active = true;
    void window.hearth.chat
      .action(threadId, { action: 'image.read', id: image.id })
      .then((result) => {
        if (active && result.action === 'image.read')
          setUrl(`data:${result.image.mimeType};base64,${result.image.data}`);
      })
      .catch(() => undefined);
    return () => {
      active = false;
    };
  }, [threadId, image.id]);
  return url ? (
    <img src={url} alt={image.name} className="h-9 w-14 shrink-0 rounded-md border object-cover" />
  ) : (
    <span className="h-9 w-14 shrink-0 rounded-md border bg-muted" aria-hidden="true" />
  );
}
