import { useEffect, useRef, useState } from 'react';
import {
  Cancel01Icon,
  CursorPointer01Icon,
  Delete02Icon,
  Edit02Icon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import type { BrowserTab, ChatContext, ChatImage, ThreadId } from '@hearth/contracts';
import { Badge } from '@hearth/ui/components/badge';
import { Button } from '@hearth/ui/components/button';
import { Popover, PopoverAnchor, PopoverContent } from '@hearth/ui/components/popover';
import { cn } from '@hearth/ui/lib/utils';
import { useTranslation } from 'react-i18next';
import { useAppStore } from '../../store/app-store';
import { BrowserAnnotationCommentTextarea } from '../browser/browser-annotation-comment-textarea';
import { browserAnnotationSelectionForEdit } from '../browser/browser-annotation-context';
import { useBrowserWorkspaceState } from '../browser/browser-workspace-state';
import { navigateWorkspace } from '../detached-tabs/workspace-navigation';

interface BrowserAnnotationAttachmentsProps {
  threadId: ThreadId;
  contexts: ChatContext[];
  images: ChatImage[];
  variant?: 'composer' | 'message';
  onEdit?: (contextId: string, comment: string) => void;
  onRemove?: (contextId: string) => void;
  onRemoveAll?: () => void;
}

/** Groups durable Browser annotations while retaining access to each comment and screenshot. */
export function BrowserAnnotationAttachments({
  threadId,
  contexts,
  images,
  variant = 'composer',
  onEdit,
  onRemove,
  onRemoveAll,
}: BrowserAnnotationAttachmentsProps) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [hovered, setHovered] = useState(false);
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
  const startEditing = (context: ChatContext) => {
    const annotation = context.browserAnnotation!;
    const model = useAppStore.getState();
    const workspaceId = model.chatThreads[threadId]?.snapshot?.thread.workspaceId;
    const session = workspaceId ? model.workspaceSessions[workspaceId] : undefined;
    const sourceTab =
      annotation.sourceTabId &&
      session?.tabs.find(
        (tab): tab is BrowserTab =>
          tab.id === annotation.sourceTabId && tab.kind === 'browser' && tab.status === 'ready',
      );
    const selection = sourceTab ? browserAnnotationSelectionForEdit(context, sourceTab.url) : null;
    if (!session || !sourceTab || !selection) {
      setEditingId(context.id);
      setEditValue(annotation.comment);
      return;
    }
    const request = {
      id: crypto.randomUUID(),
      tabId: sourceTab.id,
      threadId,
      contextId: context.id,
      annotation: selection,
    };
    setOpen(false);
    void navigateWorkspace(session.workspaceId, async () => {
      useBrowserWorkspaceState.getState().requestAnnotationEdit(session.workspaceId, request);
      try {
        await useAppStore.getState().activateTab(sourceTab.id);
      } catch {
        useBrowserWorkspaceState.getState().clearAnnotationEdit(session.workspaceId, request.id);
        setEditingId(context.id);
        setEditValue(annotation.comment);
        setOpen(true);
      }
    });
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
        <div
          className="group/annotation relative shrink-0"
          onPointerEnter={() => {
            setHovered(true);
            cancelClose();
            setOpen(true);
          }}
          onPointerLeave={() => {
            setHovered(false);
            scheduleClose();
          }}
        >
          <Button
            type="button"
            variant="outline"
            size="sm"
            className={cn(variant === 'message' ? 'h-12' : 'h-9', 'rounded-xl')}
            aria-haspopup="dialog"
            aria-expanded={open}
            onClick={() => setOpen(true)}
            onFocus={() => setOpen(true)}
            onPointerEnter={() => {
              setHovered(true);
              cancelClose();
              setOpen(true);
            }}
          >
            <HugeiconsIcon icon={CursorPointer01Icon} data-icon="inline-start" />
            {t('chatComposer.annotationCount', { count: contexts.length })}
          </Button>
          {onRemoveAll ? (
            <span
              className={cn(
                'absolute inset-y-0 right-1 z-10 flex items-center transition-opacity motion-reduce:transition-none group-focus-within/annotation:opacity-100',
                hovered || open ? 'opacity-100' : 'pointer-events-none opacity-0',
              )}
            >
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                className="rounded-full bg-background hover:bg-background focus-visible:bg-state-hover focus-visible:outline-transparent"
                aria-label={t('chatComposer.removeAllAnnotations')}
                onPointerEnter={cancelClose}
                onClick={(event) => {
                  event.stopPropagation();
                  setOpen(false);
                  onRemoveAll();
                }}
              >
                <HugeiconsIcon icon={Cancel01Icon} />
              </Button>
            </span>
          ) : null}
        </div>
      </PopoverAnchor>
      <PopoverContent
        side="top"
        align="start"
        sideOffset={8}
        className="app-scrollbar max-h-[min(520px,calc(100vh-80px))] w-[min(360px,calc(100vw-32px))] gap-0 overflow-y-auto p-2"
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
              className={index ? 'border-t border-edge px-2 py-3' : 'px-2 pb-3 pt-1'}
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
                      onClick={() => startEditing(context)}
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
                  <BrowserAnnotationCommentTextarea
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
