import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { LexicalComposer } from '@lexical/react/LexicalComposer';
import { RichTextPlugin } from '@lexical/react/LexicalRichTextPlugin';
import { ContentEditable } from '@lexical/react/LexicalContentEditable';
import { HistoryPlugin } from '@lexical/react/LexicalHistoryPlugin';
import { OnChangePlugin } from '@lexical/react/LexicalOnChangePlugin';
import { LexicalErrorBoundary } from '@lexical/react/LexicalErrorBoundary';
import { useLexicalComposerContext } from '@lexical/react/LexicalComposerContext';
import { $createTextNode, $getRoot, $getSelection, $isRangeSelection, COMMAND_PRIORITY_HIGH, KEY_DOWN_COMMAND, CLEAR_HISTORY_COMMAND } from 'lexical';
import { useTranslation } from 'react-i18next';
import { HugeiconsIcon } from '@hugeicons/react';
import { Attachment01Icon, Cancel01Icon } from '@hugeicons/core-free-icons';
import { Button } from '@hearth/ui/components/button';
import { Button as MotionButton } from '@hearth/ui/components/motion/button/index';
import { AnimatePresence, motion, useReducedMotion } from 'motion/react';
import { SPRING_SWAP } from '@hearth/ui/lib/ease';
import { Dialog, DialogContent, DialogTitle } from '@hearth/ui/components/dialog';
import { cn } from '@hearth/ui/lib/utils';
import type { ChatContext, ChatImage, ChatResource, ThreadId, WorkspaceId } from '@hearth/contracts';
import { useAppStore } from '../../store/app-store';

import { ChatMentionNode, composerLeaves, composerPointOffset, selectComposerRange, readComposerReferences, restoreComposerDocument } from './chat-composer-nodes';
import { detectComposerTrigger, resolveInlineRanges, type ComposerTrigger } from './chat-composer-document';
import { ComposerMenu, composerMenuItemId, type ComposerMenuItem } from './chat-composer-menu';
import { ComposerClipboardPlugin } from './chat-composer-clipboard';

interface ChatComposerProps {
  threadId: ThreadId;
  workspaceId: WorkspaceId;
  value: string;
  onValueChange(value: string): void;
  onSubmit(): void;
  onStop(): void;
  loading?: boolean;
  readOnly?: boolean;
  submitDisabled?: boolean;
  placeholder?: string;
  submitLabel?: string;
  stopLabel?: string;
  className?: string;
  leadingAction?: ReactNode;
  trailingAction?: ReactNode;
  minRows?: number;
  maxRows?: number;
  'aria-label'?: string;
}

function ComposerSendIcon() {
  return <svg className="size-4" viewBox="0 0 14 14" fill="none" aria-hidden="true">
    <path d="M7 11.5V2.5M7 2.5L3 6.5M7 2.5L11 6.5" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" />
  </svg>;
}

function ComposerStopIcon() {
  return <svg className="size-4" viewBox="0 0 12 12" fill="currentColor" aria-hidden="true">
    <rect x="2" y="2" width="8" height="8" rx="1.5" />
  </svg>;
}

/** Provides a Chat-only rich input while preserving the existing Composer controls. */
export function ChatComposer(props: ChatComposerProps) {
  const config = useMemo(() => ({ namespace: `chat-${props.threadId}`, nodes: [ChatMentionNode], onError: (error: Error) => { throw error; } }), [props.threadId]);
  return <LexicalComposer key={props.threadId} initialConfig={config}><ComposerEditor {...props} /></LexicalComposer>;
}

/** Synchronizes product drafts with Lexical and discovers resources only while a menu is open. */
function ComposerEditor(props: ChatComposerProps) {
  const { t } = useTranslation();
  const reduceMotion = useReducedMotion() ?? false;
  const [editor] = useLexicalComposerContext();
  const state = useAppStore((store) => store.chatThreads[props.threadId]);
  const doc = state?.draftDocument;
  const inputRef = useRef<HTMLInputElement>(null);
  const wrapperRef = useRef<HTMLDivElement>(null);
  const [error, setError] = useState('');
  const [uploading, setUploading] = useState(false);
  const [trigger, setTrigger] = useState<ComposerTrigger | null>(null);
  const dismissedTrigger = useRef<string | null>(null);
  const [searchStatus, setSearchStatus] = useState<'loading' | 'ready' | 'error'>('loading');
  const [items, setItems] = useState<ComposerMenuItem[]>([]);
  const [activeId, setActiveId] = useState('');
  const lastDocument = useRef<string | undefined>(undefined);
  const inlineIds = useRef(new Set<string>());
  const resourceCache = useRef<{ key: string; expires: number; promise: Promise<ChatResource[]> } | undefined>(undefined);
  const keyHandler = useRef<(event: KeyboardEvent) => boolean>(() => false);
  useEffect(() => editor.registerCommand(KEY_DOWN_COMMAND, (event) => keyHandler.current(event), COMMAND_PRIORITY_HIGH), [editor]);

  /** Applies only external draft revisions; local edits preserve selection and history. */
  useEffect(() => {
    const signature = JSON.stringify([props.value, doc?.inlineReferences, doc?.contexts]);
    if (lastDocument.current === signature) return;
    lastDocument.current = signature;
    inlineIds.current = new Set(resolveInlineRanges(props.value, doc).map(({ contextId }) => contextId));
    editor.update(() => restoreComposerDocument(props.value, doc), { tag: 'external-draft' });
    editor.dispatchCommand(CLEAR_HISTORY_COMMAND, undefined);
    setTrigger(null);
  }, [doc?.inlineReferences, doc?.contexts, editor, props.value]);

  useEffect(() => { editor.setEditable(!props.readOnly); }, [editor, props.readOnly]);

  /** Imports image bytes before adding durable references, preserving concurrent text edits. */
  const addImages = async (files: File[]) => {
    if (!files.length || uploading || props.readOnly) return;
    setUploading(true);
    setError('');
    try {
      if ((doc?.images.length ?? 0) + files.length > 8 || files.some((file) => file.size > 10 * 1024 * 1024)) throw new Error(t('chatComposer.imageLimit'));
      const added: ChatImage[] = [];
      for (const file of files) {
        const data = await new Promise<string>((resolve, reject) => {
          const reader = new FileReader();
          reader.onload = () => resolve(String(reader.result).split(',')[1] ?? '');
          reader.onerror = () => reject(reader.error);
          reader.readAsDataURL(file);
        });
        const result = await window.hearth.chat.action(props.threadId, { action: 'image.import', name: file.name || 'image', data });
        if (result.action === 'image.import') added.push(result.image);
      }
      const current = useAppStore.getState().chatThreads[props.threadId];
      if (!current) return;
      useAppStore.getState().setChatDraft(props.threadId, current.draft, { ...current.draftDocument, version: 1, contexts: current.draftDocument?.contexts ?? [], images: [...(current.draftDocument?.images ?? []), ...added] });
    } catch (reason) { setError(reason instanceof Error ? reason.message : String(reason)); }
    finally { setUploading(false); }
  };

  useEffect(() => {
    let cancelled = false;
    setActiveId('');
    setItems([]);
    setSearchStatus('loading');
    if (!trigger) { setItems([]); return; }
    const load = async () => {
      if (trigger.marker === '@') {
        const result = await window.hearth.chat.action(props.threadId, { action: 'files.search', query: trigger.query });
        return result.action === 'files.search' ? (result.entries ?? result.paths.map((path) => ({ path, kind: 'file' as const }))).map(({ path, kind }) => ({ label: path, description: path.includes('/') ? path.slice(0, path.lastIndexOf('/')) : '', kind: 'file' as const, pathKind: kind })) : [];
      }
      const thread = useAppStore.getState().chatThreads[props.threadId]?.snapshot?.thread;
      const key = `${props.workspaceId}:${thread?.providerInstanceId}:${thread?.modelId}`;
      if (!resourceCache.current || resourceCache.current.key !== key || resourceCache.current.expires < Date.now()) {
        resourceCache.current = { key, expires: Date.now() + 30_000, promise: window.hearth.chat.action(props.threadId, { action: 'resources' }).then((result) => result.action === 'resources' ? result.resources : []) };
      }
      const resources = await resourceCache.current.promise;
      const builtins = trigger.marker === '/' ? ['model', 'plan', 'default'].map((label) => ({ label, description: `/${label}`, kind: 'mode' as const })) : [];
      return [...builtins, ...resources.filter((resource) => resource.kind === (trigger.marker === '$' ? 'skill' : 'command')).map((resource) => ({ ...resource, label: resource.name }))].filter((item) => item.label.toLowerCase().includes(trigger.query.toLowerCase())).slice(0, 30);
    };
    const timer = setTimeout(() => { void load().then((result) => { if (!cancelled) { setItems(result); setActiveId(result[0] ? composerMenuItemId(result[0]) : ''); setSearchStatus('ready'); } }).catch(() => { if (!cancelled) { setItems([]); setSearchStatus('error'); } }); }, 150);
    return () => { cancelled = true; clearTimeout(timer); };
  }, [props.threadId, props.workspaceId, trigger?.marker, trigger?.query, state?.snapshot?.thread.providerInstanceId, state?.snapshot?.thread.modelId]);

  /** Replaces the active trigger range without disturbing text after the cursor. */
  const selectItem = (item: (typeof items)[number]) => {
    if (!trigger) return;
    editor.update(() => {
      const currentSelection = $getSelection();
      if (!$isRangeSelection(currentSelection) || !currentSelection.isCollapsed()) return;
      const current = detectComposerTrigger($getRoot().getTextContent(), composerPointOffset(currentSelection.anchor), readComposerReferences().ranges);
      if (!current || current.start !== trigger.start || current.query !== trigger.query) return;
      const selection = selectComposerRange(current.start, current.end);
      if (item.kind === 'mode') {
        selection.insertText('');
        if (item.label === 'model') wrapperRef.current?.querySelector<HTMLButtonElement>('[data-provider-model-trigger]')?.click();
        else void useAppStore.getState().configureChatThread(props.threadId, { field: 'interactionMode', value: item.label as 'plan' | 'default' });
      } else if (item.kind === 'command') {
        selection.insertText(`/${item.label} `);
        const current = useAppStore.getState().chatThreads[props.threadId];
        useAppStore.getState().setChatDraft(props.threadId, $getRoot().getTextContent(), { ...current?.draftDocument, version: 1, images: current?.draftDocument?.images ?? [], contexts: current?.draftDocument?.contexts ?? [], nativeCommand: item.label });
      }
      else {
        const context: ChatContext = { id: crypto.randomUUID(), kind: item.kind, label: item.label, text: item.kind === 'file' ? `${item.pathKind === 'directory' ? 'Directory' : 'File'}: ${item.label}` : `Use skill: ${item.label}`, ...(item.pathKind ? { pathKind: item.pathKind } : {}) };
        inlineIds.current.add(context.id);
        selection.insertNodes([new ChatMentionNode(context), $createTextNode(' ')]);

      }
    });
    setTrigger(null);
    editor.focus();
  };

  const canSend = !props.submitDisabled && !uploading && Boolean(props.value.trim() || doc?.images.length || doc?.contexts.length);
  // Consume completion and send keys before Lexical inserts a paragraph or changes the active trigger.
  keyHandler.current = (event) => {
    if (event.isComposing || editor.isComposing()) return false;
    if (trigger && ['ArrowDown', 'ArrowUp', 'Enter', 'Tab', 'Escape'].includes(event.key)) {
      event.preventDefault();
      if (event.key === 'Escape') { dismissedTrigger.current = JSON.stringify(trigger); setTrigger(null); }
      else if (items.length && (event.key === 'ArrowDown' || event.key === 'ArrowUp')) setActiveId((id) => {
        const index = items.findIndex((item) => composerMenuItemId(item) === id);
        return composerMenuItemId(items[(Math.max(0, index) + (event.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length]!);
      });
      else if (event.key === 'Enter' || event.key === 'Tab') {
        const item = items.find((candidate) => composerMenuItemId(candidate) === activeId);
        if (item) selectItem(item);
      }
      return true;
    }
    if (['ArrowLeft', 'ArrowRight', 'Backspace', 'Delete'].includes(event.key) && !event.shiftKey && !event.metaKey && !event.ctrlKey && !event.altKey) {
      // Command handlers already run inside an editor update; a nested no-op update dirties native selection.
      const selection = $getSelection();
      if ($isRangeSelection(selection) && selection.isCollapsed()) {
        const offset = composerPointOffset(selection.anchor);
        const backward = event.key === 'ArrowLeft' || event.key === 'Backspace';
        const target = composerLeaves().find(({ node, start, end }) => node instanceof ChatMentionNode && (backward ? end === offset : start === offset));
        if (target) {
          if (event.key === 'Backspace' || event.key === 'Delete') target.node.remove();
          selectComposerRange(backward ? target.start : event.key === 'Delete' ? target.start : target.end);
          event.preventDefault();
          return true;
        }
      }
    }
    if (event.key === 'Enter' && !event.shiftKey) {
      event.preventDefault();
      if (canSend && !props.loading) props.onSubmit();
      return true;
    }
    return false;
  };
  return <div ref={wrapperRef} className={cn('relative rounded-2xl border border-border bg-card', props.className)}
    onBlur={(event) => { if (!event.currentTarget.contains(event.relatedTarget)) setTrigger(null); }}
    onDragOver={(event) => { if (event.dataTransfer.types.includes('Files')) event.preventDefault(); }}
    onDrop={(event) => { if (event.dataTransfer.files.length) { event.preventDefault(); void addImages(Array.from(event.dataTransfer.files)); } }}
    onPaste={(event) => { const files = Array.from(event.clipboardData.files); if (files.length) { event.preventDefault(); void addImages(files); } }}>
    {doc?.images.length || doc?.contexts.some((context) => !inlineIds.current.has(context.id)) ? <div data-slot="chat-composer-attachments" className="app-scrollbar flex max-w-full flex-nowrap gap-2 overflow-x-auto px-3 pt-3">
      {doc?.images.map((image) => <div key={image.id} className="relative shrink-0"><ChatImagePreview threadId={props.threadId} image={image} variant="composer" /><Button type="button" size="icon-xs" variant="secondary" className="absolute right-1 top-1 rounded-full" aria-label={t('chatComposer.remove')} disabled={props.readOnly} onClick={() => useAppStore.getState().setChatDraft(props.threadId, props.value, { ...doc, images: doc.images.filter(({ id }) => id !== image.id) })}><HugeiconsIcon icon={Cancel01Icon} /></Button></div>)}
      {doc?.contexts.filter((context) => !inlineIds.current.has(context.id)).map((context) => <span key={context.id} className="flex h-7 max-w-72 shrink-0 items-center gap-1 rounded-full border border-border/70 bg-muted/45 pl-2.5 pr-1 text-xs"><span className="truncate">{context.label}</span><Button type="button" size="icon-xs" variant="ghost" className="rounded-full" aria-label={t('chatComposer.remove')} disabled={props.readOnly} onClick={() => useAppStore.getState().setChatDraft(props.threadId, props.value, { ...doc, contexts: doc.contexts.filter(({ id }) => id !== context.id) })}><HugeiconsIcon icon={Cancel01Icon} /></Button></span>)}
    </div> : null}
    <div className="relative px-3 pt-3">
      <RichTextPlugin contentEditable={<ContentEditable role="combobox" aria-autocomplete="list" aria-expanded={Boolean(trigger)} aria-label={props['aria-label']} className="app-scrollbar min-h-20 max-h-64 overflow-y-auto whitespace-pre-wrap break-words text-[length:var(--ui-font-size)] outline-none" />} placeholder={<span className="pointer-events-none absolute left-3 top-3 text-muted-foreground">{props.placeholder}</span>} ErrorBoundary={LexicalErrorBoundary} />
      <HistoryPlugin />
      <ComposerClipboardPlugin />
      <OnChangePlugin ignoreSelectionChange={false} onChange={(editorState, _editor, tags) => {
        if (tags.has('external-draft')) return;
        editorState.read(() => {
          const text = $getRoot().getTextContent();
          const current = useAppStore.getState().chatThreads[props.threadId];
          const { contexts: mentions, ranges } = readComposerReferences();
          const contexts = [...(current?.draftDocument?.contexts.filter((context) => !inlineIds.current.has(context.id)) ?? []), ...mentions];
          inlineIds.current = new Set(mentions.map(({ id }) => id));
          const document = { ...current?.draftDocument, version: 1 as const, images: current?.draftDocument?.images ?? [], contexts: [...new Map(contexts.map((context) => [context.id, context])).values()], inlineReferences: { version: 1 as const, ranges } };
          lastDocument.current = JSON.stringify([text, document.inlineReferences, document.contexts]);
          if (text !== current?.draft || JSON.stringify(document) !== JSON.stringify(current?.draftDocument)) useAppStore.getState().setChatDraft(props.threadId, text, document);
          const selection = $getSelection();
          const next = $isRangeSelection(selection) && selection.isCollapsed() ? detectComposerTrigger(text, composerPointOffset(selection.anchor), ranges) : null;
          const signature = JSON.stringify(next);
          if (dismissedTrigger.current !== signature) dismissedTrigger.current = null;
          setTrigger((previous) => JSON.stringify(previous) === signature ? previous : dismissedTrigger.current === signature ? null : next);
          if ($isRangeSelection(selection)) {
            const first = composerPointOffset(selection.anchor), last = composerPointOffset(selection.focus);
            for (const element of wrapperRef.current?.querySelectorAll<HTMLElement>('[data-chat-reference]') ?? []) {
              const selected = ranges.some((range) => range.contextId === element.dataset.chatReference && range.start < Math.max(first, last) && range.end > Math.min(first, last));
              element.toggleAttribute('data-selected', selected);
            }
          }
        });
      }} />
    </div>
    {trigger ? <ComposerMenu anchor={wrapperRef} items={items} activeId={activeId} status={searchStatus} onActive={setActiveId} onSelect={selectItem} /> : null}
    {error ? <p role="alert" className="px-3 text-xs text-destructive">{error}</p> : null}
    <div className="flex items-center gap-1 p-2">
      <input ref={inputRef} type="file" multiple accept="image/png,image/jpeg,image/gif,image/webp" className="hidden" onChange={(event) => { void addImages(Array.from(event.target.files ?? [])); event.target.value = ''; }} />
      <Button type="button" variant="ghost" size="icon-sm" aria-label={t('chatComposer.attachImage')} disabled={uploading || props.readOnly || state?.snapshot?.capabilities?.images === false} onClick={() => inputRef.current?.click()}><HugeiconsIcon icon={Attachment01Icon} /></Button>
      {props.leadingAction}
      {props.trailingAction}
      <MotionButton type="button" size="icon" className=" size-8 shrink-0 rounded-full" disabled={props.loading ? false : !canSend} aria-label={props.loading ? props.stopLabel : props.submitLabel} onClick={() => { if (props.loading) props.onStop(); else props.onSubmit(); editor.focus(); }}>
        {/* Keep the action swap within its fixed slot and honor reduced motion. */}
        <AnimatePresence initial={false} mode="popLayout">
          <motion.span
            key={props.loading ? 'stop' : 'send'}
            initial={reduceMotion ? { opacity: 1 } : { opacity: 0, y: 3, scale: 0.8 }}
            animate={{ opacity: 1, y: 0, scale: 1 }}
            exit={reduceMotion ? { opacity: 0 } : { opacity: 0, y: -3, scale: 0.8 }}
            transition={reduceMotion ? { duration: 0 } : SPRING_SWAP}
            className="grid place-items-center"
          >
            {props.loading ? <ComposerStopIcon /> : <ComposerSendIcon />}
          </motion.span>
        </AnimatePresence>
      </MotionButton>
    </div>
  </div>;
}

/** Reads owned image bytes on demand and exposes a full-size preview without external requests. */
export function ChatImagePreview({ threadId, image, variant = 'composer' }: { threadId: ThreadId; image: ChatImage; variant?: 'composer' | 'message' }) {
  const [url, setUrl] = useState('');
  const [expanded, setExpanded] = useState(false);
  const { t } = useTranslation();
  useEffect(() => {
    let active = true;
    void window.hearth.chat.action(threadId, { action: 'image.read', id: image.id }).then((result) => { if (active && result.action === 'image.read') setUrl(`data:${result.image.mimeType};base64,${result.image.data}`); }).catch(() => undefined);
    return () => { active = false; };
  }, [image.id, threadId]);
  const compact = variant === 'composer';
  const previewSize = compact ? 'max-h-16 max-w-28' : 'max-h-48 max-w-80';
  return <><button type="button" onClick={() => setExpanded(true)} disabled={!url} className={cn('inline-flex shrink-0 items-center justify-center overflow-hidden rounded-lg border bg-muted/30', previewSize)}>{url ? <img src={url} alt={image.name} className={cn('block h-auto w-auto object-contain', previewSize)} /> : <span className={cn('truncate px-3 py-2 text-xs text-muted-foreground', compact ? 'max-w-28' : 'max-w-80')}>{image.name}</span>}</button><Dialog open={expanded} onOpenChange={setExpanded}><DialogContent closeLabel={t('chatComposer.close')} aria-describedby={undefined} className="max-h-[90vh] max-w-[90vw]"><DialogTitle>{image.name}</DialogTitle><img src={url} alt={image.name} className="max-h-[80vh] max-w-full object-contain" /></DialogContent></Dialog></>;
}
