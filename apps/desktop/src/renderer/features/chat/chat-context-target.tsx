import { desktopI18n } from '../../i18n';
import { userErrorMessage } from '../../user-error-message';
import { create } from 'zustand';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  CHAT_DRAFT_MAX_IMAGES,
  type ChatContext,
  type ThreadId,
  type WorkspaceId,
} from '@hearth/contracts';
import { Dialog, DialogContent, DialogTitle } from '@hearth/ui/components/dialog';
import { Button } from '@hearth/ui/components/button';
import { Textarea } from '@hearth/ui/components/textarea';
import { useAppStore, withChatDraftMutation } from '../../store/app-store';

const useContextRequest = create<{
  request?: {
    workspaceId: WorkspaceId;
    context: ChatContext;
    image?: { data: string; name: string };
    onAttached?: () => void;
  };
}>(() => ({}));

/** Captures selected resource text before opening the destination picker. */
export function requestChatContext(
  workspaceId: WorkspaceId,
  context: Omit<ChatContext, 'id'>,
  image?: { data: string; name: string },
  onAttached?: () => void,
): void {
  void globalThis.window?.hearth?.detachedTabs?.focusMain?.();
  useContextRequest.setState({
    request: { workspaceId, context: { ...context, id: crypto.randomUUID() }, image, onAttached },
  });
}

/** Writes context in the window that owns the destination draft. */
export async function attachChatContext(
  target: ThreadId,
  input: ChatContext,
  attachment?: { data: string; name: string },
) {
  return withChatDraftMutation(target, (target) =>
    attachContextToThread(target, input, attachment),
  );
}
async function attachContextToThread(
  target: ThreadId,
  input: ChatContext,
  attachment?: { data: string; name: string },
) {
  await useAppStore.getState().loadChatThread(target);
  const initialDocument = useAppStore.getState().chatThreads[target]?.draftDocument;
  if (attachment && (initialDocument?.images.length ?? 0) >= CHAT_DRAFT_MAX_IMAGES)
    throw new Error(desktopI18n.t('chatComposer.imageLimit'));
  const image = attachment
    ? await window.hearth.chat.action(target, { action: 'image.import', ...attachment })
    : undefined;
  const state = useAppStore.getState().chatThreads[target];
  if (state?.mutation === 'send' || state?.mutation === 'move')
    throw new Error(desktopI18n.t('chatComposer.draftBusy'));
  const document = state?.draftDocument ?? { version: 1 as const, contexts: [], images: [] };
  if (attachment && document.images.length >= CHAT_DRAFT_MAX_IMAGES)
    throw new Error(desktopI18n.t('chatComposer.imageLimit'));
  const context = input.browserAnnotation
    ? {
        ...input,
        browserAnnotation: {
          ...input.browserAnnotation,
          ...(image?.action === 'image.import' ? { imageId: image.image.id } : {}),
        },
      }
    : input;
  useAppStore
    .getState()
    .setChatDraft(
      target,
      input.browserAnnotation
        ? (state?.draft ?? '')
        : `${state?.draft ? `${state.draft}\n` : ''}@${context.label}`,
      {
        ...document,
        contexts: [...document.contexts, context],
        images: [...document.images, ...(image?.action === 'image.import' ? [image.image] : [])],
      },
    );
  await useAppStore.getState().flushChatDraft(target);
}

/** Selects a conversation explicitly when a Workspace contains multiple Chat tabs. */
export function ChatContextTargetDialog() {
  const request = useContextRequest((state) => state.request);
  const workspaceTabs = useAppStore((state) => {
    const session = request ? state.workspaceSessions[request.workspaceId] : undefined;
    if (!session || session.workspaceId !== request?.workspaceId) return undefined;
    return session.tabs;
  });
  const { t } = useTranslation();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [comment, setComment] = useState('');
  const tabs = workspaceTabs?.filter((tab) => tab.kind === 'chat') ?? [];
  const attach = async (threadId?: ThreadId, tabId?: string) => {
    if (!request || busy) return;
    setBusy(true);
    setError('');
    try {
      let target = threadId;
      if (!target) target = await useAppStore.getState().createContextChat(request.workspaceId);
      const context =
        !request.context.browserAnnotation && comment.trim()
          ? { ...request.context, text: `${request.context.text}\n\nComment: ${comment.trim()}` }
          : request.context;
      await attachChatContext(target, context, request.image);
      const floating =
        tabId &&
        (await window.hearth.detachedTabs.list()).find(
          (entry) => entry.workspaceId === request.workspaceId && entry.tabId === tabId,
        );
      if (floating) await window.hearth.detachedTabs.focus(floating);
      else if (
        tabId &&
        useAppStore.getState().workspaceSession?.workspaceId === request.workspaceId
      )
        await useAppStore.getState().activateTab(tabId);
      request.onAttached?.();
      useContextRequest.setState({ request: undefined });
      setComment('');
    } catch (reason) {
      setError(userErrorMessage(reason, 'userErrors.attachment'));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Dialog
      open={Boolean(request)}
      onOpenChange={(open) => {
        if (!open && !busy) {
          useContextRequest.setState({ request: undefined });
          setError('');
          setComment('');
        }
      }}
    >
      <DialogContent closeLabel={t('chatComposer.close')} aria-describedby={undefined}>
        <DialogTitle>{t('chatComposer.addContext')}</DialogTitle>
        {request?.image ? (
          <img
            src={`data:image/png;base64,${request.image.data}`}
            alt={request.image.name}
            className="max-h-64 w-full object-contain"
          />
        ) : null}
        {!request?.context.browserAnnotation ? (
          <Textarea
            value={comment}
            onChange={(event) => setComment(event.target.value)}
            aria-label={t('chatComposer.contextComment')}
            placeholder={t('chatComposer.contextComment')}
          />
        ) : null}
        <div className="flex flex-col gap-2">
          {tabs.map((tab) =>
            tab.kind === 'chat' && tab.status === 'ready' ? (
              <Button
                key={tab.id}
                variant="outline"
                disabled={busy}
                onClick={() => void attach(tab.threadId, tab.id)}
              >
                {tab.title}
              </Button>
            ) : null,
          )}
          <Button disabled={busy} onClick={() => void attach()}>
            {t('chatComposer.newChat')}
          </Button>
        </div>
        {error ? (
          <p role="alert" className="text-destructive">
            {error}
          </p>
        ) : null}
      </DialogContent>
    </Dialog>
  );
}
