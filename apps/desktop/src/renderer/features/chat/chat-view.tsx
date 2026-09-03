import { useVirtualizer } from '@tanstack/react-virtual';
import { HugeiconsIcon } from '@hugeicons/react';
import { AlertCircleIcon, ArrowDown01Icon, Attachment01Icon, ComputerTerminal01Icon, Edit02Icon, EllipsisIcon, File01Icon, PencilLineIcon, Search01Icon, ShieldCheckIcon, ShieldQuestionMarkIcon, Task01Icon, Wrench01Icon } from '@hugeicons/core-free-icons';
import type { ApprovalDecision, ChatActivity, ChatMessage, ChatTab, ModelSelection } from '@hearth/contracts';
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
import ReactMarkdown, { defaultUrlTransform } from 'react-markdown';
import remarkBreaks from 'remark-breaks';
import remarkGfm from 'remark-gfm';
import remarkMath from 'remark-math';
import rehypeKatex from 'rehype-katex';
import 'katex/dist/katex.min.css';
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';

import { ProviderModelPicker } from '../providers/provider-model-picker';
import { useAppStore } from '../../store/app-store';
import { chatComposerLayout } from './chat-composer-layout';
import { chatPermissionOptions, normalizeChatRuntimeMode } from './chat-permissions';
import { resolveChatFileLink } from './chat-file-links';
import { buildChatTimeline } from './chat-timeline';

/** Renders one durable Thread while keeping Workspace resources outside the Chat lifecycle. */
export function ChatView({ tab }: { tab: ChatTab }) {
  const { t } = useTranslation();
  const providerEntries = useAppStore((state) => state.providerEntries);
  const loadProviders = useAppStore((state) => state.loadProviders);
  const chatState = useAppStore((state) => state.chatThreads[tab.threadId]);
  const loadChatThread = useAppStore((state) => state.loadChatThread);
  const configureChatThread = useAppStore((state) => state.configureChatThread);
  const setChatDraft = useAppStore((state) => state.setChatDraft);
  const sendChatMessage = useAppStore((state) => state.sendChatMessage);
  const interruptChatThread = useAppStore((state) => state.interruptChatThread);
  const respondChatApproval = useAppStore((state) => state.respondChatApproval);
  const respondChatUserInput = useAppStore((state) => state.respondChatUserInput);
  const setChatScroll = useAppStore((state) => state.setChatScroll);
  const projects = useAppStore((state) => state.projects);
  const openFile = useAppStore((state) => state.openFile);
  const snapshot = chatState?.snapshot;
  const draft = chatState?.draft ?? '';
  const error = chatState?.error;
  const submitting = chatState?.mutation === 'send';
  const configurationPending = chatState?.mutation === 'configuration';
  const [composerWidth, setComposerWidth] = useState<number | null>(null);
  const [expandedToolGroups, setExpandedToolGroups] = useState<Set<string>>(() => new Set());
  const chatViewRef = useRef<HTMLElement | null>(null);
  const composerRef = useRef<HTMLDivElement>(null);
  const viewportRef = useRef<HTMLDivElement>(null);
  const followOutputRef = useRef(useAppStore.getState().chatScrollByThread[tab.threadId]?.followOutput ?? true);
  const restoredScrollRef = useRef(false);

  useEffect(() => {
    void loadProviders();
    void loadChatThread(tab.threadId);
  }, [loadChatThread, loadProviders, tab.threadId]);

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

  const rows = useMemo(() => snapshot ? buildChatTimeline(snapshot) : [], [snapshot]);
  const workspacePath = useMemo(() => projects.flatMap(({ workspaces }) => workspaces).find(({ id }) => id === tab.workspaceId)?.path, [projects, tab.workspaceId]);
  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => viewportRef.current,
    estimateSize: (index) => rows[index]?.type === 'message' ? 92 : 76,
    getItemKey: (index) => rows[index]?.id ?? index,
    overscan: 8,
  });

  /** Restores a semantic Timeline anchor after the virtual list has measured its rows. */
  useLayoutEffect(() => {
    if (restoredScrollRef.current || rows.length === 0) return;
    restoredScrollRef.current = true;
    const saved = useAppStore.getState().chatScrollByThread[tab.threadId] ?? { followOutput: true };
    followOutputRef.current = saved.followOutput;
    requestAnimationFrame(() => {
      if (saved.followOutput) {
        virtualizer.scrollToIndex(rows.length - 1, { align: 'end' });
        return;
      }
      const anchorIndex = saved.anchorId ? rows.findIndex(({ id }) => id === saved.anchorId) : -1;
      if (anchorIndex < 0) {
        followOutputRef.current = true;
        setChatScroll(tab.threadId, { followOutput: true });
        virtualizer.scrollToIndex(rows.length - 1, { align: 'end' });
        return;
      }
      virtualizer.scrollToIndex(anchorIndex, { align: 'start' });
      requestAnimationFrame(() => {
        const viewport = viewportRef.current;
        const anchor = virtualizer.getVirtualItems().find(({ index }) => index === anchorIndex);
        if (viewport && anchor) viewport.scrollTop = anchor.start + (saved.anchorOffset ?? 0);
      });
    });
  }, [rows, setChatScroll, tab.threadId, virtualizer]);

  useEffect(() => {
    if (!restoredScrollRef.current || !followOutputRef.current || rows.length === 0) return;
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
  const running = (chatState?.status ?? snapshot?.thread.status) === 'running';
  const { compactControls: compactComposer, compactModelPicker } = chatComposerLayout(composerWidth);

  /** Saves a new selection against the latest Thread revision before the first Message exists. */
  const selectModel = (selection: ModelSelection) => {
    if (!snapshot || locked || running || configurationPending) return;
    const nextEntry = providerEntries.find((entry) => entry.config.instanceId === selection.instanceId);
    const nextRuntimeMode = nextEntry
      ? normalizeChatRuntimeMode(nextEntry.config.kind, snapshot.thread.runtimeMode)
      : snapshot.thread.runtimeMode;
    void configureChatThread(tab.threadId, { ...selection, runtimeMode: nextRuntimeMode });
  };

  /** Persists modes independently from the Provider and model lock. */
  const updateModes = (patch: { interactionMode?: 'default' | 'plan'; runtimeMode?: RuntimeMode }) => {
    if (!snapshot || !selected || running || configurationPending) return;
    void configureChatThread(tab.threadId, { ...selected, ...patch });
  };

  /** Debounces durable draft writes without treating draft content as a Message. */
  const changeDraft = (value: string) => {
    setChatDraft(tab.threadId, value);
  };

  /** Flushes the draft revision before sending so Runtime can enforce optimistic concurrency. */
  const send = () => {
    followOutputRef.current = true;
    setChatScroll(tab.threadId, { followOutput: true });
    void sendChatMessage(tab.threadId);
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
          const followOutput = viewport.scrollHeight - viewport.scrollTop - viewport.clientHeight < 96;
          followOutputRef.current = followOutput;
          if (followOutput) {
            setChatScroll(tab.threadId, { followOutput: true });
            return;
          }
          const anchor = virtualizer.getVirtualItems().find(({ end }) => end >= viewport.scrollTop);
          setChatScroll(tab.threadId, {
            followOutput: false,
            ...(anchor ? { anchorId: rows[anchor.index]?.id, anchorOffset: viewport.scrollTop - anchor.start } : {}),
          });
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
                    ? <ChatMessageRow message={row.value} workspacePath={workspacePath} onOpenFile={(relativePath, line, column) => void openFile(relativePath, relativePath.split('/').at(-1) ?? relativePath, line ? { line, ...(column ? { column } : {}) } : undefined)} />
                    : row.type === 'tool-group'
                      ? <ToolActivityGroup activities={row.values} expanded={expandedToolGroups.has(row.id)} onExpandedChange={(expanded) => setExpandedToolGroups((current) => {
                          const next = new Set(current);
                          if (expanded) next.add(row.id); else next.delete(row.id);
                          return next;
                        })} />
                      : <ChatActivityRow
                        activity={row.value}
                        onApproval={(requestId, decision) => void respondChatApproval(tab.threadId, requestId, decision)}
                        onUserInput={(input) => void respondChatUserInput({ threadId: tab.threadId, ...input })}
                      />}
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
            onStop={() => void interruptChatThread(tab.threadId)}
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

function ChatMessageRow({ message, workspacePath, onOpenFile }: { message: ChatMessage; workspacePath?: string; onOpenFile: (relativePath: string, line?: number, column?: number) => void }) {
  if (message.stream === 'reasoning') {
    return <AgentActivity items={[{ id: message.id, type: 'text', content: message.content }]} status={message.status === 'streaming' ? 'working' : 'complete'} defaultOpen={message.status === 'streaming'} />;
  }
  const user = message.role === 'user';
  return (
    <Message from={message.role} animateIn={message.status === 'pending'}>
      <MessageContent>
        <MessageBubble variant={user ? 'soft' : 'ghost'}>
          <MessageBubbleContent className={cn(!user && 'w-full max-w-none', message.status === 'failed' && 'text-destructive')}>
            <MarkdownContent content={message.content} streaming={message.status === 'streaming'} workspacePath={workspacePath} onOpenFile={onOpenFile} />
          </MessageBubbleContent>
        </MessageBubble>
      </MessageContent>
    </Message>
  );
}

function MarkdownContent({ content, streaming, workspacePath, onOpenFile }: { content: string; streaming: boolean; workspacePath?: string; onOpenFile: (relativePath: string, line?: number, column?: number) => void }) {
  return (
    <div className="markdown-preview prose prose-sm max-w-none break-words text-foreground dark:prose-invert prose-pre:bg-transparent prose-pre:p-0">
      <ReactMarkdown
        urlTransform={(url) => url.startsWith('file:') ? url : defaultUrlTransform(url)}
        remarkPlugins={[remarkGfm, remarkBreaks, remarkMath]}
        rehypePlugins={[rehypeKatex]}
        components={{
          a: ({ href, children }) => {
            const file = href && workspacePath ? resolveChatFileLink(href, workspacePath) : undefined;
            if (file) return <button type="button" disabled={!file.openable} className={cn('font-mono underline underline-offset-2', file.openable ? 'cursor-pointer' : 'cursor-default text-muted-foreground')} title={file.path} onClick={() => file.relativePath && onOpenFile(file.relativePath, file.line, file.column)}>{children}</button>;
            return <a href={href} onClick={(event) => { event.preventDefault(); if (href) void window.hearth.openExternal(href); }}>{children}</a>;
          },
          pre: ({ children }) => <>{children}</>,
          code: ({ className, children }) => {
            const language = /language-([\w-]+)/.exec(className ?? '')?.[1];
            const value = String(children).replace(/\n$/, '');
            return language
              ? <CodeBlock code={value} language={agentCodeLanguage(language)} status={streaming ? 'streaming' : 'complete'} showLineNumbers={value.includes('\n')} />
              : (() => {
                  const file = workspacePath ? resolveChatFileLink(value, workspacePath) : undefined;
                  return file
                    ? <button type="button" disabled={!file.openable} className={cn('markdown-inline-code font-mono', file.openable ? 'cursor-pointer hover:text-foreground' : 'cursor-default text-muted-foreground')} title={file.path} onClick={() => file.relativePath && onOpenFile(file.relativePath, file.line, file.column)}>{children}</button>
                    : <code className={cn('markdown-inline-code', className)}>{children}</code>;
                })();
          },
        }}
      >{content}</ReactMarkdown>
    </div>
  );
}

/** Shows the newest tool call by default and reveals previous calls in chronological order. */
function ToolActivityGroup({ activities, expanded, onExpandedChange }: { activities: ChatActivity[]; expanded: boolean; onExpandedChange: (expanded: boolean) => void }) {
  const previous = activities.slice(0, -1);
  const visible = expanded ? activities : activities.slice(-1);
  return <div className="space-y-0.5 text-sm">
    {previous.length > 0 ? <button type="button" className="flex h-7 items-center gap-1.5 rounded-md text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring" aria-expanded={expanded} onClick={() => onExpandedChange(!expanded)}>
      <HugeiconsIcon icon={ArrowDown01Icon} className={cn('size-3.5 transition-transform', expanded && 'rotate-180')} aria-hidden="true" />
      {expanded ? 'Show fewer tool calls' : `+${previous.length} previous tool ${previous.length === 1 ? 'call' : 'calls'}`}
    </button> : null}
    {visible.map((activity) => <ToolActivityRow key={activity.id} activity={activity} />)}
  </div>;
}

/** Renders normalized and legacy tool Activities with the same compact visual vocabulary. */
function ToolActivityRow({ activity }: { activity: ChatActivity }) {
  const action = typeof activity.payload.action === 'string' ? activity.payload.action : 'tool';
  const target = typeof activity.payload.target === 'string' ? activity.payload.target : activity.detail;
  const icon = action === 'read' ? File01Icon : action === 'edit' ? PencilLineIcon : action === 'run' ? ComputerTerminal01Icon : action === 'search' ? Search01Icon : Wrench01Icon;
  return <div className="flex min-h-8 min-w-0 items-center gap-2.5 rounded-md px-1.5 py-0.5 leading-5">
    <HugeiconsIcon icon={icon} className="size-4 shrink-0 text-muted-foreground/70" aria-hidden="true" />
    <span className="shrink-0 font-medium text-foreground/90">{activity.title}</span>
    {target ? <span className="min-w-0 flex-1 truncate rounded-lg bg-muted/80 px-2.5 py-1 font-mono text-xs text-muted-foreground/70" title={target}>{target}</span> : null}
    {activity.status === 'running' ? <span className="size-1.5 shrink-0 animate-pulse rounded-full bg-foreground/50" aria-label="Running" /> : null}
    {activity.status === 'failed' ? <HugeiconsIcon icon={AlertCircleIcon} className="size-4 shrink-0 text-destructive" aria-label="Failed" /> : null}
  </div>;
}

function ChatActivityRow({
  activity,
  onApproval,
  onUserInput,
}: {
  activity: ChatActivity;
  onApproval: (requestId: string, decision: ApprovalDecision) => void;
  onUserInput: (input: { requestId: string; answers: Record<string, string[]> }) => void;
}) {
  if (activity.kind === 'approval') {
    return <ToolApproval
      tool={activity.title}
      description={activity.detail}
      status={activity.status === 'pending' ? 'pending' : activity.status === 'failed' ? 'error' : 'complete'}
      onApprove={activity.requestId ? () => onApproval(activity.requestId!, 'accept') : undefined}
      onAlwaysAllow={activity.requestId ? () => onApproval(activity.requestId!, 'acceptForSession') : undefined}
      onDeny={activity.requestId ? () => onApproval(activity.requestId!, 'decline') : undefined}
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
        onUserInput({ requestId: activity.requestId!, answers: values });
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
