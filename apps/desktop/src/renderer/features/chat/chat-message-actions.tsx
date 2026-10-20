import { userErrorMessage } from '../../user-error-message';
import { toast } from '@hearth/ui/components/sonner';
import { useEffect, useRef, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowLeft01Icon,
  ArrowRight01Icon,
  Attachment01Icon,
  GitBranchIcon,
  PencilLineIcon,
} from '@hugeicons/core-free-icons';
import type { ChatBranchInput, ChatDraftDocument, ChatMessage } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { Textarea, textareaBareClassName } from '@hearth/ui/components/textarea';
import { cn } from '@hearth/ui/lib/utils';
import { Spinner } from '@hearth/ui/components/spinner';
import { ChatComposerAttachments } from './chat-composer';
import { importChatPastedAttachments } from './chat-attachment-import';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { useAppStore } from '../../store/app-store';
import { chatUserContent } from './chat-user-content';
import { submittedComposerDocument } from './chat-composer-document';

function uncertainBranchFailure(reason: unknown): boolean {
  const message = reason instanceof Error ? reason.message : String(reason);
  return /timed out|timeout|connection.*(?:closed|lost)|disconnected|EPIPE/i.test(message);
}

function Action({
  label,
  disabled,
  onClick,
  children,
}: {
  label: string;
  disabled?: boolean;
  onClick(): void;
  children: ReactNode;
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <span className="inline-flex">
          <Button
            variant="ghost"
            size="icon-sm"
            disabled={disabled}
            aria-label={label}
            onClick={onClick}
          >
            {children}
          </Button>
        </span>
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  );
}

/** Message actions operate only on the selected main conversation, never subagent panes. */
export function ChatMessageActions({
  message,
  terminal,
}: {
  message: ChatMessage;
  terminal: boolean;
}) {
  const { t } = useTranslation();
  const forkRequest = useRef<ChatBranchInput | undefined>(undefined);
  const state = useAppStore((store) => store.chatThreads[message.threadId]);
  const snapshot = state?.snapshot;
  if (!snapshot) return null;
  const thread = snapshot.thread;
  const busy = Boolean(
    state.mutation ||
    state.planSubmission ||
    thread.status === 'running' ||
    thread.activeTurnId ||
    thread.agentTurn ||
    thread.composerBlock ||
    thread.messageQueue?.items.length ||
    snapshot.pendingInteractions?.length,
  );
  const user = message.role === 'user' && message.source !== 'agent-notification';
  const hiddenFailures = new Set(
    state.failedComposerMessageIds ?? thread.failedComposerMessageIds ?? [],
  );
  const latest = snapshot.messages.findLast(
    (item) =>
      item.role === 'user' && item.source !== 'agent-notification' && !hiddenFailures.has(item.id),
  );
  const canEdit =
    user && latest?.id === message.id && (message.status !== 'failed' || Boolean(message.turnId));
  const version = snapshot.versions?.find(
    (item) => item.messageKey === (message.versionKey ?? message.id),
  );
  const index = version?.choices.indexOf(version.currentThreadId) ?? -1;
  const begin = () =>
    void useAppStore
      .getState()
      .updateChatEditDraft({
        threadId: message.threadId,
        draft: {
          messageId: message.id,
          content: chatUserContent(message.content).content,
          document: message.document,
        },
      })
      .catch(() => undefined);
  const fork = () => {
    const workspace = useAppStore.getState().workspaceSessions[thread.workspaceId];
    if (!workspace || workspace.workspaceId !== thread.workspaceId) return;
    const sourceTab = workspace.tabs.find(
      (tab) => tab.kind === 'chat' && tab.threadId === message.threadId,
    );
    const group = workspace.tabGroups.find(
      (group) => sourceTab && group.tabIds.includes(sourceTab.id),
    );
    const request = forkRequest.current ?? {
      threadId: message.threadId,
      messageId: message.id,
      operationId: crypto.randomUUID(),
      tabId: crypto.randomUUID(),
      targetGroupId: group?.id ?? workspace.focusedGroupId,
    };
    forkRequest.current = request;
    void useAppStore
      .getState()
      .branchChatMessage(request)
      .then(() => {
        forkRequest.current = undefined;
      })
      .catch((reason) => {
        if (!uncertainBranchFailure(reason)) forkRequest.current = undefined;
      });
  };
  const select = (offset: number) => {
    const target = version?.choices[index + offset];
    if (version && target)
      void useAppStore.getState().selectChatVersion({
        threadId: message.threadId,
        messageKey: version.messageKey,
        variantThreadId: target,
      });
  };
  return (
    <>
      {canEdit && !thread.editDraft ? (
        <Action
          label={busy ? t('chat.branching.stopFirst') : t('chat.branching.edit')}
          disabled={busy || !message.editBoundary}
          onClick={begin}
        >
          <HugeiconsIcon icon={PencilLineIcon} />
        </Action>
      ) : null}
      {!user && terminal && message.status === 'done' ? (
        <Action
          label={busy ? t('chat.branching.stopFirst') : t('chat.branching.fork')}
          disabled={busy || !!thread.editDraft}
          onClick={fork}
        >
          <HugeiconsIcon icon={GitBranchIcon} />
        </Action>
      ) : null}
      {user && version && index >= 0 ? (
        <div
          className="inline-flex items-center gap-1 text-muted-foreground"
          aria-label={t('chat.branching.versions')}
        >
          <Action
            label={t('chat.branching.previous')}
            disabled={busy || !!thread.editDraft || index === 0}
            onClick={() => select(-1)}
          >
            <HugeiconsIcon icon={ArrowLeft01Icon} />
          </Action>
          <span className="tabular-nums" aria-live="polite">
            {index + 1} / {version.choices.length}
          </span>
          <Action
            label={t('chat.branching.next')}
            disabled={busy || !!thread.editDraft || index === version.choices.length - 1}
            onClick={() => select(1)}
          >
            <HugeiconsIcon icon={ArrowRight01Icon} />
          </Action>
        </div>
      ) : null}
    </>
  );
}

/** Persists a separate edit document so virtualized unmounts do not discard work. */
export function ChatMessageEditor({ message }: { message: ChatMessage }) {
  const { t } = useTranslation();
  const state = useAppStore((store) => store.chatThreads[message.threadId]);
  const saved = state?.snapshot?.thread.editDraft;
  const [content, setContent] = useState(saved?.content ?? message.content);
  const [document, setDocument] = useState<ChatDraftDocument | undefined>(
    saved?.document ?? message.document,
  );
  const notifyError = (reason: unknown) =>
    toast.error(userErrorMessage(reason, 'userErrors.chat'), {
      id: `chat-error:${message.threadId}`,
    });
  const [sending, setPending] = useState(false);
  const importing = Boolean(state?.editAttachmentsPending);
  const pending = sending || importing;
  const wasImporting = useRef(importing);
  useEffect(() => {
    if (wasImporting.current && !importing && saved) {
      latest.current = { content: saved.content, document: saved.document };
      setContent(saved.content);
      setDocument(saved.document);
    }
    wasImporting.current = importing;
  }, [importing, saved]);
  const latest = useRef({ content, document });
  latest.current = { content, document };
  const stopped = useRef(false);
  const runRequest = useRef<{ signature: string; input: ChatBranchInput } | undefined>(undefined);
  const save = () =>
    useAppStore.getState().updateChatEditDraft({
      threadId: message.threadId,
      draft: { messageId: message.id, ...latest.current },
    });
  useEffect(
    () =>
      useAppStore.getState().registerChatEditDraftFlush(message.threadId, () => {
        if (
          stopped.current ||
          wasImporting.current ||
          useAppStore.getState().chatThreads[message.threadId]?.editAttachmentsPending ||
          !useAppStore.getState().chatThreads[message.threadId]?.snapshot
        )
          return Promise.resolve();
        return save();
      }),
    [message.threadId],
  );
  useEffect(() => {
    const timer = setTimeout(() => {
      if (
        !stopped.current &&
        !wasImporting.current &&
        !useAppStore.getState().chatThreads[message.threadId]?.editAttachmentsPending
      )
        void save().catch((reason) => notifyError(reason));
    }, 200);
    return () => clearTimeout(timer);
  }, [content, document]);
  useEffect(
    () => () => {
      if (
        !stopped.current &&
        !wasImporting.current &&
        !useAppStore.getState().chatThreads[message.threadId]?.editAttachmentsPending
      )
        void save().catch(() => undefined);
    },
    [],
  );
  const cancel = async () => {
    stopped.current = true;
    try {
      await useAppStore.getState().updateChatEditDraft({ threadId: message.threadId, draft: null });
    } catch (reason) {
      stopped.current = false;
      notifyError(reason);
    }
  };
  const run = async () => {
    const owner =
      useAppStore.getState().chatThreads[message.threadId]?.snapshot?.thread.workspaceId;
    const workspace = owner ? useAppStore.getState().workspaceSessions[owner] : undefined;
    const tab = workspace?.tabs.find(
      (item) => item.kind === 'chat' && item.threadId === message.threadId,
    );
    if (!workspace || !tab || pending || busy || empty || !message.editBoundary || stopped.current)
      return;
    setPending(true);
    stopped.current = true;
    try {
      await save();
      const edit = {
        content: latest.current.content,
        document: submittedComposerDocument(latest.current.content, latest.current.document),
      };
      const signature = JSON.stringify(edit);
      const group = workspace.tabGroups.find((group) => group.tabIds.includes(tab.id));
      if (runRequest.current?.signature !== signature)
        runRequest.current = {
          signature,
          input: {
            threadId: message.threadId,
            messageId: message.id,
            operationId: crypto.randomUUID(),
            tabId: tab.id,
            targetGroupId: group?.id ?? workspace.focusedGroupId,
            edit,
          },
        };
      await useAppStore.getState().branchChatMessage(runRequest.current.input);
      runRequest.current = undefined;
    } catch (reason) {
      if (!uncertainBranchFailure(reason)) runRequest.current = undefined;
      stopped.current = false;
      notifyError(reason);
    } finally {
      setPending(false);
    }
  };
  const attach = async (files?: File[]) => {
    if (pending || stopped.current) return;
    try {
      const capacity = Math.max(0, 8 - (latest.current.document?.images.length ?? 0));
      await useAppStore
        .getState()
        .importChatEditAttachments(
          message.threadId,
          { messageId: message.id, ...latest.current },
          () =>
            files
              ? importChatPastedAttachments(
                  message.threadId,
                  files,
                  capacity,
                  t('chatComposer.imageLimit'),
                )
              : window.hearth.chat.pickAttachments(message.threadId, capacity),
        );
    } catch (reason) {
      notifyError(reason);
    }
  };
  const busy = Boolean(state?.mutation || state?.snapshot?.thread.status === 'running');
  const empty =
    !content.trim() &&
    !document?.images.length &&
    !document?.files?.length &&
    !document?.contexts.length;
  return (
    <div
      className="flex min-h-28 w-full flex-col gap-3 rounded-[22px] bg-state-active p-3 text-foreground"
      data-chat-message-editor
      onPaste={(event) => {
        const files = Array.from(event.clipboardData.files);
        if (!files.length) return;
        event.preventDefault();
        void attach(files);
      }}
    >
      <ChatComposerAttachments
        threadId={message.threadId}
        document={document}
        readOnly={pending}
        onUpdate={(update) => setDocument((current) => (current ? update(current) : current))}
      />
      <Textarea
        className={cn(textareaBareClassName, 'min-h-12 resize-none p-0')}
        autoFocus
        value={content}
        disabled={pending}
        style={{ fontSize: 'var(--ui-font-size)' }}
        aria-label={t('chat.branching.edit')}
        onChange={(event) => {
          setContent(event.target.value);
          // Plain-text edits invalidate old semantic ranges; context attachments remain explicit.
          setDocument((current) =>
            current
              ? {
                  ...current,
                  inlineReferences: undefined,
                  inlineSkills: undefined,
                  nativeCommand: undefined,
                  sourcePlan: undefined,
                }
              : current,
          );
        }}
        onKeyDown={(event) => {
          if (event.nativeEvent.isComposing || event.nativeEvent.keyCode === 229) return;
          if (event.key === 'Escape' && !pending) {
            event.preventDefault();
            void cancel();
          }
          if (event.key === 'Enter' && !event.shiftKey && !event.altKey) {
            event.preventDefault();
            if (!event.repeat) void run();
          }
        }}
      />
      <div className="mt-auto flex flex-wrap items-center justify-between gap-2">
        <Action label={t('chat.branching.attach')} disabled={pending} onClick={() => void attach()}>
          <HugeiconsIcon icon={Attachment01Icon} />
        </Action>
        <div className="flex gap-2">
          <Button
            variant="outline"
            size="sm"
            className="rounded-xl border-border bg-transparent shadow-none"
            disabled={pending}
            onClick={() => void cancel()}
          >
            {t('chat.branching.cancel')}
          </Button>
          <Button
            size="sm"
            className="rounded-xl bg-foreground text-background hover:bg-foreground/90"
            disabled={pending || busy || empty || !message.editBoundary}
            aria-busy={sending}
            onClick={() => void run()}
          >
            {sending ? <Spinner data-icon="inline-start" aria-hidden="true" /> : null}
            {t('chat.branching.run')}
          </Button>
        </div>
      </div>
    </div>
  );
}
