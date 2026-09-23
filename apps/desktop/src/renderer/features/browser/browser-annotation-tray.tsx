import { Cancel01Icon, CursorPointer01Icon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { CHAT_DRAFT_MAX_IMAGES, type ChatTab, type WorkspaceId } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { toast } from '@hearth/ui/components/sonner';
import { useEffect } from 'react';
import { useTranslation } from 'react-i18next';
import { useAppStore } from '../../store/app-store';
import { requestChatContext } from '../chat/chat-context-target';
import { createBrowserAnnotationChatContext } from './browser-annotation-context';
import { useBrowserWorkspaceState, type PendingBrowserAnnotation } from './browser-workspace-state';

const EMPTY_PENDING_ANNOTATIONS: readonly PendingBrowserAnnotation[] = Object.freeze([]);
const attachmentQueues = new Map<string, Promise<void>>();

function annotationImage(entry: PendingBrowserAnnotation) {
  const dataUrl = entry.annotation.screenshot?.dataUrl;
  return dataUrl
    ? { name: 'browser-annotation.png', data: dataUrl.split(',')[1] ?? '' }
    : undefined;
}

/** Adds one queued annotation to the focused Chat without consuming it on failure. */
async function appendToChatDraft(entry: PendingBrowserAnnotation, tab: ChatTab): Promise<void> {
  const store = useAppStore.getState();
  await store.loadChatThread(tab.threadId);
  const initialDocument = useAppStore.getState().chatThreads[tab.threadId]?.draftDocument;
  const imageInput = annotationImage(entry);
  if (imageInput && (initialDocument?.images.length ?? 0) >= CHAT_DRAFT_MAX_IMAGES)
    throw new Error('CHAT_IMAGE_LIMIT');
  const imported = imageInput
    ? await window.hearth.chat.action(tab.threadId, { action: 'image.import', ...imageInput })
    : undefined;
  const context = createBrowserAnnotationChatContext(entry.annotation);
  if (imported?.action === 'image.import')
    context.browserAnnotation = { ...context.browserAnnotation!, imageId: imported.image.id };
  const state = useAppStore.getState().chatThreads[tab.threadId];
  if (state?.mutation === 'send' || state?.mutation === 'move')
    throw new Error('CHAT_DRAFT_BUSY');
  const document = state?.draftDocument ?? { version: 1 as const, contexts: [], images: [] };
  if (imageInput && document.images.length >= CHAT_DRAFT_MAX_IMAGES)
    throw new Error('CHAT_IMAGE_LIMIT');
  store.setChatDraft(tab.threadId, state?.draft ?? '', {
    ...document,
    contexts: [...document.contexts, context],
    images: [...document.images, ...(imported?.action === 'image.import' ? [imported.image] : [])],
  });
  await store.flushChatDraft(tab.threadId);
}

/** Serializes additions to the same draft so rapid clicks cannot overwrite earlier annotations. */
async function attachToChat(entry: PendingBrowserAnnotation, tab: ChatTab): Promise<void> {
  const previous = attachmentQueues.get(tab.threadId);
  const operation = (previous?.catch(() => undefined) ?? Promise.resolve()).then(() =>
    appendToChatDraft(entry, tab),
  );
  attachmentQueues.set(tab.threadId, operation);
  try {
    await operation;
  } finally {
    if (attachmentQueues.get(tab.threadId) === operation) attachmentQueues.delete(tab.threadId);
  }
}

/** Displays every run-scoped annotation waiting to be added to a Chat in the current Workspace. */
export function BrowserAnnotationTray({ workspaceId }: { workspaceId: WorkspaceId }) {
  const entries = useBrowserWorkspaceState(
    (state) => state.pendingByWorkspace[workspaceId] ?? EMPTY_PENDING_ANNOTATIONS,
  );
  const screenshot = useBrowserWorkspaceState((state) => state.screenshotByWorkspace[workspaceId]);
  const { t } = useTranslation();
  useEffect(() => {
    if (!screenshot) return;
    const timer = window.setTimeout(
      () => useBrowserWorkspaceState.getState().clearScreenshot(workspaceId, screenshot.id),
      3_000,
    );
    return () => window.clearTimeout(timer);
  }, [screenshot, workspaceId]);
  if (!entries.length && !screenshot) return null;
  const remove = (entry: PendingBrowserAnnotation) => {
    useBrowserWorkspaceState.getState().removePending(workspaceId, entry.id);
    void window.hearth.browser.removeAnnotationMarker(entry.tabId, entry.id).catch(() => undefined);
  };
  const add = async (entry: PendingBrowserAnnotation) => {
    const session = useAppStore.getState().workspaceSession;
    if (!session || session.workspaceId !== workspaceId) return;
    const active = session.tabs.find(
      (candidate): candidate is ChatTab =>
        candidate.id === session.activeTabId &&
        candidate.kind === 'chat' &&
        candidate.status === 'ready',
    );
    if (!active) {
      requestChatContext(
        workspaceId,
        createBrowserAnnotationChatContext(entry.annotation),
        annotationImage(entry),
        () => {
          remove(entry);
        },
      );
      return;
    }
    try {
      await attachToChat(entry, active);
      remove(entry);
    } catch (error) {
      toast.error(t('browser.elementPickerFailed'), {
        description:
          error instanceof Error
            ? error.message === 'CHAT_IMAGE_LIMIT'
              ? t('chatComposer.imageLimit')
              : error.message === 'CHAT_DRAFT_BUSY'
                ? t('chatComposer.draftBusy')
              : error.message
            : undefined,
      });
    }
  };
  return (
    <div className="pointer-events-none fixed right-4 bottom-4 z-50 flex max-h-[min(560px,calc(100vh-32px))] w-80 flex-col items-stretch gap-2">
      {entries.length ? (
        <aside
          aria-label={t('browser.pendingAnnotations')}
          className="pointer-events-auto flex min-h-0 flex-col overflow-hidden rounded-xl border bg-popover text-popover-foreground shadow-xl"
        >
          <div className="flex h-9 shrink-0 items-center justify-between border-b px-3 text-xs font-medium">
            <span>
              {t('browser.pendingAnnotations')} · {entries.length}
            </span>
          </div>
          <div className="app-scrollbar overflow-auto p-2">
            {entries.map((entry) => (
              <div
                key={entry.id}
                className="group flex items-center gap-2 rounded-lg p-1.5 hover:bg-accent"
              >
                {entry.annotation.screenshot ? (
                  <img
                    src={entry.annotation.screenshot.dataUrl}
                    alt=""
                    className="size-12 shrink-0 rounded-md border object-cover"
                  />
                ) : (
                  <span className="grid size-12 shrink-0 place-items-center rounded-md border bg-muted">
                    <HugeiconsIcon icon={CursorPointer01Icon} className="size-4" />
                  </span>
                )}
                <Button
                  type="button"
                  variant="ghost"
                  className="h-auto min-w-0 flex-1 flex-col items-start gap-0.5 px-2 py-1 text-left"
                  onClick={() => void add(entry)}
                >
                  <span className="block max-w-full truncate text-xs font-medium">
                    {entry.annotation.comment || entry.tabTitle}
                  </span>
                  <span className="ui-font-micro block max-w-full truncate font-mono text-muted-foreground">
                    {entry.annotation.elements[0]?.selector ?? entry.annotation.pageUrl}
                  </span>
                  <span className="ui-font-micro block text-muted-foreground">
                    {t('browser.annotationTargets', {
                      count:
                        entry.annotation.elements.length +
                        entry.annotation.regions.length +
                        entry.annotation.strokes.length,
                    })}
                  </span>
                </Button>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  aria-label={t('chatComposer.remove')}
                  onClick={() => remove(entry)}
                >
                  <HugeiconsIcon icon={Cancel01Icon} />
                </Button>
              </div>
            ))}
          </div>
        </aside>
      ) : null}
      {screenshot ? (
        <div
          role="status"
          className="pointer-events-auto flex items-center gap-2 rounded-xl border bg-popover p-2 text-popover-foreground shadow-xl"
        >
          <img
            src={screenshot.dataUrl}
            alt=""
            className="h-16 w-24 shrink-0 rounded-md border object-cover"
          />
          <span className="min-w-0 flex-1 text-xs">{t('browser.screenshotCopied')}</span>
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label={t('chatComposer.remove')}
            onClick={() =>
              useBrowserWorkspaceState.getState().clearScreenshot(workspaceId, screenshot.id)
            }
          >
            <HugeiconsIcon icon={Cancel01Icon} />
          </Button>
        </div>
      ) : null}
    </div>
  );
}
