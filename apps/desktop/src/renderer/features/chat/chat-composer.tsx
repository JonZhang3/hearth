import { useHostEnvironment } from '@hearth/ui/lib/host-environment';
import { userErrorMessage } from '../../user-error-message';
import { hasChatDraftContent } from '@hearth/core/chat-draft';
import { toast } from '@hearth/ui/components/sonner';
import { useShortcutHandler } from '../shortcuts/shortcut-dispatch';
import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { LexicalComposer } from '@lexical/react/LexicalComposer';
import { RichTextPlugin } from '@lexical/react/LexicalRichTextPlugin';
import { ContentEditable } from '@lexical/react/LexicalContentEditable';
import { HistoryPlugin } from '@lexical/react/LexicalHistoryPlugin';
import { OnChangePlugin } from '@lexical/react/LexicalOnChangePlugin';
import { LexicalErrorBoundary } from '@lexical/react/LexicalErrorBoundary';
import { useLexicalComposerContext } from '@lexical/react/LexicalComposerContext';
import {
  $createTextNode,
  $getRoot,
  $getSelection,
  $isRangeSelection,
  COMMAND_PRIORITY_HIGH,
  KEY_DOWN_COMMAND,
  CLEAR_HISTORY_COMMAND,
} from 'lexical';
import { useTranslation } from 'react-i18next';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Add01Icon,
  Attachment01Icon,
  BookOpen02Icon,
  Brain01Icon,
  Cancel01Icon,
  ChartHistogramIcon,
  CpuIcon,
  FileEditIcon,
  PlugIcon,
  PuzzleIcon,
  ShrinkIcon,
  Task01Icon,
  ZapIcon,
} from '@hugeicons/core-free-icons';
import { Button } from '@hearth/ui/components/button';
import { Button as MotionButton } from '@hearth/ui/components/motion/button/index';
import { AnimatePresence, motion, useReducedMotion } from 'motion/react';
import { SPRING_SWAP } from '@hearth/ui/lib/ease';
import { ChatImageLightbox } from './chat-image-lightbox';
import { ComposerSendIcon } from './chat-composer-send-icon';
import { importChatPastedAttachments } from './chat-attachment-import';
import { cn } from '@hearth/ui/lib/utils';
import { modelHasFastMode, modelHasReasoningEffort, toggleFastModeSelection } from '@hearth/core';
import type {
  ChatContext,
  ChatDraftDocument,
  ChatAttachmentImportResult,
  ChatImage,
  ModelSelection,
  ChatResource,
  ChatActionResult,
  ThreadId,
  WorkspaceId,
} from '@hearth/contracts';
import { useAppStore } from '../../store/app-store';
import { FileTypeIcon } from '../../components/file-type-icon';

import {
  ChatMentionNode,
  ChatSkillNode,
  composerLeaves,
  composerPointOffset,
  selectComposerRange,
  readComposerReferences,
  restoreComposerDocument,
} from './chat-composer-nodes';
import {
  composerSkillInsertion,
  detectComposerTrigger,
  reconcileComposerTrigger,
  resolveInlineRanges,
  type ComposerTrigger,
} from './chat-composer-document';
import { ComposerMenu, composerMenuItemId, type ComposerMenuItem } from './chat-composer-menu';
import { commitComposerSelection } from './chat-composer-selection';
import { recallComposerMessage } from './chat-composer-history';
import { isComposerMenuKey } from './chat-composer-keyboard';
import { chatFileTypeLabel } from './chat-file-type-label';
import { ComposerClipboardPlugin } from './chat-composer-clipboard';
import { AGENTS_INIT_PROMPT } from './chat-composer-init-prompt';
import { McpStatusPopover } from '../providers/mcp-status-popover';
import { ChatStatusPopover } from './chat-status-popover';
import { BrowserAnnotationAttachments } from './chat-browser-annotation-attachments';
import { editBrowserAnnotationChatContext } from '../browser/browser-annotation-context';

interface ChatComposerProps {
  threadId: ThreadId;
  workspaceId: WorkspaceId;
  value: string;
  onValueChange(value: string): void;
  onSubmit(): void;
  onStop(): void;
  loading?: boolean;
  allowQueue?: boolean;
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

function ComposerStopIcon() {
  return (
    <svg className="size-4" viewBox="0 0 12 12" fill="currentColor" aria-hidden="true">
      <rect x="2" y="2" width="8" height="8" rx="1.5" />
    </svg>
  );
}

/** Provides a Chat-only rich input while preserving the existing Composer controls. */
export function ChatComposer(props: ChatComposerProps) {
  const config = useMemo(
    () => ({
      namespace: `chat-${props.threadId}`,
      nodes: [ChatMentionNode, ChatSkillNode],
      onError: (error: Error) => {
        throw error;
      },
    }),
    [props.threadId],
  );
  return (
    <LexicalComposer key={props.threadId} initialConfig={config}>
      <ComposerEditor {...props} />
    </LexicalComposer>
  );
}

/** Synchronizes product drafts with Lexical and retains resources for this Composer session. */
function ComposerEditor(props: ChatComposerProps) {
  const { t } = useTranslation();
  const reduceMotion = useReducedMotion() ?? false;
  const [editor] = useLexicalComposerContext();
  const hostEnvironment = useHostEnvironment();
  useEffect(
    () =>
      hostEnvironment.onMove({
        before: () => {
          editor.setRootElement(null);
        },
        after: () => {
          const root = wrapperRef.current?.querySelector<HTMLElement>('[contenteditable="true"]');
          if (root) editor.setRootElement(root);
        },
      }),
    [editor, hostEnvironment.onMove],
  );
  const state = useAppStore((store) => store.chatThreads[props.threadId]);
  const doc = state?.draftDocument;
  const wrapperRef = useRef<HTMLDivElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const [uploading, setUploading] = useState(false);
  const [resourceRevision, setResourceRevision] = useState(0);
  useEffect(() => {
    const invalidate = () => {
      resourceCache.current = undefined;
      setResourceRevision((value) => value + 1);
    };
    const unsubscribePlugins = window.hearth.plugins.onChanged(invalidate);
    const unsubscribeSkills = window.hearth.providers?.onSkillsChanged?.(invalidate);
    return () => {
      unsubscribePlugins();
      unsubscribeSkills?.();
    };
  }, []);
  const [trigger, setTrigger] = useState<ComposerTrigger | null>(null);
  const dismissedTrigger = useRef<string | null>(null);
  const triggerBehindButtonMenu = useRef<ComposerTrigger | null>(null);
  const [searchStatus, setSearchStatus] = useState<'loading' | 'ready' | 'error'>('loading');
  const [items, setItems] = useState<ComposerMenuItem[]>([]);
  const [activeId, setActiveId] = useState('');
  const [mcpStatusOpen, setMcpStatusOpen] = useState(false);
  const [statusOpen, setStatusOpen] = useState(false);
  const lastDocument = useRef<string | undefined>(undefined);
  const inlineIds = useRef(new Set<string>());
  const pendingNativeCommand = useRef<string | null | undefined>(undefined);
  const resourceCache = useRef<
    | {
        key: string;
        promise: Promise<Extract<ChatActionResult, { action: 'resources' }>>;
        resources?: ChatResource[];
      }
    | undefined
  >(undefined);
  const providerConfig = useAppStore((store) => {
    const entries = store.workspaceProviderEntries[props.workspaceId] ?? store.providerEntries;
    return JSON.stringify(
      entries.find(
        (entry) => entry.config.instanceId === state?.snapshot?.thread.providerInstanceId,
      )?.config,
    );
  });
  const resourceContext = JSON.stringify([
    props.threadId,
    props.workspaceId,
    state?.snapshot?.thread.providerInstanceId,
    state?.snapshot?.thread.modelId,
    state?.snapshot?.thread.providerAccountId,
    providerConfig,
  ]);
  const resourceKey = `${resourceContext}:${resourceRevision}`;
  const lastResources = useRef<{ context: string; resources: ChatResource[] } | undefined>(
    undefined,
  );
  const currentResourceKey = useRef(resourceKey);
  currentResourceKey.current = resourceKey;
  const prefetchedKey = useRef<string | undefined>(undefined);
  const previousResourceContext = useRef(resourceContext);
  useEffect(() => {
    if (previousResourceContext.current === resourceContext) return;
    previousResourceContext.current = resourceContext;
    resourceCache.current = undefined;
    lastResources.current = undefined;
    prefetchedKey.current = undefined;
  }, [resourceContext]);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  const loadResources = useCallback(() => {
    prefetchedKey.current = resourceKey;
    if (resourceCache.current?.key === resourceKey) return resourceCache.current.promise;
    const cache = {
      key: resourceKey,
      promise: window.hearth.chat
        .action(props.threadId, { action: 'resources' })
        .then((result): Extract<ChatActionResult, { action: 'resources' }> =>
          result.action === 'resources' ? result : { action: 'resources', resources: [] },
        ),
    };
    resourceCache.current = cache;
    void cache.promise.then(
      (result) => {
        if (
          !mounted.current ||
          currentResourceKey.current !== resourceKey ||
          resourceCache.current !== cache
        )
          return;
        if (!result.providerResourcesUnavailable) {
          lastResources.current = { context: resourceContext, resources: result.resources };
        }
        // Partial discovery must remain retryable, never a successful empty catalog.
        resourceCache.current = result.providerResourcesUnavailable
          ? undefined
          : { ...cache, resources: result.resources };
      },
      () => {
        if (resourceCache.current === cache) resourceCache.current = undefined;
      },
    );
    return cache.promise;
  }, [resourceKey, resourceContext, props.threadId]);
  const previousSearch = useRef<{ context: string; marker: string } | null>(null);
  const keyHandler = useRef<(event: KeyboardEvent) => boolean>(() => false);
  useEffect(
    () =>
      editor.registerCommand(
        KEY_DOWN_COMMAND,
        (event) => keyHandler.current(event),
        COMMAND_PRIORITY_HIGH,
      ),
    [editor],
  );

  /** Applies only external draft revisions; local edits preserve selection and history. */
  useEffect(() => {
    const signature = JSON.stringify([
      props.value,
      doc?.inlineReferences,
      doc?.contexts,
      doc?.inlineSkills,
    ]);
    if (lastDocument.current === signature) return;
    lastDocument.current = signature;
    inlineIds.current = new Set(
      resolveInlineRanges(props.value, doc).map(({ contextId }) => contextId),
    );
    editor.update(() => restoreComposerDocument(props.value, doc), { tag: 'external-draft' });
    editor.dispatchCommand(CLEAR_HISTORY_COMMAND, undefined);
    setTrigger(null);
  }, [doc?.inlineReferences, doc?.contexts, doc?.inlineSkills, editor, props.value]);

  useEffect(() => {
    editor.setEditable(!props.readOnly);
  }, [editor, props.readOnly]);

  const appendImportedAttachments = (result: ChatAttachmentImportResult) => {
    if (!result.images.length && !result.files.length) return;
    const latest = useAppStore.getState().chatThreads[props.threadId];
    if (!latest) return;
    useAppStore.getState().setChatDraft(props.threadId, latest.draft, {
      ...latest.draftDocument,
      version: 1,
      contexts: latest.draftDocument?.contexts ?? [],
      images: [...(latest.draftDocument?.images ?? []), ...result.images],
      files: [...(latest.draftDocument?.files ?? []), ...result.files],
    });
  };

  /** Imports clipboard assets before updating the current document, preserving concurrent edits. */
  const addImages = async (files: File[]) => {
    if (!files.length || uploading || props.readOnly) return;
    setUploading(true);
    try {
      const current = useAppStore.getState().chatThreads[props.threadId];
      const result = await importChatPastedAttachments(
        props.threadId,
        files,
        Math.max(0, 8 - (current?.draftDocument?.images.length ?? 0)),
        t('chatComposer.imageLimit'),
      );
      appendImportedAttachments(result);
    } catch (reason) {
      toast.error(userErrorMessage(reason, 'userErrors.attachment'));
    } finally {
      setUploading(false);
    }
  };

  /** Uses the native picker so ordinary file bytes and source paths never pass through Renderer. */
  const pickAttachments = async () => {
    if (uploading || props.readOnly) return;
    setUploading(true);
    try {
      const current = useAppStore.getState().chatThreads[props.threadId];
      const result = await window.hearth.chat.pickAttachments(
        props.threadId,
        Math.max(0, 8 - (current?.draftDocument?.images.length ?? 0)),
      );
      appendImportedAttachments(result);
    } catch (reason) {
      toast.error(userErrorMessage(reason, 'userErrors.attachment'));
    } finally {
      setUploading(false);
    }
  };

  /** Imports filesystem-backed drops through the native attachment boundary. */
  const addDroppedAttachments = async (files: File[]) => {
    if (!files.length || uploading || props.readOnly) return;
    setUploading(true);
    try {
      const current = useAppStore.getState().chatThreads[props.threadId];
      const result = await window.hearth.chat.importAttachments(
        props.threadId,
        files,
        Math.max(0, 8 - (current?.draftDocument?.images.length ?? 0)),
      );
      appendImportedAttachments(result);
    } catch (reason) {
      toast.error(userErrorMessage(reason, 'userErrors.attachment'));
    } finally {
      setUploading(false);
    }
  };

  useEffect(() => {
    let cancelled = false;
    if (!trigger) {
      previousSearch.current = null;
      return;
    }

    // Keep the last slash options visible while filtering resources loaded for this menu opening.
    const sameSlashSearch =
      trigger.marker === '/' &&
      previousSearch.current?.context === resourceContext &&
      previousSearch.current.marker === '/';
    if (!sameSlashSearch) {
      setActiveId('');
      setItems([]);
      setSearchStatus('loading');
    }
    previousSearch.current = { context: resourceContext, marker: trigger.marker };
    const cachedResources =
      lastResources.current?.context === resourceContext ? lastResources.current.resources : [];
    const buildSlashItems = (resources: ChatResource[]): ComposerMenuItem[] => {
      const snapshot = useAppStore.getState().chatThreads[props.threadId]?.snapshot;
      const thread = snapshot?.thread;
      const providerState = useAppStore.getState();
      const providerEntries =
        providerState.workspaceProviderEntries[props.workspaceId] ?? providerState.providerEntries;
      const selectedEntry = thread?.providerInstanceId
        ? providerEntries.find((entry) => entry.config.instanceId === thread.providerInstanceId)
        : undefined;
      const selectedModel = selectedEntry?.snapshot?.models.find(
        (model) => model.id === thread?.modelId,
      );
      const supportsPlan =
        snapshot?.capabilities?.plan === true &&
        (selectedEntry?.config.kind !== 'opencode' ||
          resources.some(
            (resource) => resource.kind === 'agent' && resource.name.toLowerCase() === 'plan',
          ));
      const skills = resources
        .filter((resource) => resource.kind === 'skill')
        .filter((resource) => !resource.pluginOwner)
        .map((resource) => ({
          id: resource.invocation,
          label: resource.name,
          description: resource.description,
          kind: 'skill' as const,
          group: 'skills' as const,
          argumentHint: resource.argumentHint,
          badge: resource.scope ? t(`chatComposer.skillScopes.${resource.scope}`) : undefined,
          icon: BookOpen02Icon,
          searchTerms: [resource.invocation, ...(resource.aliases ?? [])],
          skillExecution: {
            kind: resource.execution,
            invocation: resource.invocation,
            aliases: resource.aliases,
          },
        }));
      const allCommands = resources
        .filter((resource) => resource.kind === 'command')
        .map((resource) => ({
          ...resource,
          label: resource.name,
          kind: 'command' as const,
          group: 'commands' as const,
          searchTerms: [...(resource.aliases ?? []), resource.description],
        }));
      // Prefer the Provider's own native "init" command (e.g. OpenCode's built-in AGENTS.md setup)
      // over the hand-written fallback prompt when one is discovered; drop it from the
      // native-commands bucket so it doesn't also show up as a second, duplicate "/init" entry.
      const nativeInit = allCommands.find(
        (command) => command.label.trim().toLowerCase() === 'init',
      );
      const commands = allCommands.filter(
        (command) =>
          command !== nativeInit &&
          !(snapshot?.capabilities?.compact && command.label.trim().toLowerCase() === 'compact'),
      );
      const builtins: ComposerMenuItem[] = [
        {
          id: 'attachment',
          label: t('chatComposer.uploadAttachment'),
          description: t('chatComposer.uploadAttachmentDescription'),
          kind: 'action',
          icon: Attachment01Icon,
          group: 'primary',
        },
        {
          id: 'model',
          label: t('chat.model'),
          description: t('chatComposer.selectModel'),
          kind: 'action',
          icon: CpuIcon,
          group: 'primary',
        },
        {
          id: 'init',
          label: t('chatComposer.init'),
          description: t('chatComposer.initDescription'),
          kind: 'command',
          icon: FileEditIcon,
          group: 'primary',
          nativeCommand: nativeInit?.label,
          argumentHint: nativeInit?.argumentHint,
        },
        ...(supportsPlan
          ? [
              {
                id: 'plan',
                label: t('chat.planMode'),
                description: t('chatComposer.planModeDescription'),
                kind: 'action',
                icon: Task01Icon,
                group: 'primary',
              } satisfies ComposerMenuItem,
            ]
          : []),
        ...(snapshot?.capabilities?.compact &&
        thread?.status !== 'running' &&
        (thread?.messageCount ?? 0) > 0
          ? [
              {
                id: 'compact',
                label: t('chatComposer.compact'),
                description: t('chatComposer.compactDescription'),
                kind: 'action',
                icon: ShrinkIcon,
                group: 'primary',
              } satisfies ComposerMenuItem,
            ]
          : []),
        ...(modelHasFastMode(selectedModel)
          ? [
              {
                id: 'fastMode',
                label: t('chatComposer.fastMode'),
                description: t('chatComposer.fastModeDescription'),
                kind: 'action',
                icon: ZapIcon,
                group: 'primary',
              } satisfies ComposerMenuItem,
            ]
          : []),
        ...(modelHasReasoningEffort(selectedModel)
          ? [
              {
                id: 'reasoning',
                label: t('settings.reasoningEffort'),
                description: t('chatComposer.reasoningEffortDescription'),
                kind: 'action',
                icon: Brain01Icon,
                group: 'primary',
              } satisfies ComposerMenuItem,
            ]
          : []),
        ...(snapshot?.capabilities?.mcp
          ? [
              {
                id: 'mcp',
                label: t('chatComposer.mcp'),
                description: t('chatComposer.mcpDescription'),
                kind: 'action',
                icon: PlugIcon,
                group: 'primary',
              } satisfies ComposerMenuItem,
            ]
          : []),
        {
          id: 'status',
          label: t('chatComposer.status'),
          description: t('chatComposer.statusDescription'),
          kind: 'action',
          icon: ChartHistogramIcon,
          group: 'primary',
        },
      ];
      const plugins: ComposerMenuItem[] = resources
        .filter((resource) => resource.kind === 'skill')
        .filter((resource) => resource.pluginOwner)
        .map((resource) => ({
          id: resource.pluginOwner!.componentId,
          label:
            resource.quickAction === 'simplify'
              ? t('chatComposer.simplify')
              : (resource.displayName ?? resource.name),
          description:
            resource.quickAction === 'simplify'
              ? t('chatComposer.simplifyDescription')
              : resource.description,
          kind: 'skill',
          group: 'plugins',
          icon: PuzzleIcon,
          iconUrl: resource.icon,
          searchTerms: [
            resource.name,
            resource.displayName ?? '',
            resource.invocation,
            ...(resource.aliases ?? []),
            resource.description,
            ...(resource.quickAction ? [resource.quickAction] : []),
          ],
          skillExecution: {
            kind: resource.execution,
            invocation: resource.invocation,
            aliases: resource.aliases,
          },
        }));
      // Keep keyboard traversal in the same order as the rendered groups.
      const results: ComposerMenuItem[] = [...builtins, ...plugins, ...commands, ...skills];
      const query = trigger.query.toLowerCase();
      // The scrollable menu must retain every group even when a Provider has many commands.
      return results.filter(
        (item) =>
          (trigger.start === 0 ||
            item.kind === 'skill' ||
            (trigger.source === 'button' && item.kind === 'action')) &&
          (item.label.toLowerCase().includes(query) ||
            Boolean(item.id?.toLowerCase().includes(query)) ||
            Boolean(item.searchTerms?.some((term) => term.toLowerCase().includes(query)))),
      );
    };
    if (trigger.marker === '/') {
      const localItems = buildSlashItems(cachedResources);
      setItems(localItems);
      setActiveId((current) =>
        sameSlashSearch && localItems.some((item) => composerMenuItemId(item) === current)
          ? current
          : localItems[0]
            ? composerMenuItemId(localItems[0])
            : '',
      );
      setSearchStatus(
        resourceCache.current?.key === resourceKey && resourceCache.current.resources
          ? 'ready'
          : 'loading',
      );
    }
    const load = async (): Promise<{ items: ComposerMenuItem[]; status: 'ready' | 'error' }> => {
      if (trigger.marker === '@') {
        const result = await window.hearth.chat.action(props.threadId, {
          action: 'files.search',
          query: trigger.query,
        });
        const entries: ComposerMenuItem[] =
          result.action === 'files.search'
            ? (result.entries ?? result.paths.map((path) => ({ path, kind: 'file' as const }))).map(
                ({ path, kind }) => ({
                  label: path,
                  description: path.includes('/') ? path.slice(0, path.lastIndexOf('/')) : '',
                  kind: 'file' as const,
                  pathKind: kind,
                }),
              )
            : [];
        return { items: entries, status: 'ready' };
      }
      const result = await loadResources();
      return {
        items: buildSlashItems(
          result.providerResourcesUnavailable && cachedResources.length
            ? cachedResources
            : result.resources,
        ),
        status: result.providerResourcesUnavailable ? ('error' as const) : ('ready' as const),
      };
    };
    const timer = setTimeout(
      () => {
        void load()
          .then((result) => {
            if (!cancelled) {
              setItems(result.items);
              setActiveId((current) =>
                result.items.some((item) => composerMenuItemId(item) === current)
                  ? current
                  : result.items[0]
                    ? composerMenuItemId(result.items[0])
                    : '',
              );
              setSearchStatus(result.status);
            }
          })
          .catch(() => {
            if (!cancelled) {
              const localItems = trigger.marker === '/' ? buildSlashItems(cachedResources) : [];
              setItems(localItems);
              setActiveId((current) =>
                localItems.some((item) => composerMenuItemId(item) === current)
                  ? current
                  : localItems[0]
                    ? composerMenuItemId(localItems[0])
                    : '',
              );
              setSearchStatus('error');
            }
          });
      },
      trigger.marker === '@' ? 150 : 0,
    );
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [
    props.threadId,
    props.workspaceId,
    resourceKey,
    resourceContext,
    loadResources,
    trigger?.marker,
    trigger?.query,
    state?.snapshot?.thread.providerInstanceId,
    state?.snapshot?.thread.modelId,
    state?.snapshot?.capabilities?.plan,
    t,
  ]);

  /** Toggles the selected model's fast-mode service tier directly, mirroring the Zap toggle inside
   * ProviderModelEffortPicker — `/fastMode` should flip it without opening that popover. */
  const toggleFastMode = () => {
    const thread = useAppStore.getState().chatThreads[props.threadId]?.snapshot?.thread;
    if (!thread?.providerInstanceId || !thread.modelId) return;
    const providerState = useAppStore.getState();
    const selectedEntry = (
      providerState.workspaceProviderEntries[props.workspaceId] ?? providerState.providerEntries
    ).find((entry) => entry.config.instanceId === thread.providerInstanceId);
    const selectedModel = selectedEntry?.snapshot?.models.find(
      (model) => model.id === thread.modelId,
    );
    if (!selectedModel) return;
    const current: ModelSelection = {
      instanceId: thread.providerInstanceId,
      model: thread.modelId,
      ...(Object.keys(thread.modelOptions).length > 0 ? { options: thread.modelOptions } : {}),
    };
    void useAppStore.getState().configureChatThread(props.threadId, {
      field: 'fastMode',
      selection: toggleFastModeSelection(current, selectedModel),
    });
  };

  /** Replaces the active trigger range without disturbing text after the cursor. */
  const selectItem = (item: (typeof items)[number], resolvedInit = false) => {
    if (!trigger) return;
    if (
      item.id === 'init' &&
      !resolvedInit &&
      !(resourceCache.current?.key === resourceKey && resourceCache.current.resources)
    ) {
      const originalState = editor.getEditorState();
      dismissedTrigger.current = JSON.stringify(trigger);
      setTrigger(null);
      // Wait outside the Lexical transaction; never replace edits made during discovery.
      void loadResources()
        .catch(() => null)
        .then((result) => {
          if (
            !mounted.current ||
            currentResourceKey.current !== resourceKey ||
            editor.getEditorState() !== originalState ||
            !editor
              .getRootElement()
              ?.contains(editor.getRootElement()?.ownerDocument.activeElement ?? null)
          )
            return;
          const nativeInit = result?.resources.find(
            (resource) =>
              resource.kind === 'command' && resource.name.trim().toLowerCase() === 'init',
          );
          selectItem({ ...item, nativeCommand: nativeInit?.name }, true);
        });
      return;
    }
    commitComposerSelection(
      editor,
      () => {
        const currentSelection = $getSelection();
        if (!$isRangeSelection(currentSelection) || !currentSelection.isCollapsed()) return false;
        const openedFromButton = trigger.source === 'button';
        const current = openedFromButton
          ? null
          : detectComposerTrigger(
              $getRoot().getTextContent(),
              composerPointOffset(currentSelection.anchor),
              readComposerReferences().ranges,
            );
        if (
          !openedFromButton &&
          (!current || current.start !== trigger.start || current.query !== trigger.query)
        )
          return false;
        const selection = openedFromButton
          ? currentSelection
          : selectComposerRange(current!.start, current!.end);
        if (item.kind === 'action') {
          selection.insertText('');
          if (item.id === 'model' || item.id === 'reasoning')
            wrapperRef.current
              ?.querySelector<HTMLButtonElement>('[data-provider-model-trigger]')
              ?.click();
          else if (item.id === 'fastMode') toggleFastMode();
          else if (item.id === 'plan') {
            const thread = useAppStore.getState().chatThreads[props.threadId]?.snapshot?.thread;
            void useAppStore.getState().configureChatThread(props.threadId, {
              field: 'interactionMode',
              value: thread?.interactionMode === 'plan' ? 'default' : 'plan',
            });
          } else if (item.id === 'mcp') setMcpStatusOpen(true);
          else if (item.id === 'compact')
            void useAppStore.getState().compactChatThread(props.threadId);
          else if (item.id === 'status') setStatusOpen(true);
        } else if (item.kind === 'command') {
          // 'init' dispatches the Provider's own discovered command when the item carries one (e.g.
          // OpenCode), otherwise falls back to inserting the hand-written prompt as plain text.
          if (item.id === 'init' && !item.nativeCommand) {
            selection.insertText(AGENTS_INIT_PROMPT);
          } else {
            const nativeCommandName = item.nativeCommand ?? item.label;
            selection.insertText(`/${nativeCommandName} `);
            const current = useAppStore.getState().chatThreads[props.threadId];
            useAppStore.getState().setChatDraft(props.threadId, $getRoot().getTextContent(), {
              ...current?.draftDocument,
              version: 1,
              images: current?.draftDocument?.images ?? [],
              contexts: current?.draftDocument?.contexts ?? [],
              nativeCommand: nativeCommandName,
            });
          }
        } else if (item.kind === 'skill') {
          const insertion = composerSkillInsertion(
            item.skillExecution ?? { kind: 'file', invocation: item.label },
          );
          pendingNativeCommand.current = insertion.nativeCommand ?? null;
          selection.insertNodes([new ChatSkillNode(insertion.text.trim()), $createTextNode(' ')]);
        } else {
          const text =
            item.kind === 'file'
              ? `${item.pathKind === 'directory' ? 'Directory' : 'File'}: ${item.label}`
              : item.label;
          const context: ChatContext = {
            id: crypto.randomUUID(),
            kind: item.kind,
            label: item.label,
            text,
            ...(item.pathKind ? { pathKind: item.pathKind } : {}),
          };
          inlineIds.current.add(context.id);
          selection.insertNodes([new ChatMentionNode(context), $createTextNode(' ')]);
        }
        return true;
      },
      () => {
        if (item.kind === 'action' && item.id === 'attachment') void pickAttachments();
      },
    );
    setTrigger(null);
    editor.focus();
  };

  const hasContent = hasChatDraftContent(props.value, doc);
  const showStop = Boolean(props.loading && (!props.allowQueue || !hasContent));
  const canSend = !props.submitDisabled && !props.readOnly && !uploading && hasContent;
  // Consume completion and send keys before Lexical inserts a paragraph or changes the active trigger.
  useShortcutHandler('chat.focus', (context) => {
    const root = editor.getRootElement();
    const owner = root?.closest<HTMLElement>('[data-chat-thread]')?.dataset.chatThread;
    const tab = useAppStore
      .getState()
      .workspaceSessions[props.workspaceId]?.tabs.find((tab) => tab.id === context.tabId);
    if (tab?.kind !== 'chat' || tab.status !== 'ready' || tab.threadId !== owner) return false;
    editor.focus();
    return true;
  });
  const modeShortcutPending = useRef(false);
  useShortcutHandler('chat.mode', (context) => {
    if (!editor.getRootElement()?.contains(context.target) || trigger) return false;
    const state = useAppStore.getState();
    const snapshot = state.chatThreads[props.threadId]?.snapshot;
    if (
      snapshot?.capabilities?.plan !== true ||
      props.readOnly ||
      modeShortcutPending.current ||
      state.chatThreads[props.threadId]?.configurationPendingFields?.includes('interactionMode')
    )
      return false;
    const selected = (
      state.workspaceProviderEntries[props.workspaceId] ?? state.providerEntries
    ).find((entry) => entry.config.instanceId === snapshot.thread.providerInstanceId);
    modeShortcutPending.current = true;
    void (async () => {
      try {
        if (selected?.config.kind === 'opencode') {
          const result = await window.hearth.chat.action(props.threadId, { action: 'resources' });
          if (
            result.action !== 'resources' ||
            !result.resources.some(
              (resource) => resource.kind === 'agent' && resource.name.toLowerCase() === 'plan',
            )
          )
            return;
        }
        const current = useAppStore.getState().chatThreads[props.threadId]?.snapshot;
        if (!current || current.thread.providerInstanceId !== snapshot.thread.providerInstanceId)
          return;
        await useAppStore.getState().configureChatThread(props.threadId, {
          field: 'interactionMode',
          value: current.thread.interactionMode === 'plan' ? 'default' : 'plan',
        });
      } catch (error) {
        toast.error(userErrorMessage(error, 'userErrors.chat'));
      } finally {
        modeShortcutPending.current = false;
      }
    })();
    return true;
  });
  useShortcutHandler('chat.stop', (context) => {
    const tab = useAppStore
      .getState()
      .workspaceSessions[props.workspaceId]?.tabs.find((tab) => tab.id === context.tabId);
    if (
      tab?.kind !== 'chat' ||
      tab.status !== 'ready' ||
      tab.threadId !== props.threadId ||
      trigger ||
      !props.loading ||
      (context.editable && !editor.getRootElement()?.contains(context.target))
    )
      return false;
    props.onStop();
    return true;
  });
  keyHandler.current = (event) => {
    if (event.isComposing || editor.isComposing()) return false;
    const menuKey = isComposerMenuKey(event);
    if (trigger?.source === 'button' && !menuKey) setTrigger(null);
    // A completed empty search has no selection to confirm; use ordinary submission below.
    const emptySearchEnter = event.key === 'Enter' && searchStatus === 'ready' && !items.length;
    if (trigger && menuKey && !emptySearchEnter) {
      event.preventDefault();
      // Retry is a focusable control outside the command rows, reached with Tab on failure.
      if (event.key === 'Tab' && searchStatus === 'error') {
        const retry = menuRef.current?.querySelector<HTMLButtonElement>('[data-composer-retry]');
        if (retry) {
          retry.focus();
          return true;
        }
      }
      if (event.key === 'Escape') {
        dismissedTrigger.current = JSON.stringify(trigger);
        setTrigger(null);
      } else if (items.length && (event.key === 'ArrowDown' || event.key === 'ArrowUp'))
        setActiveId((id) => {
          const index = items.findIndex((item) => composerMenuItemId(item) === id);
          return composerMenuItemId(
            items[
              (Math.max(0, index) + (event.key === 'ArrowDown' ? 1 : -1) + items.length) %
                items.length
            ]!,
          );
        });
      else if (event.key === 'Enter' || event.key === 'Tab') {
        const item = items.find((candidate) => composerMenuItemId(candidate) === activeId);
        if (item) selectItem(item);
      }
      return true;
    }
    if (event.key === 'ArrowUp' && !props.readOnly) {
      const current = useAppStore.getState().chatThreads[props.threadId];
      if (current?.mutation !== 'move' && current?.mutation !== 'send') {
        const messages = current?.snapshot?.messages ?? [];
        if (
          recallComposerMessage(
            event,
            current?.optimisticMessage ? [...messages, current.optimisticMessage] : messages,
          )
        ) {
          pendingNativeCommand.current = null;
          return true;
        }
      }
    }
    if (
      ['ArrowLeft', 'ArrowRight', 'Backspace', 'Delete'].includes(event.key) &&
      !event.shiftKey &&
      !event.metaKey &&
      !event.ctrlKey &&
      !event.altKey
    ) {
      // Command handlers already run inside an editor update; a nested no-op update dirties native selection.
      const selection = $getSelection();
      if ($isRangeSelection(selection) && selection.isCollapsed()) {
        const offset = composerPointOffset(selection.anchor);
        const backward = event.key === 'ArrowLeft' || event.key === 'Backspace';
        const target = composerLeaves().find(
          ({ node, start, end }) =>
            node instanceof ChatMentionNode && (backward ? end === offset : start === offset),
        );
        if (target) {
          if (event.key === 'Backspace' || event.key === 'Delete') target.node.remove();
          selectComposerRange(
            backward ? target.start : event.key === 'Delete' ? target.start : target.end,
          );
          event.preventDefault();
          return true;
        }
      }
    }
    if (event.key === 'Enter' && !event.shiftKey) {
      event.preventDefault();
      if (canSend && (!props.loading || props.allowQueue)) props.onSubmit();
      return true;
    }
    return false;
  };
  return (
    <div
      ref={wrapperRef}
      className={cn('relative rounded-2xl border border-border bg-card', props.className)}
      onBlur={(event) => {
        // The attached menu is portaled outside this element but shares its focus boundary.
        if (
          !event.currentTarget.contains(event.relatedTarget) &&
          !menuRef.current?.contains(event.relatedTarget)
        )
          setTrigger(null);
      }}
      onDragOver={(event) => {
        if (event.dataTransfer.types.includes('Files')) event.preventDefault();
      }}
      onDrop={(event) => {
        if (event.dataTransfer.files.length) {
          event.preventDefault();
          void addDroppedAttachments(Array.from(event.dataTransfer.files));
        }
      }}
      onPaste={(event) => {
        const files = Array.from(event.clipboardData.files);
        if (files.length) {
          event.preventDefault();
          void addImages(files);
        }
      }}
    >
      <ChatComposerAttachments
        threadId={props.threadId}
        document={doc}
        inlineContextIds={inlineIds.current}
        readOnly={props.readOnly}
        className="px-3 pt-3"
        onUpdate={(update) => {
          const current = useAppStore.getState().chatThreads[props.threadId];
          if (current?.draftDocument)
            useAppStore
              .getState()
              .setChatDraft(props.threadId, current.draft, update(current.draftDocument));
        }}
      />
      <div className="relative px-3 pt-3">
        <RichTextPlugin
          contentEditable={
            <ContentEditable
              onFocus={() => {
                if (prefetchedKey.current === resourceKey) return;
                prefetchedKey.current = resourceKey;
                void loadResources().catch(() => {});
              }}
              role="combobox"
              // Keep native focus when submission temporarily makes the editor read-only.
              tabIndex={0}
              aria-autocomplete="list"
              aria-expanded={Boolean(trigger)}
              aria-label={props['aria-label']}
              className="app-scrollbar min-w-0 max-w-full max-h-64 overflow-x-hidden overflow-y-auto whitespace-break-spaces! [overflow-wrap:anywhere] text-[length:var(--ui-font-size)] outline-none"
              style={{ minHeight: `${props.minRows ?? 3}lh` }}
            />
          }
          placeholder={
            <span className="pointer-events-none absolute left-3 top-3 select-none text-muted-foreground">
              {props.placeholder}
            </span>
          }
          ErrorBoundary={LexicalErrorBoundary}
        />
        <HistoryPlugin />
        <ComposerClipboardPlugin />
        <OnChangePlugin
          ignoreSelectionChange={false}
          onChange={(editorState, _editor, tags) => {
            if (tags.has('external-draft')) return;
            editorState.read(() => {
              const text = $getRoot().getTextContent();
              const current = useAppStore.getState().chatThreads[props.threadId];
              const { contexts: mentions, ranges, skills } = readComposerReferences();
              const nativeCommand =
                pendingNativeCommand.current === undefined
                  ? current?.draftDocument?.nativeCommand
                  : (pendingNativeCommand.current ?? undefined);
              pendingNativeCommand.current = undefined;
              const contexts = [
                ...(current?.draftDocument?.contexts.filter(
                  (context) => !inlineIds.current.has(context.id),
                ) ?? []),
                ...mentions,
              ];
              inlineIds.current = new Set(mentions.map(({ id }) => id));
              const document = {
                ...current?.draftDocument,
                version: 1 as const,
                images: current?.draftDocument?.images ?? [],
                contexts: [...new Map(contexts.map((context) => [context.id, context])).values()],
                inlineReferences: { version: 1 as const, ranges },
                inlineSkills: skills,
                nativeCommand,
              };
              lastDocument.current = JSON.stringify([
                text,
                document.inlineReferences,
                document.contexts,
                document.inlineSkills,
              ]);
              if (
                text !== current?.draft ||
                JSON.stringify(document) !== JSON.stringify(current?.draftDocument)
              )
                useAppStore.getState().setChatDraft(props.threadId, text, document);
              const selection = $getSelection();
              const next =
                $isRangeSelection(selection) && selection.isCollapsed()
                  ? detectComposerTrigger(text, composerPointOffset(selection.anchor), ranges)
                  : null;
              const signature = JSON.stringify(next);
              if (dismissedTrigger.current !== signature) dismissedTrigger.current = null;
              setTrigger((previous) =>
                reconcileComposerTrigger(previous, next, dismissedTrigger.current),
              );
              if ($isRangeSelection(selection)) {
                const first = composerPointOffset(selection.anchor),
                  last = composerPointOffset(selection.focus);
                for (const element of wrapperRef.current?.querySelectorAll<HTMLElement>(
                  '[data-chat-reference]',
                ) ?? []) {
                  const selected = ranges.some(
                    (range) =>
                      range.contextId === element.dataset.chatReference &&
                      range.start < Math.max(first, last) &&
                      range.end > Math.min(first, last),
                  );
                  element.toggleAttribute('data-selected', selected);
                }
              }
            });
          }}
        />
      </div>
      {trigger ? (
        <ComposerMenu
          anchor={wrapperRef}
          menuRef={menuRef}
          items={items}
          activeId={activeId}
          status={searchStatus}
          searching={trigger.marker === '@' || Boolean(trigger.query.trim())}
          errorMessage={
            trigger.marker === '/' ? t('chatComposer.providerResourcesFailed') : undefined
          }
          onRetry={() => {
            // The retry control unmounts while loading; restore focus before removing it.
            editor.focus();
            resourceCache.current = undefined;
            setResourceRevision((value) => value + 1);
          }}
          onDismiss={() => {
            dismissedTrigger.current = JSON.stringify(trigger);
            setTrigger(null);
            editor.focus();
          }}
          onActive={setActiveId}
          onSelect={selectItem}
        />
      ) : null}
      <div className="flex items-center gap-1 p-2">
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label={t('chatComposer.openActions')}
          aria-expanded={trigger?.source === 'button'}
          aria-haspopup="listbox"
          disabled={props.readOnly}
          onClick={() => {
            if (trigger?.source === 'button') {
              // Refocusing emits an OnChange; suppress the text trigger that was present before
              // opening so the button remains a true toggle when the draft ends in `/`, `@`, or `$`.
              dismissedTrigger.current = JSON.stringify(triggerBehindButtonMenu.current);
              triggerBehindButtonMenu.current = null;
              setTrigger(null);
              editor.focus();
            } else {
              triggerBehindButtonMenu.current = trigger;
              dismissedTrigger.current = null;
              // Focusing can refresh the text-derived trigger, so open the button menu afterward.
              editor.focus();
              setTrigger({ marker: '/', query: '', start: 0, end: 0, source: 'button' });
            }
          }}
        >
          <HugeiconsIcon icon={Add01Icon} />
        </Button>
        {props.leadingAction}
        {props.trailingAction}
        <MotionButton
          type="button"
          size="icon"
          className=" size-8 shrink-0 rounded-full"
          disabled={showStop ? false : !canSend}
          aria-label={showStop ? props.stopLabel : props.submitLabel}
          onClick={() => {
            if (showStop) props.onStop();
            else props.onSubmit();
            editor.focus();
          }}
        >
          {/* Keep the action swap within its fixed slot and honor reduced motion. */}
          <AnimatePresence initial={false} mode="popLayout">
            <motion.span
              key={showStop ? 'stop' : 'send'}
              initial={reduceMotion ? { opacity: 1 } : { opacity: 0, y: 3, scale: 0.8 }}
              animate={{ opacity: 1, y: 0, scale: 1 }}
              exit={reduceMotion ? { opacity: 0 } : { opacity: 0, y: -3, scale: 0.8 }}
              transition={reduceMotion ? { duration: 0 } : SPRING_SWAP}
              className="grid place-items-center"
            >
              {showStop ? <ComposerStopIcon /> : <ComposerSendIcon />}
            </motion.span>
          </AnimatePresence>
        </MotionButton>
      </div>
      <McpStatusPopover
        threadId={props.threadId}
        open={mcpStatusOpen}
        onOpenChange={setMcpStatusOpen}
      />
      <ChatStatusPopover
        threadId={props.threadId}
        usage={state?.snapshot?.thread.usage}
        open={statusOpen}
        onOpenChange={setStatusOpen}
      />
    </div>
  );
}

/** Reads owned image bytes on demand and exposes a full-size preview without external requests. */
export function ChatImagePreview({
  threadId,
  image,
  variant = 'composer',
}: {
  threadId: ThreadId;
  image: ChatImage;
  variant?: 'composer' | 'message' | 'user-message';
}) {
  const [url, setUrl] = useState('');
  const [expanded, setExpanded] = useState(false);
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
  }, [image.id, threadId]);
  const compact = variant === 'composer';
  const userMessage = variant === 'user-message';
  const previewFrameSize = compact
    ? 'h-16 max-w-28'
    : userMessage
      ? 'size-12'
      : 'max-h-48 max-w-80';
  const previewContentSize = compact ? 'max-h-16 max-w-28' : 'max-h-48 max-w-80';
  return (
    <>
      <button
        type="button"
        data-chat-image-preview={variant}
        onClick={() => setExpanded(true)}
        disabled={!url}
        title={image.name}
        className={cn(
          'inline-flex shrink-0 items-center justify-center overflow-hidden rounded-lg border bg-well',
          previewFrameSize,
        )}
      >
        {url ? (
          <img
            src={url}
            alt={image.name}
            className={cn(
              'block',
              userMessage
                ? 'size-full object-cover'
                : ['h-auto w-auto object-contain', previewContentSize],
            )}
          />
        ) : (
          <span
            className={cn(
              'truncate px-3 py-2 text-xs text-muted-foreground',
              userMessage ? 'w-full px-1' : compact ? 'max-w-28' : 'max-w-80',
            )}
          >
            {image.name}
          </span>
        )}
      </button>
      <ChatImageLightbox
        open={expanded}
        onOpenChange={setExpanded}
        source={url}
        name={image.name}
      />
    </>
  );
}

/** Shared attachment presentation updates only the document owned by its caller. */
export function ChatComposerAttachments({
  threadId,
  document: doc,
  inlineContextIds = new Set<string>(),
  readOnly = false,
  className,
  onUpdate,
}: {
  threadId: ThreadId;
  document?: ChatDraftDocument;
  inlineContextIds?: ReadonlySet<string>;
  readOnly?: boolean;
  className?: string;
  onUpdate?: (update: (current: ChatDraftDocument) => ChatDraftDocument) => void;
}) {
  const { t } = useTranslation();
  const browserAnnotations = doc?.contexts.filter((context) => context.browserAnnotation) ?? [];
  const browserAnnotationImageIds = new Set(
    browserAnnotations.map((context) => context.browserAnnotation?.imageId),
  );
  return (
    <>
      {doc?.images.length ||
      doc?.files?.length ||
      doc?.contexts.some((context) => !inlineContextIds.has(context.id)) ? (
        <div
          data-slot="chat-composer-attachments"
          className={cn(
            'app-scrollbar flex max-w-full flex-nowrap gap-2 overflow-x-auto',
            className,
          )}
        >
          {doc?.images
            .filter((image) => !browserAnnotationImageIds.has(image.id))
            .map((image) => (
              <div key={image.id} className="group/image relative shrink-0">
                <ChatImagePreview threadId={threadId} image={image} variant="composer" />
                <Button
                  type="button"
                  size="icon-xs"
                  variant="secondary"
                  className="absolute right-1 top-1 rounded-full opacity-0 transition-opacity motion-reduce:transition-none group-hover/image:opacity-100 group-focus-within/image:opacity-100"
                  aria-label={t('chatComposer.remove')}
                  disabled={readOnly}
                  onClick={() =>
                    onUpdate?.((current) => ({
                      ...current,
                      images: current.images.filter(({ id }) => id !== image.id),
                    }))
                  }
                >
                  <HugeiconsIcon icon={Cancel01Icon} />
                </Button>
              </div>
            ))}
          {doc && browserAnnotations.length ? (
            <BrowserAnnotationAttachments
              threadId={threadId}
              contexts={browserAnnotations}
              images={doc.images}
              onEdit={
                readOnly
                  ? undefined
                  : (contextId, comment) =>
                      onUpdate?.((current) => ({
                        ...current,
                        contexts: current.contexts.map((context) =>
                          context.id === contextId
                            ? editBrowserAnnotationChatContext(context, comment)
                            : context,
                        ),
                      }))
              }
              onRemove={
                readOnly
                  ? undefined
                  : (contextId) =>
                      onUpdate?.((current) => {
                        const imageId = current.contexts.find(({ id }) => id === contextId)
                          ?.browserAnnotation?.imageId;
                        return {
                          ...current,
                          contexts: current.contexts.filter(({ id }) => id !== contextId),
                          images: current.images.filter(({ id }) => id !== imageId),
                        };
                      })
              }
              onRemoveAll={
                readOnly
                  ? undefined
                  : () =>
                      onUpdate?.((current) => {
                        const imageIds = new Set(
                          current.contexts
                            .filter((context) => context.browserAnnotation)
                            .map((context) => context.browserAnnotation?.imageId),
                        );
                        return {
                          ...current,
                          contexts: current.contexts.filter(
                            (context) => !context.browserAnnotation,
                          ),
                          images: current.images.filter(({ id }) => !imageIds.has(id)),
                        };
                      })
              }
            />
          ) : null}
          {doc?.files?.map((file) => (
            <div
              key={file.id}
              className="group/file relative flex h-16 w-64 max-w-[calc(100vw-4rem)] shrink-0 items-center gap-2 overflow-hidden rounded-lg border border-edge bg-well px-3 pr-10 text-xs"
              title={file.name}
            >
              <FileTypeIcon path={file.name} className="size-5 shrink-0" />
              <span className="flex min-w-0 flex-1 flex-col gap-1">
                <span className="truncate">{file.name}</span>
                <span className="leading-none text-muted-foreground">
                  {chatFileTypeLabel(file)}
                </span>
              </span>
              <Button
                type="button"
                size="icon-xs"
                variant="secondary"
                className="absolute right-1 top-1 rounded-full opacity-0 transition-opacity motion-reduce:transition-none group-hover/file:opacity-100 group-focus-within/file:opacity-100"
                aria-label={t('chatComposer.remove')}
                disabled={readOnly}
                onClick={() =>
                  onUpdate?.((current) => ({
                    ...current,
                    files: current.files?.filter(({ id }) => id !== file.id),
                  }))
                }
              >
                <HugeiconsIcon icon={Cancel01Icon} />
              </Button>
            </div>
          ))}
          {doc?.contexts
            .filter((context) => !context.browserAnnotation && !inlineContextIds.has(context.id))
            .map((context) => (
              <span
                key={context.id}
                className="flex h-7 max-w-72 shrink-0 items-center gap-1 rounded-full border border-edge bg-sunken pl-2.5 pr-1 text-xs"
              >
                <span className="truncate">{context.label}</span>
                <Button
                  type="button"
                  size="icon-xs"
                  variant="ghost"
                  className="rounded-full"
                  aria-label={t('chatComposer.remove')}
                  disabled={readOnly}
                  onClick={() =>
                    onUpdate?.((current) => ({
                      ...current,
                      contexts: current.contexts.filter(({ id }) => id !== context.id),
                    }))
                  }
                >
                  <HugeiconsIcon icon={Cancel01Icon} />
                </Button>
              </span>
            ))}
        </div>
      ) : null}
    </>
  );
}
