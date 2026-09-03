import { useVirtualizer } from '@tanstack/react-virtual';
import { HugeiconsIcon } from '@hugeicons/react';
import { AlertCircleIcon, Attachment01Icon, Edit02Icon, EllipsisIcon, ShieldCheckIcon, ShieldQuestionMarkIcon, Task01Icon, Wrench01Icon } from '@hugeicons/core-free-icons';
import type { ChatActivity, ChatMessage, ChatTab, ChatThreadSnapshot, ModelSelection } from '@hearth/contracts';
import type { RuntimeMode } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { DropdownMenu, DropdownMenuContent, DropdownMenuLabel, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@hearth/ui/components/dropdown-menu';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@hearth/ui/components/motion/select';
import { Message, MessageBubble, MessageBubbleContent, MessageContent } from '@hearth/ui/components/agents/message';
import { AgentActivity } from '@hearth/ui/components/agents/agent-activity/index';
import { ToolApproval } from '@hearth/ui/components/agents/tool-approval';
import { ApprovalCard } from '@hearth/ui/components/agents/approval-card/index';
import type { ApprovalCardQuestion } from '@hearth/ui/components/agents/approval-card/types';
import { TodoList } from '@hearth/ui/components/agents/todo-list';
import { CodeBlock } from '@hearth/ui/components/agents/code-block';
import { PromptInput } from '@hearth/ui/components/agents/prompt-input';
import { cn } from '@hearth/ui/lib/utils';
import ReactMarkdown from 'react-markdown';
import remarkBreaks from 'remark-breaks';
import remarkGfm from 'remark-gfm';
import remarkMath from 'remark-math';
import rehypeKatex from 'rehype-katex';
import 'katex/dist/katex.min.css';
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';

import { ProviderModelPicker } from '../providers/provider-model-picker';
import { useAppStore } from '../../store/app-store';
import { chatComposerLayout } from './chat-composer-layout';
import { registerChatDraftFlusher } from './chat-draft-save-coordinator';
import { chatPermissionOptions, normalizeChatRuntimeMode } from './chat-permissions';

type TimelineRow =
  | { id: string; type: 'message'; createdAt: string; value: ChatMessage }
  | { id: string; type: 'activity'; createdAt: string; value: ChatActivity };

/** Renders one durable Thread while keeping Workspace resources outside the Chat lifecycle. */
export function ChatView({ tab }: { tab: ChatTab }) {
  const { t } = useTranslation();
  const providerEntries = useAppStore((state) => state.providerEntries);
  const loadProviders = useAppStore((state) => state.loadProviders);
  const [snapshot, setSnapshot] = useState<ChatThreadSnapshot>();
  const [draft, setDraft] = useState('');
  const [error, setError] = useState<string>();
  const [submitting, setSubmitting] = useState(false);
  const [configurationPending, setConfigurationPending] = useState(false);
  const [composerWidth, setComposerWidth] = useState<number | null>(null);
  const chatViewRef = useRef<HTMLElement | null>(null);
  const composerRef = useRef<HTMLDivElement>(null);
  const viewportRef = useRef<HTMLDivElement>(null);
  const followOutputRef = useRef(true);
  const draftTimerRef = useRef<number | undefined>(undefined);
  const draftWriteRef = useRef<Promise<void>>(Promise.resolve());
  const draftValueRef = useRef('');
  const draftDirtyRef = useRef(false);
  const refreshInFlightRef = useRef<Promise<void> | undefined>(undefined);

  const applySnapshot = useCallback((next: ChatThreadSnapshot) => {
    setSnapshot((current) => !current || next.thread.revision >= current.thread.revision ? next : current);
  }, []);

  /** Serializes draft writes so a delayed save cannot restore text after a Message is sent. */
  const persistDraft = useCallback((value: string) => {
    const operation = draftWriteRef.current.then(() => window.hearth.chat.updateDraft({ threadId: tab.threadId, draft: value }));
    draftWriteRef.current = operation.then(() => undefined, () => undefined);
    return operation.then((next) => {
      if (draftValueRef.current === value) draftDirtyRef.current = false;
      return next;
    });
  }, [tab.threadId]);

  /** Persists the latest draft value and repeats if input changes during the write. */
  const flushDraft = useCallback(async () => {
    if (draftTimerRef.current !== undefined) {
      window.clearTimeout(draftTimerRef.current);
      draftTimerRef.current = undefined;
    }
    while (draftDirtyRef.current) await persistDraft(draftValueRef.current);
  }, [persistDraft]);

  const refresh = useCallback(() => {
    if (refreshInFlightRef.current) return refreshInFlightRef.current;
    const request = window.hearth.chat.getThread(tab.threadId)
      .then(applySnapshot)
      .catch((reason) => setError(errorMessage(reason)))
      .finally(() => { refreshInFlightRef.current = undefined; });
    refreshInFlightRef.current = request;
    return request;
  }, [applySnapshot, tab.threadId]);

  useEffect(() => {
    void loadProviders();
    void window.hearth.chat.getThread(tab.threadId).then((next) => {
      applySnapshot(next);
      setDraft(next.thread.draft);
      draftValueRef.current = next.thread.draft;
      draftDirtyRef.current = false;
    }).catch((reason) => setError(errorMessage(reason)));
    return window.hearth.chat.onUpdated((event) => {
      if (event.threadId === tab.threadId) void refresh();
    });
  }, [applySnapshot, loadProviders, refresh, tab.threadId]);

  useEffect(
    () => registerChatDraftFlusher(tab.threadId, flushDraft),
    [flushDraft, tab.threadId],
  );

  /** Tracks the Composer's actual width so Sidebar changes use the correct compact layout. */
  useLayoutEffect(() => {
    const composer = composerRef.current;
    if (!composer) return;
    const measure = () => setComposerWidth(composer.clientWidth);
    measure();
    if (typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(measure);
    observer.observe(composer);
    return () => observer.disconnect();
  }, []);

  const rows = useMemo<TimelineRow[]>(() => {
    if (!snapshot) return [];
    return [
      ...snapshot.messages.map((value): TimelineRow => ({ id: `message:${value.id}`, type: 'message', createdAt: value.createdAt, value })),
      ...snapshot.activities.map((value): TimelineRow => ({ id: `activity:${value.id}`, type: 'activity', createdAt: value.createdAt, value })),
    ].sort((left, right) => left.createdAt.localeCompare(right.createdAt) || left.id.localeCompare(right.id));
  }, [snapshot]);
  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => viewportRef.current,
    estimateSize: (index) => rows[index]?.type === 'message' ? 92 : 76,
    getItemKey: (index) => rows[index]?.id ?? index,
    overscan: 8,
  });

  useEffect(() => {
    if (!followOutputRef.current || rows.length === 0) return;
    requestAnimationFrame(() => virtualizer.scrollToIndex(rows.length - 1, { align: 'end' }));
  }, [rows.length, snapshot?.thread.revision, virtualizer]);

  const selected: ModelSelection | null = snapshot?.thread.providerInstanceId && snapshot.thread.modelId
    ? { instanceId: snapshot.thread.providerInstanceId, model: snapshot.thread.modelId }
    : null;
  const selectedEntry = selected ? providerEntries.find((entry) => entry.config.instanceId === selected.instanceId) : undefined;
  const providerKind = selectedEntry?.config.kind;
  const permissionOptions = providerKind ? chatPermissionOptions(providerKind) : [];
  const persistedRuntimeMode = snapshot?.thread.runtimeMode ?? 'approval-required';
  const runtimeMode = providerKind
    ? normalizeChatRuntimeMode(providerKind, persistedRuntimeMode)
    : persistedRuntimeMode;
  const locked = snapshot?.thread.configurationLocked ?? false;
  const running = snapshot?.thread.status === 'running';
  const { compactControls: compactComposer, compactModelPicker } = chatComposerLayout(composerWidth);

  /** Saves a new selection against the latest Thread revision before the first Message exists. */
  const selectModel = async (selection: ModelSelection) => {
    if (!snapshot || locked || running || configurationPending) return;
    const nextEntry = providerEntries.find((entry) => entry.config.instanceId === selection.instanceId);
    const nextRuntimeMode = nextEntry
      ? normalizeChatRuntimeMode(nextEntry.config.kind, snapshot.thread.runtimeMode)
      : snapshot.thread.runtimeMode;
    setError(undefined);
    setConfigurationPending(true);
    try {
      applySnapshot(await window.hearth.chat.updateConfiguration({
        threadId: tab.threadId,
        expectedRevision: snapshot.thread.revision,
        providerInstanceId: selection.instanceId,
        modelId: selection.model,
        runtimeMode: nextRuntimeMode,
      }));
    } catch (reason) {
      setError(errorMessage(reason));
      await refresh();
    } finally {
      setConfigurationPending(false);
    }
  };

  /** Persists modes independently from the Provider and model lock. */
  const updateModes = async (patch: { interactionMode?: 'default' | 'plan'; runtimeMode?: RuntimeMode }) => {
    if (!snapshot || !selected || running || configurationPending) return;
    setConfigurationPending(true);
    setError(undefined);
    try {
      applySnapshot(await window.hearth.chat.updateConfiguration({
        threadId: tab.threadId,
        expectedRevision: snapshot.thread.revision,
        providerInstanceId: selected.instanceId,
        modelId: selected.model,
        ...patch,
      }));
    } catch (reason) {
      setError(errorMessage(reason));
      await refresh();
    } finally {
      setConfigurationPending(false);
    }
  };

  /** Debounces durable draft writes without treating draft content as a Message. */
  const changeDraft = (value: string) => {
    setDraft(value);
    draftValueRef.current = value;
    draftDirtyRef.current = true;
    if (draftTimerRef.current !== undefined) window.clearTimeout(draftTimerRef.current);
    draftTimerRef.current = window.setTimeout(() => {
      draftTimerRef.current = undefined;
      void persistDraft(value).then(applySnapshot).catch(() => undefined);
    }, 350);
  };

  /** Flushes the draft revision before sending so Runtime can enforce optimistic concurrency. */
  const send = async () => {
    const content = draft.trim();
    if (!snapshot || !content || !selected || running || submitting) return;
    setSubmitting(true);
    setError(undefined);
    try {
      if (draftTimerRef.current !== undefined) {
        window.clearTimeout(draftTimerRef.current);
        draftTimerRef.current = undefined;
      }
      const withDraft = await persistDraft(draft);
      applySnapshot(withDraft);
      const result = await window.hearth.chat.send({ threadId: tab.threadId, content, expectedRevision: withDraft.thread.revision });
      applySnapshot(result.snapshot);
      setDraft('');
      draftValueRef.current = '';
      draftDirtyRef.current = false;
      followOutputRef.current = true;
    } catch (reason) {
      setError(errorMessage(reason));
      await refresh();
    } finally {
      setSubmitting(false);
    }
  };

  if (!snapshot) {
    return <div className="grid min-h-0 flex-1 place-items-center text-sm text-muted-foreground">{error ?? t('chat.loading')}</div>;
  }

  return (
    <section ref={chatViewRef} className="flex min-h-0 flex-1 flex-col bg-background">
      <div
        ref={viewportRef}
        className="app-scrollbar min-h-0 flex-1 overflow-auto"
        onScroll={(event) => {
          const viewport = event.currentTarget;
          followOutputRef.current = viewport.scrollHeight - viewport.scrollTop - viewport.clientHeight < 96;
        }}
      >
        {rows.length === 0 ? (
          <div className="mx-auto flex h-full max-w-2xl flex-col items-center justify-center px-6 text-center">
            <div className="text-lg font-medium">{t('chat.emptyTitle')}</div>
            <p className="mt-2 max-w-md text-sm text-muted-foreground">{t('chat.emptyDescription')}</p>
          </div>
        ) : (
          <div className="mx-auto w-full max-w-3xl px-5 py-6" style={{ height: virtualizer.getTotalSize(), position: 'relative' }}>
            {virtualizer.getVirtualItems().map((item) => {
              const row = rows[item.index];
              if (!row) return null;
              return (
                <div
                  key={row.id}
                  ref={virtualizer.measureElement}
                  data-index={item.index}
                  className="absolute left-5 right-5 pb-5"
                  style={{ transform: `translateY(${item.start}px)` }}
                >
                  {row.type === 'message'
                    ? <ChatMessageRow message={row.value} />
                    : <ChatActivityRow activity={row.value} onRefresh={refresh} />}
                </div>
              );
            })}
          </div>
        )}
      </div>

      <div className="shrink-0 px-4 pb-4">
        <div ref={composerRef} className="mx-auto max-w-3xl">
          {error ? (
            <div className="flex items-start gap-2 rounded-t-2xl border border-b-0 bg-card px-3 py-2 text-xs text-destructive">
              <HugeiconsIcon icon={AlertCircleIcon} className="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
              <span>{error}</span>
            </div>
          ) : null}
          <PromptInput
            value={draft}
            onValueChange={changeDraft}
            onSubmit={() => send()}
            loading={running}
            onStop={() => void window.hearth.chat.interrupt(tab.threadId).then(applySnapshot)}
            submitDisabled={!selected || submitting}
            readOnly={running || submitting}
            placeholder={t('chat.placeholder')}
            aria-label={t('chat.placeholder')}
            submitLabel={t('chat.send')}
            stopLabel={t('chat.stop')}
            minRows={3}
            maxRows={9}
            className={cn('bg-card shadow-sm', error && 'rounded-t-none')}
            leadingAction={<div className="flex min-w-0 flex-1 items-center gap-1">
              <Button variant="ghost" size="icon-sm" disabled title={t('chat.attachmentsDeferred')} aria-label={t('chat.attachmentsDeferred')}>
                <HugeiconsIcon icon={Attachment01Icon} className="size-4" aria-hidden="true" />
              </Button>
              <ProviderModelPicker entries={providerEntries} value={selected} ariaLabel={t('chat.model')} disabled={locked || running || configurationPending} presentation="composer" compact={compactModelPicker} collisionBoundaryRef={chatViewRef} onChange={(value) => void selectModel(value)} />
              {!compactComposer ? <Select
                value={snapshot.thread.interactionMode}
                disabled={running || configurationPending}
                onValueChange={(value) => {
                  void updateModes({ interactionMode: value as 'default' | 'plan' });
                }}
              >
                <SelectTrigger className="h-8 min-w-20 rounded-lg border-0 bg-transparent px-2 py-0 text-[length:var(--ui-font-size)] text-muted-foreground hover:bg-muted hover:text-foreground aria-expanded:bg-muted focus-visible:ring-2 focus-visible:ring-foreground/20 dark:bg-transparent dark:hover:bg-muted dark:aria-expanded:bg-muted [&>span:last-child_svg]:size-3.5">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent className="w-32">
                  <SelectItem value="default" textValue={t('chat.buildMode')} label={<><HugeiconsIcon icon={Wrench01Icon} className="size-3.5 shrink-0" aria-hidden="true" /><span>{t('chat.buildMode')}</span></>}><HugeiconsIcon icon={Wrench01Icon} className="size-3.5 shrink-0" aria-hidden="true" /><span>{t('chat.buildMode')}</span></SelectItem>
                  <SelectItem value="plan" textValue={t('chat.planMode')} label={<><HugeiconsIcon icon={Task01Icon} className="size-3.5 shrink-0" aria-hidden="true" /><span>{t('chat.planMode')}</span></>}><HugeiconsIcon icon={Task01Icon} className="size-3.5 shrink-0" aria-hidden="true" /><span>{t('chat.planMode')}</span></SelectItem>
                </SelectContent>
              </Select> : null}
              {!compactComposer ? <Select
                value={runtimeMode}
                disabled={!providerKind || running || configurationPending}
                onValueChange={(value) => {
                  void updateModes({ runtimeMode: value as RuntimeMode });
                }}
                className="z-20"
              >
                <SelectTrigger
                  className={cn(
                    'h-8 w-auto max-w-48 rounded-lg border-0 bg-transparent px-2.5 py-0 text-[length:var(--ui-font-size)] shadow-none hover:bg-muted aria-expanded:bg-muted focus-visible:ring-2 focus-visible:ring-foreground/20 dark:bg-transparent dark:hover:bg-muted dark:aria-expanded:bg-muted [&>span:last-child_svg]:size-3.5',
                    runtimeMode === 'full-access' && 'text-orange-500 hover:bg-orange-500/15 hover:text-orange-500 dark:hover:bg-orange-500/15',
                  )}
                  aria-label={t('chat.runtimeMode')}
                >
                  <SelectValue placeholder={t('chat.runtimeMode')} className={runtimeMode === 'full-access' ? 'text-orange-500' : undefined} />
                </SelectTrigger>
                <SelectContent className="w-[min(360px,calc(100vw-2rem))]">
                  {permissionOptions.map((option) => {
                    const selectedOption = option.value === runtimeMode;
                    const triggerLabel = option.value === 'full-access' ? t('chat.fullAccess') : t(option.labelKey);
                    return (
                      <SelectItem
                        key={option.value}
                        value={option.value}
                        textValue={t(option.labelKey)}
                        label={<><HugeiconsIcon icon={permissionIcon(option.value)} className="size-3.5 shrink-0" aria-hidden="true" /><span>{triggerLabel}</span></>}
                        className={cn(
                          'items-start px-3 py-2.5',
                          selectedOption && option.value === 'full-access' && 'bg-orange-500/10 text-orange-500 hover:bg-orange-500/15',
                        )}
                      >
                        <span className="flex min-w-0 items-start gap-2.5">
                          <HugeiconsIcon icon={permissionIcon(option.value)} className="mt-0.5 size-4.5 shrink-0" aria-hidden="true" />
                          <span className="min-w-0">
                            <span className={cn('block text-[length:var(--ui-font-size)] text-foreground', selectedOption && option.value === 'full-access' && 'text-orange-500')}>
                              {t(option.labelKey)}
                            </span>
                            <span className={cn('mt-0.5 block text-[length:var(--ui-font-size)] leading-4 text-muted-foreground', selectedOption && option.value === 'full-access' && 'text-orange-500')}>
                              {t(option.descriptionKey)}
                            </span>
                          </span>
                        </span>
                      </SelectItem>
                    );
                  })}
                </SelectContent>
              </Select> : null}
              {compactComposer ? (
                <DropdownMenu>
                  <DropdownMenuTrigger asChild>
                    <Button variant="ghost" size="icon-sm" className="shrink-0" disabled={!providerKind || running || configurationPending} aria-label={t('chat.moreControls')}>
                      <HugeiconsIcon icon={EllipsisIcon} className="size-4" aria-hidden="true" />
                    </Button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent side="top" align="start" className="w-64">
                    <DropdownMenuLabel>{t('chat.mode')}</DropdownMenuLabel>
                    <DropdownMenuRadioGroup value={snapshot.thread.interactionMode} onValueChange={(value) => void updateModes({ interactionMode: value as 'default' | 'plan' })}>
                      <DropdownMenuRadioItem value="default"><HugeiconsIcon icon={Wrench01Icon} className="size-3.5" aria-hidden="true" />{t('chat.buildMode')}</DropdownMenuRadioItem>
                      <DropdownMenuRadioItem value="plan"><HugeiconsIcon icon={Task01Icon} className="size-3.5" aria-hidden="true" />{t('chat.planMode')}</DropdownMenuRadioItem>
                    </DropdownMenuRadioGroup>
                    <DropdownMenuSeparator />
                    <DropdownMenuLabel>{t('chat.runtimeMode')}</DropdownMenuLabel>
                    <DropdownMenuRadioGroup value={runtimeMode} onValueChange={(value) => void updateModes({ runtimeMode: value as RuntimeMode })}>
                      {permissionOptions.map((option) => (
                        <DropdownMenuRadioItem key={option.value} value={option.value} className={option.value === 'full-access' ? 'text-orange-500 focus:text-orange-500' : undefined}>
                          <HugeiconsIcon icon={permissionIcon(option.value)} className="size-3.5" aria-hidden="true" />
                          {option.value === 'full-access' ? t('chat.fullAccess') : t(option.labelKey)}
                        </DropdownMenuRadioItem>
                      ))}
                    </DropdownMenuRadioGroup>
                  </DropdownMenuContent>
                </DropdownMenu>
              ) : null}
            </div>}
          />
        </div>
      </div>
    </section>
  );
}

/** Returns the semantic Hugeicon used for a runtime access level. */
function permissionIcon(mode: RuntimeMode) {
  if (mode === 'full-access') return ShieldCheckIcon;
  if (mode === 'auto-accept-edits') return Edit02Icon;
  return ShieldQuestionMarkIcon;
}

function ChatMessageRow({ message }: { message: ChatMessage }) {
  if (message.stream === 'reasoning') {
    return <AgentActivity items={[{ id: message.id, type: 'text', content: message.content }]} status={message.status === 'streaming' ? 'working' : 'complete'} defaultOpen={message.status === 'streaming'} />;
  }
  const user = message.role === 'user';
  return (
    <Message from={message.role} animateIn={message.status === 'pending'}>
      <MessageContent>
        <MessageBubble variant={user ? 'soft' : 'ghost'}>
          <MessageBubbleContent className={cn(!user && 'w-full max-w-none', message.status === 'failed' && 'text-destructive')}>
            <MarkdownContent content={message.content} streaming={message.status === 'streaming'} />
          </MessageBubbleContent>
        </MessageBubble>
      </MessageContent>
    </Message>
  );
}

function MarkdownContent({ content, streaming }: { content: string; streaming: boolean }) {
  return (
    <div className="markdown-preview prose prose-sm max-w-none break-words text-foreground dark:prose-invert prose-pre:bg-transparent prose-pre:p-0">
      <ReactMarkdown
        remarkPlugins={[remarkGfm, remarkBreaks, remarkMath]}
        rehypePlugins={[rehypeKatex]}
        components={{
          a: ({ href, children }) => <a href={href} onClick={(event) => { event.preventDefault(); if (href) void window.hearth.openExternal(href); }}>{children}</a>,
          pre: ({ children }) => <>{children}</>,
          code: ({ className, children }) => {
            const language = /language-([\w-]+)/.exec(className ?? '')?.[1];
            const value = String(children).replace(/\n$/, '');
            return language
              ? <CodeBlock code={value} language={agentCodeLanguage(language)} status={streaming ? 'streaming' : 'complete'} showLineNumbers={value.includes('\n')} />
              : <code className={cn('markdown-inline-code', className)}>{children}</code>;
          },
        }}
      >{content}</ReactMarkdown>
    </div>
  );
}

function ChatActivityRow({ activity, onRefresh }: { activity: ChatActivity; onRefresh: () => Promise<void> }) {
  if (activity.kind === 'approval') {
    return <ToolApproval
      tool={activity.title}
      description={activity.detail}
      status={activity.status === 'pending' ? 'pending' : activity.status === 'failed' ? 'error' : 'complete'}
      onApprove={activity.requestId ? () => void window.hearth.chat.respondApproval({ threadId: activity.threadId, requestId: activity.requestId!, decision: 'accept' }).then(onRefresh) : undefined}
      onAlwaysAllow={activity.requestId ? () => void window.hearth.chat.respondApproval({ threadId: activity.threadId, requestId: activity.requestId!, decision: 'acceptForSession' }).then(onRefresh) : undefined}
      onDeny={activity.requestId ? () => void window.hearth.chat.respondApproval({ threadId: activity.threadId, requestId: activity.requestId!, decision: 'decline' }).then(onRefresh) : undefined}
    />;
  }
  if (activity.kind === 'user-input') {
    const questions = activityQuestions(activity.payload);
    return <ApprovalCard
      title={activity.title}
      description={questions.length === 1 && questions[0]?.title === 'Response' ? activity.detail : undefined}
      questions={questions}
      status={activity.status === 'pending' ? 'pending' : activity.status === 'failed' ? 'rejected' : 'answered'}
      onSubmit={activity.requestId ? (answers) => {
        const values = Object.fromEntries(Object.entries(answers).map(([id, answer]) => [
          id,
          [...answer.selected, ...(answer.custom?.trim() ? [answer.custom.trim()] : [])],
        ]));
        void window.hearth.chat.respondUserInput({ threadId: activity.threadId, requestId: activity.requestId!, answers: values }).then(onRefresh);
      } : undefined}
    />;
  }
  if (activity.kind === 'plan') {
    return <TodoList items={[{ id: activity.id, title: activity.title, detail: activity.detail, status: activity.status === 'completed' ? 'completed' : 'in-progress' }]} defaultOpen />;
  }
  return <AgentActivity
    items={[{ id: activity.id, type: 'trace', kind: activity.kind === 'tool' ? 'run' : 'message', label: activity.title, detail: activity.detail }]}
    status={activity.status === 'pending' || activity.status === 'running' ? 'working' : 'complete'}
    defaultOpen={activity.status === 'pending' || activity.status === 'running'}
  />;
}

/** Normalizes structured questions emitted by different Providers without changing their answer identifiers. */
function activityQuestions(payload: Record<string, unknown>): ApprovalCardQuestion[] {
  const records = findQuestionRecords(payload);
  if (!records) return [{ id: 'response', title: 'Response', allowCustom: true }];
  return records.map((record, index) => {
    const id = firstString(record, ['id', 'questionId', 'questionID']) ?? `question-${index + 1}`;
    const title = firstString(record, ['question', 'title', 'prompt', 'header']) ?? `Question ${index + 1}`;
    const rawOptions = Array.isArray(record.options) ? record.options : [];
    const options = rawOptions.flatMap((option) => {
      if (typeof option === 'string') return [{ value: option, label: option }];
      if (!isRecord(option)) return [];
      const label = firstString(option, ['label', 'value', 'name', 'title']);
      if (!label) return [];
      return [{ value: firstString(option, ['value', 'label', 'name', 'title']) ?? label, label }];
    });
    return {
      id,
      title,
      ...(options.length > 0 ? { options } : {}),
      multiple: record.multiSelect === true || record.multiple === true,
      allowCustom: options.length === 0 || record.allowCustom === true,
    };
  });
}

/** Finds the nearest question collection inside Provider-specific event envelopes. */
function findQuestionRecords(value: unknown): Array<Record<string, unknown>> | undefined {
  if (!isRecord(value)) return undefined;
  if (Array.isArray(value.questions)) {
    const records = value.questions.filter(isRecord);
    if (records.length > 0) return records;
  }
  for (const child of Object.values(value)) {
    const found = findQuestionRecords(child);
    if (found) return found;
  }
  return undefined;
}

function firstString(record: Record<string, unknown>, keys: readonly string[]): string | undefined {
  for (const key of keys) if (typeof record[key] === 'string' && record[key]) return record[key];
  return undefined;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function agentCodeLanguage(language: string): 'bash' | 'diff' | 'json' | 'text' | 'tsx' | 'typescript' {
  if (language === 'sh' || language === 'shell') return 'bash';
  if (language === 'ts') return 'typescript';
  if (language === 'js' || language === 'jsx') return 'tsx';
  if (language === 'bash' || language === 'diff' || language === 'json' || language === 'tsx' || language === 'typescript') return language;
  return 'text';
}

function errorMessage(reason: unknown): string {
  return reason instanceof Error ? reason.message : String(reason);
}
