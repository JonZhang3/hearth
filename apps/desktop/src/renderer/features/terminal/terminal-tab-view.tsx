import { useHostVisibility } from '@hearth/ui/hooks/use-host-visibility';
import { useHostEnvironment } from '@hearth/ui/lib/host-environment';
import { TerminalErrorNotice, type TerminalErrorOperation } from './terminal-error-notice';
import { terminalTrace } from './terminal-diagnostics';
import { userErrorMessage } from '../../user-error-message';
import { resolveAppearance } from '../../theme/color-theme-state';
import { fontFamilyStack } from '../../theme/typography-state';
import { shortcutRecording } from '../shortcuts/shortcut-preferences';
import { useShortcutHandler } from '../shortcuts/shortcut-dispatch';
import { requestChatContext } from '../chat/chat-context-target';
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { FitAddon } from '@xterm/addon-fit';
import { SearchAddon } from '@xterm/addon-search';
import { WebLinksAddon } from '@xterm/addon-web-links';
import { WebglAddon } from '@xterm/addon-webgl';
import { Terminal, type ITheme } from '@xterm/xterm';
import { TerminalKeyboardMode } from '@hearth/core';
import type {
  TerminalDataEvent,
  TerminalExit,
  TerminalPaneConfig,
  TerminalResolveLinkTargetParams,
  TerminalSessionId,
  TerminalTab,
  TerminalLinkClassification,
  WorkspaceId,
} from '@hearth/contracts';
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuGroup,
  ContextMenuItem,
  ContextMenuSeparator,
  ContextMenuTrigger,
} from '@hearth/ui/components/context-menu';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@hearth/ui/components/dialog';
import { Field, FieldGroup, FieldLabel } from '@hearth/ui/components/field';
import { Input } from '@hearth/ui/components/input';
import { Button } from '@hearth/ui/components/button';
import { toast } from '@hearth/ui/components/sonner';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  AppWindowIcon,
  Attachment01Icon,
  BrowserIcon,
  Cancel01Icon,
  Copy01Icon,
  EraserIcon,
  File01Icon,
  FolderOpenIcon,
  LinkSquare01Icon,
  PencilEdit01Icon,
  Search01Icon,
  TextSelectionIcon,
} from '@hugeicons/core-free-icons';
import { notifySyncTerminalFit, onSyncTerminalFit } from '../../terminal-fit-events';
import { useAppStore } from '../../store/app-store';
import { terminalViewKey } from '../resources/terminated-terminal-tabs';
import { useTheme } from '../../theme/theme-provider';
import { SCROLLBAR_TRACK_SIZE } from '../../theme/scrollbar-state';
import { createScrollbarActivity } from '../../theme/scrollbar-activity';
import { useTranslation } from 'react-i18next';
import { ShortcutKbd } from '../shortcuts/shortcut-kbd';
import { ContentFindBar } from '../shortcuts/content-find-bar';
import { matchesPointerShortcut } from '../shortcuts/shortcut-registry';
import { createStableTerminalFitScheduler } from './terminal-fit-scheduler';
import { terminalExitMarker } from './terminal-exit-marker';
import { TerminalInputQueue } from './terminal-input';
import {
  attachTerminalClipboard,
  preserveTerminalSelectionOnRightClick,
  TERMINAL_APPLICATION_COPY,
} from './terminal-clipboard';
import { TerminalOutputScheduler } from './terminal-output-scheduler';
import {
  createTerminalGeometryStability,
  decideInitialTerminalMeasurement,
  INITIAL_TERMINAL_GEOMETRY_SETTLE_MS,
  isMeasurableTerminalGeometry,
  isUsableTerminalDimensions,
  MAX_INITIAL_TERMINAL_MEASURE_RETRY_FRAMES,
  sampleTerminalGeometry,
  settledTerminalDimensions,
  type TerminalDimensions,
} from './terminal-layout';
import { hasTerminalScrollbarOverflow, resolveTerminalScrollLine } from './terminal-scroll';
import { isTerminalPasteShortcut, resolveTerminalShortcutAction } from './terminal-shortcuts';
import { createTerminalTabTitle } from './terminal-tab-title';
import { parseTerminalCwd } from './terminal-cwd';
import {
  shouldAttachTerminalWebgl,
  presentTerminalSurface,
  watchTerminalContextLoss,
  unsupportedTerminalCapabilityResponse,
} from './terminal-compatibility';
import {
  createTerminalFileLinkProvider,
  isPrimaryTerminalLinkActivation,
  type TerminalFileLink,
} from './terminal-file-links';
import { openTerminalWorkspaceTarget } from './terminal-workspace-link';
import {
  hasTerminalSequenceGap,
  TerminalOutputLifecycle,
  terminalEventsAfterSequence,
  waitForTerminalWritesParsed,
} from './terminal-output-lifecycle';
import {
  defaultTerminalThemeId,
  getBuiltinTerminalTheme,
  terminalPaneExecutionKey,
  terminalRgbaToHex,
  terminalThemeWithBackground,
  TERMINAL_FONT_FAMILY,
} from './terminal-theme';
import '@xterm/xterm/css/xterm.css';

// Cold parking may dispose a Terminal; ordinary window moves keep the live instance and buffer.
const terminalViewportState: Record<string, { followOutput: boolean; distanceFromBottom: number }> =
  {};

interface TerminalTabViewProps {
  workspaceId: WorkspaceId;
  tab: TerminalTab;
  onDefaultTitleResolved: (tabId: string, title: string) => void;
  onTitleChange: (tabId: string, title: string) => Promise<void>;
  onParkReadyChange: (ready: boolean) => void;
  active: boolean;
  shortcutActive?: boolean;
}

type AvailablePathTarget = Exclude<TerminalLinkClassification, { status: 'unavailable' }>;
type TerminalLinkAction =
  | { kind: 'url'; url: string }
  | {
      kind: 'path';
      value: AvailablePathTarget;
      params: TerminalResolveLinkTargetParams;
      link: TerminalFileLink;
    };
type TerminalMenuMode = { kind: 'terminal' } | { kind: 'link'; target: TerminalLinkAction };

/** Converts a resolved application color to the restricted syntax accepted by xterm WebGL. */
function terminalCompatibleColor(context: CanvasRenderingContext2D | null, value: string): string {
  if (!context || !value || (typeof CSS !== 'undefined' && !CSS.supports('color', value)))
    return '';
  try {
    context.clearRect(0, 0, 1, 1);
    context.globalCompositeOperation = 'copy';
    context.fillStyle = value;
    context.fillRect(0, 0, 1, 1);
    const [red, green, blue, alpha] = context.getImageData(0, 0, 1, 1).data;
    return terminalRgbaToHex(red, green, blue, alpha);
  } catch {
    return '';
  }
}

/** Keeps selection aligned with the App primary color while normalizing CSS Color 4 values for xterm. */
function terminalSelectionColors(host: HTMLElement): { active: string; inactive: string } {
  const ownerDocument = host.ownerDocument;
  const probe = ownerDocument.createElement('span');
  const canvas = ownerDocument.createElement('canvas');
  canvas.width = 1;
  canvas.height = 1;
  const context = canvas.getContext('2d', { willReadFrequently: true });
  probe.style.position = 'fixed';
  probe.style.visibility = 'hidden';
  probe.style.pointerEvents = 'none';
  host.appendChild(probe);
  try {
    probe.style.backgroundColor = 'var(--selection)';
    const active = terminalCompatibleColor(
      context,
      ownerDocument.defaultView?.getComputedStyle(probe).backgroundColor ?? '',
    );
    probe.style.backgroundColor = 'var(--selection-inactive)';
    const inactive = terminalCompatibleColor(
      context,
      ownerDocument.defaultView?.getComputedStyle(probe).backgroundColor ?? '',
    );
    return { active, inactive };
  } finally {
    probe.remove();
  }
}

/** Applies App surface tokens while preserving the Terminal-specific foreground and ANSI palette. */
function terminalThemeWithApplicationColors(host: HTMLElement, theme: ITheme): ITheme {
  const backgroundTheme = terminalThemeWithBackground(
    theme,
    host.ownerDocument.defaultView?.getComputedStyle(host).getPropertyValue('--background') ?? '',
  );
  const selection = terminalSelectionColors(host);
  return {
    ...backgroundTheme,
    selectionBackground: selection.active || theme.selectionBackground,
    selectionInactiveBackground: selection.inactive || theme.selectionInactiveBackground,
  };
}

/** Renders the single persisted pane and attaches it to its disposable Runtime session. */
export function TerminalTabView({
  workspaceId,
  tab,
  onDefaultTitleResolved,
  onTitleChange,
  onParkReadyChange,
  active,
  shortcutActive = active,
}: TerminalTabViewProps) {
  const hostVisible = useHostVisibility();
  const hostEnvironment = useHostEnvironment();
  const hostEnvironmentRef = useRef(hostEnvironment);
  hostEnvironmentRef.current = hostEnvironment;
  const focusAllowedRef = useRef(shortcutActive);
  focusAllowedRef.current = shortcutActive && hostVisible;
  const platform = window.hearth.getPlatform();
  const { t } = useTranslation();
  const appearance = useAppStore((state) => state.appearance);
  const codeFontSize = useAppStore((state) => state.codeFontSize);
  const codeFontFamilies = useAppStore((state) => state.codeFontFamilies);
  const codeFontFamily = fontFamilyStack(codeFontFamilies, TERMINAL_FONT_FAMILY);
  const pointerCursorEnabled = useAppStore((state) => state.pointerCursorEnabled);
  const hostRef = useRef<HTMLDivElement>(null);
  const menuTriggerRef = useRef<HTMLElement>(null);
  const terminalRef = useRef<Terminal | undefined>(undefined);
  const focusSelectedTerminal = useCallback(() => {
    if (!focusAllowedRef.current) return;
    const doc = hostRef.current?.ownerDocument;
    if (
      doc?.querySelector('[role="dialog"],[role="alertdialog"]') ||
      doc?.activeElement?.closest('[role="search"]')
    )
      return;
    terminalRef.current?.focus();
  }, []);
  const searchAddonRef = useRef<SearchAddon | undefined>(undefined);
  const keyboardModeRef = useRef(new TerminalKeyboardMode());
  const searchQueryRef = useRef('');
  const searchOpenRef = useRef(false);
  const codeFontSizeRef = useRef(codeFontSize);
  const codeFontFamilyRef = useRef(codeFontFamily);
  const pointerCursorEnabledRef = useRef(pointerCursorEnabled);
  const fitTerminalRef = useRef<() => void>(() => undefined);
  const sessionIdRef = useRef<TerminalSessionId | undefined>(undefined);
  const cwdRef = useRef('');
  const writableRef = useRef(false);
  const clearRef = useRef<() => Promise<void>>(async () => undefined);
  const linkMenuInvocationRef = useRef(false);
  const pendingSelectAllRef = useRef(false);
  const menuSelectionRef = useRef('');
  const applicationCopyRef = useRef<(() => void) | undefined>(undefined);
  const canCopyApplicationRef = useRef<() => boolean>(() => false);
  const activeRef = useRef(active);
  const releaseAgentLaunchRef = useRef<() => void>(() => undefined);
  const onDefaultTitleResolvedRef = useRef(onDefaultTitleResolved);
  const onParkReadyChangeRef = useRef(onParkReadyChange);
  const [error, setError] = useState<string>();
  const [errorNotice] = useState(() => new TerminalErrorNotice(setError));
  const reportError = useCallback(
    (operation: TerminalErrorOperation, message: string) => {
      errorNotice.begin(operation).fail(message);
    },
    [errorNotice],
  );
  const beginErrorOperation = useCallback(
    (operation: TerminalErrorOperation) => errorNotice.begin(operation),
    [errorNotice],
  );

  const [titleDialogOpen, setTitleDialogOpen] = useState(false);
  const [titleDraft, setTitleDraft] = useState(tab.customTitle ?? tab.title);
  const [menuMode, setMenuMode] = useState<TerminalMenuMode>({ kind: 'terminal' });
  const [contextMenuOpen, setContextMenuOpen] = useState(false);
  const [searchOpen, setSearchOpen] = useState(false);
  useShortcutHandler('terminal.find', (context) => {
    const targetPane =
      context.target?.closest<HTMLElement>('[data-terminal-pane-id]')?.dataset.terminalPaneId;
    if (
      (targetPane ? targetPane !== tab.activePaneId : !shortcutActive) ||
      context.tabId !== tab.id
    )
      return false;
    setSearchOpen(true);
    return true;
  });
  const [searchQuery, setSearchQuery] = useState('');
  const [searchResult, setSearchResult] = useState({ current: 0, total: 0 });
  const { resolvedTheme } = useTheme();
  const searchOptions = useMemo(
    () => ({
      incremental: true,
      decorations:
        resolvedTheme === 'light'
          ? {
              matchBackground: '#f5dda1',
              matchBorder: '#d3a548',
              matchOverviewRuler: '#c18c30',
              activeMatchBackground: '#e9ad57',
              activeMatchBorder: '#a05c18',
              activeMatchColorOverviewRuler: '#a05c18',
            }
          : {
              matchBackground: '#5c4a00',
              matchBorder: '#8a6d16',
              matchOverviewRuler: '#d9ad35',
              activeMatchBackground: '#ad5b19',
              activeMatchBorder: '#f1b45b',
              activeMatchColorOverviewRuler: '#f1b45b',
            },
    }),
    [resolvedTheme],
  );
  const searchOptionsRef = useRef(searchOptions);
  searchOptionsRef.current = searchOptions;
  const terminalTheme = useMemo(() => {
    const { colors, tokens } = resolveAppearance(appearance, resolvedTheme);
    const ansi =
      appearance.series === 'hearth'
        ? getBuiltinTerminalTheme(defaultTerminalThemeId(resolvedTheme))
        : colors.ansi;
    return {
      ...ansi,
      background: colors.background,
      foreground: colors.foreground,
      cursor: colors.foreground,
      cursorAccent: colors.background,
      selectionBackground: tokens.selection,
      selectionInactiveBackground: tokens['selection-inactive'],
      // Palette ANSI tables omit this option; xterm otherwise draws a white ruler border.
      overviewRulerBorder: 'transparent',
    };
  }, [resolvedTheme, appearance]);
  const pane = tab.panes.find((candidate) => candidate.id === tab.activePaneId) ?? tab.panes[0];
  const executionKey = useMemo(() => (pane ? terminalPaneExecutionKey(pane) : undefined), [pane]);

  activeRef.current = active && hostVisible;
  searchQueryRef.current = searchQuery;
  searchOpenRef.current = searchOpen;
  codeFontSizeRef.current = codeFontSize;
  codeFontFamilyRef.current = codeFontFamily;
  pointerCursorEnabledRef.current = pointerCursorEnabled;
  onDefaultTitleResolvedRef.current = onDefaultTitleResolved;
  onParkReadyChangeRef.current = onParkReadyChange;

  useEffect(() => {
    if (!active) setSearchOpen(false);
  }, [active, shortcutActive]);

  useEffect(() => {
    const addon = searchAddonRef.current;
    if (!addon) return;
    if (!searchOpen || !searchQuery) {
      addon.clearDecorations();
      addon.findNext('');
      setSearchResult({ current: 0, total: 0 });
      return;
    }
    addon.findNext(searchQuery, searchOptions);
  }, [searchOpen, searchOptions, searchQuery]);

  const searchNext = useCallback(() => {
    if (searchQuery) searchAddonRef.current?.findNext(searchQuery, searchOptions);
  }, [searchOptions, searchQuery]);
  const searchPrevious = useCallback(() => {
    if (searchQuery) searchAddonRef.current?.findPrevious(searchQuery, searchOptions);
  }, [searchOptions, searchQuery]);

  const openSystemLink = useCallback(
    async (params: TerminalResolveLinkTargetParams) => {
      try {
        await window.hearth.terminal.openLinkTarget(params);
      } catch {
        toast.error(
          t('terminal.pathUnavailable', {
            defaultValue: 'The Terminal path is no longer available.',
          }),
        );
      }
    },
    [t],
  );

  const runPrimaryLinkAction = useCallback(
    async (target: TerminalLinkAction) => {
      if (target.kind === 'url') await window.hearth.openExternal(target.url);
      else if (
        target.value.status === 'resolved' &&
        (target.value.kind === 'workspace' || target.value.kind === 'file')
      )
        await openTerminalWorkspaceTarget(target.value);
      else await openSystemLink(target.params);
    },
    [openSystemLink],
  );

  const copySelection = useCallback(
    async (savedText?: string) => {
      const selection = savedText ?? terminalRef.current?.getSelection();
      if (!selection) {
        if (canCopyApplicationRef.current()) applicationCopyRef.current?.();
        return;
      }
      const recovered = beginErrorOperation('copy');
      try {
        await window.hearth.clipboard.writeText(selection);
        recovered.succeed();
      } catch (reason) {
        recovered.fail(userErrorMessage(reason, 'workspaceErrors.terminalInputFailed'));
      }
    },
    [beginErrorOperation],
  );

  useEffect(() => {
    const sessionId = sessionIdRef.current;
    if (!sessionId) return;
    terminalTrace?.record('visibility', { sessionId, visible: active && hostVisible });
    void window.hearth.terminal
      .setVisibility({ sessionId, visible: active && hostVisible })
      .then(() => {
        if (activeRef.current) releaseAgentLaunchRef.current();
      });
    if (active && hostVisible) {
      notifySyncTerminalFit();
      requestAnimationFrame(() => {
        focusSelectedTerminal();
      });
    }
  }, [active, shortcutActive, hostVisible, focusSelectedTerminal]);

  useLayoutEffect(() => {
    const terminal = terminalRef.current;
    const host = hostRef.current;
    if (!terminal || !host) return;
    terminal.options.theme = terminalThemeWithApplicationColors(host, terminalTheme);
    terminal.options.minimumContrastRatio = resolvedTheme === 'light' ? 4.5 : 1;
    terminal.refresh(0, Math.max(0, terminal.rows - 1));
  }, [resolvedTheme, terminalTheme]);

  useLayoutEffect(() => {
    const terminal = terminalRef.current;
    if (!terminal) return;
    terminal.options.fontSize = codeFontSize;
    terminal.options.fontFamily = codeFontFamily;
    terminal.refresh(0, Math.max(0, terminal.rows - 1));
    fitTerminalRef.current();
  }, [codeFontSize, codeFontFamily]);

  useEffect(() => {
    const host = hostRef.current;
    if (!host || !pane) return;
    // Before a Runtime session exists, this local xterm view is safe to discard and recreate.
    onParkReadyChangeRef.current(true);
    const terminalHost = host;
    let disposed = false;
    let hydrated = false;
    let exit: TerminalExit | undefined;
    let exitRenderedGeneration: number | undefined;
    let processedBytes = 0;
    let lastSequence = 0;
    let sessionId: TerminalSessionId | undefined;
    let attachedSessionId: TerminalSessionId | undefined;
    let writable = false;
    let agentKind: string | undefined;
    let reattachTimer: ReturnType<typeof setTimeout> | undefined;
    let fitFrame: number | undefined;
    let webglRefreshFrame: number | undefined;
    let geometrySettleTimer: ReturnType<typeof setTimeout> | undefined;
    const outputLifecycle = new TerminalOutputLifecycle();
    let fontsReady = false;
    let initialGeometryReady = false;
    let initialMeasurementRetryFrames = 0;
    let geometryStability = createTerminalGeometryStability();
    let webglDisabledAfterContextLoss = false;
    let webglAttachFailed = false;
    let lastForwardedSize: { sessionId: TerminalSessionId; cols: number; rows: number } | undefined;
    const geometryWaiters: Array<() => void> = [];
    const pendingData: TerminalDataEvent[] = [];
    const clearPendingData: TerminalDataEvent[] = [];
    let clearOperation: Promise<void> | undefined;
    const project = useAppStore
      .getState()
      .projects.find((entry) => entry.workspaces.some((workspace) => workspace.id === workspaceId));
    const workspace = project?.workspaces.find((entry) => entry.id === workspaceId);
    const executionHost = project?.hostBindings?.find(
      (binding) => binding.id === workspace?.bindingId,
    )?.host;
    const inputTracePrefix = terminalTrace ? crypto.randomUUID() : '';
    let inputTraceSequence = 0;
    const inputQueue = new TerminalInputQueue(
      (id, data) => {
        const recovered = beginErrorOperation('input');
        const traceId = terminalTrace ? `${inputTracePrefix}-${++inputTraceSequence}` : undefined;
        const started = terminalTrace ? performance.now() : 0;
        terminalTrace?.record('input-sent', {
          sessionId: id,
          id: traceId,
          bytes: new TextEncoder().encode(data).length,
        });
        const result = window.hearth.terminal.write({
          sessionId: id as TerminalSessionId,
          data,
          ...(traceId ? { traceId } : {}),
        });
        if (terminalTrace)
          void result.then(
            () =>
              terminalTrace?.record('input-ack', {
                sessionId: id,
                id: traceId,
                elapsedMs: performance.now() - started,
              }),
            () =>
              terminalTrace?.record('input-error', {
                sessionId: id,
                id: traceId,
                elapsedMs: performance.now() - started,
              }),
          );
        return result.then(
          (value) => {
            if (!disposed && sessionId === id) recovered.succeed();
            return value;
          },
          (reason) => {
            if (!disposed && sessionId === id)
              recovered.fail(userErrorMessage(reason, 'workspaceErrors.terminalInputFailed'));
            throw reason;
          },
        );
      },
      (id) => !disposed && writable && sessionId === id,
      () => {},
      pane.target.kind === 'local' && executionHost?.kind === 'local' ? 4 : 1,
      terminalTrace
        ? (pending, count) => terminalTrace?.record('input-queue', { sessionId, pending, count })
        : undefined,
    );
    let readySessionId: TerminalSessionId | undefined;
    let readyInFlightSessionId: TerminalSessionId | undefined;
    const terminal = new Terminal({
      vtExtensions: { kittyKeyboard: platform !== 'win32' || pane.target.kind !== 'local' },
      cursorBlink: true,
      macOptionClickForcesSelection: true,
      fontFamily: codeFontFamilyRef.current,
      fontSize: codeFontSizeRef.current,
      fontWeight: '400',
      fontWeightBold: '600',
      lineHeight: 1.05,
      drawBoldTextInBrightColors: true,
      scrollback: 5_000,
      scrollbar: { width: SCROLLBAR_TRACK_SIZE },
      minimumContrastRatio: resolvedTheme === 'light' ? 4.5 : 1,
      theme: terminalThemeWithApplicationColors(host, terminalTheme),
    });
    terminalRef.current = terminal;
    const fit = new FitAddon();
    const searchAddon = new SearchAddon();
    searchAddonRef.current = searchAddon;
    keyboardModeRef.current.restore(0);
    const activateLink = (event: MouseEvent, target: TerminalLinkAction) => {
      if (!isPrimaryTerminalLinkActivation(event)) return;
      const openInSystem = matchesPointerShortcut('terminal.openLinkInSystem', event, platform);
      const openInApp = matchesPointerShortcut('terminal.openLinkInApp', event, platform);
      if (openInSystem || openInApp) {
        if (target.kind === 'url') {
          if (openInSystem) void runPrimaryLinkAction(target);
        } else if (openInSystem) {
          void openSystemLink(target.params);
        } else {
          void runPrimaryLinkAction(target);
        }
        return;
      }
      setMenuMode({ kind: 'link', target });
      requestAnimationFrame(() => {
        const trigger = menuTriggerRef.current;
        if (!trigger) return;
        linkMenuInvocationRef.current = true;
        try {
          trigger.dispatchEvent(
            new MouseEvent('contextmenu', {
              bubbles: true,
              cancelable: true,
              clientX: event.clientX,
              clientY: event.clientY,
            }),
          );
        } finally {
          linkMenuInvocationRef.current = false;
        }
      });
    };
    const links = new WebLinksAddon((event, uri) => activateLink(event, { kind: 'url', url: uri }));
    let webgl: WebglAddon | undefined;
    let disposeWebglContextLoss: (() => void) | undefined;
    terminal.loadAddon(fit);
    terminal.loadAddon(searchAddon);
    const searchSubscription = searchAddon.onDidChangeResults(({ resultIndex, resultCount }) => {
      setSearchResult({ current: resultIndex >= 0 ? resultIndex + 1 : 0, total: resultCount });
    });
    terminal.loadAddon(links);
    terminal.open(host);
    // Keep application mouse reports in xterm's native order and cadence.
    const inputSubscription = terminal.onData((data) => {
      if (sessionId && writable) inputQueue.enqueue(sessionId, data);
    });
    canCopyApplicationRef.current = () =>
      agentKind === 'claude' && writable && terminal.modes.mouseTrackingMode !== 'none';
    applicationCopyRef.current = () => {
      if (!sessionId || !canCopyApplicationRef.current()) return;
      inputQueue.enqueue(sessionId, TERMINAL_APPLICATION_COPY);
    };
    const clipboard = attachTerminalClipboard(terminal, {
      isLive: () => !disposed && hydrated && activeRef.current && writable,
      writeText: async (text) => {
        const recovered = beginErrorOperation('copy');
        try {
          await window.hearth.clipboard.writeText(text);
          if (!disposed) recovered.succeed();
        } catch (reason) {
          if (!disposed)
            recovered.fail(userErrorMessage(reason, 'workspaceErrors.terminalInputFailed'));
        }
      },
      onError: () => {},
    });
    host.addEventListener('mousedown', preserveTerminalSelectionOnRightClick, true);
    host.addEventListener('mouseup', preserveTerminalSelectionOnRightClick, true);
    let syncStarted: number | undefined;
    const traceParsed = terminalTrace
      ? terminal.onWriteParsed(() => {
          const sync = terminal.modes.synchronizedOutputMode;
          if (sync && syncStarted === undefined) syncStarted = performance.now();
          terminalTrace?.record('sync-state', {
            sessionId,
            sequence: lastSequence,
            sync,
            elapsedMs: syncStarted === undefined ? 0 : performance.now() - syncStarted,
          });
          if (!sync) syncStarted = undefined;
        })
      : undefined;
    const traceRender = terminalTrace
      ? terminal.onRender(() =>
          terminalTrace?.record('render', {
            sessionId,
            sequence: lastSequence,
            sync: terminal.modes.synchronizedOutputMode,
            visible: activeRef.current,
          }),
        )
      : undefined;
    const longTasks =
      terminalTrace && PerformanceObserver.supportedEntryTypes.includes('longtask')
        ? new PerformanceObserver((list) => {
            for (const entry of list.getEntries())
              terminalTrace?.record('long-task', {
                sessionId,
                elapsedMs: entry.duration,
                visible: activeRef.current,
              });
          })
        : undefined;
    longTasks?.observe({ type: 'longtask' });
    const scrollbarActivity = createScrollbarActivity();
    const syncScrollbarOverflow = (): boolean => {
      const overflow = hasTerminalScrollbarOverflow(terminal.buffer.active.baseY);
      const nextValue = String(overflow);
      if (host.dataset.scrollbarOverflow !== nextValue) host.dataset.scrollbarOverflow = nextValue;
      return overflow;
    };
    const markScrollbarActive = (): void => {
      scrollbarActivity.mark(host);
    };
    const finishScrollbarDrag = (): void => {
      delete host.dataset.scrollbarDragging;
    };
    const onScrollbarPointerDown = (event: PointerEvent): void => {
      if (
        !(event.target instanceof Element) ||
        !event.target.closest('.xterm-scrollbar, .scrollbar')
      )
        return;
      host.dataset.scrollbarDragging = 'true';
      markScrollbarActive();
    };
    const onPasteCapture = (event: ClipboardEvent): void => {
      if (event.clipboardData?.getData('text/plain') || !sessionId || !writable) return;
      const targetSessionId = sessionId;
      const recovered = beginErrorOperation('paste');
      event.preventDefault();
      event.stopPropagation();
      void window.hearth.terminal
        .stageClipboardImage(targetSessionId)
        .then((result) => {
          if (!result || disposed || sessionId !== targetSessionId || !writable) return;
          terminal.paste(result.path);
          recovered.succeed();
        })
        .catch((reason) => {
          if (!disposed)
            recovered.fail(userErrorMessage(reason, 'workspaceErrors.terminalClipboardFailed'));
        });
    };
    syncScrollbarOverflow();
    const scrollDisposable = terminal.onScroll(() => {
      if (syncScrollbarOverflow()) markScrollbarActive();
    });
    const writeParsedDisposable = terminal.onWriteParsed(syncScrollbarOverflow);
    const bufferChangeDisposable = terminal.buffer.onBufferChange(syncScrollbarOverflow);
    host.addEventListener('pointerdown', onScrollbarPointerDown, true);
    host.addEventListener('paste', onPasteCapture, true);
    let eventWindow = host.ownerDocument.defaultView!;
    const bindHost = () => {
      eventWindow = host.ownerDocument.defaultView!;
      terminal.open(host);
      eventWindow.addEventListener('pointerup', finishScrollbarDrag, true);
      eventWindow.addEventListener('pointercancel', finishScrollbarDrag, true);
      fitTerminalRef.current();
      terminal.refresh(0, Math.max(0, terminal.rows - 1));
    };
    const unbindHost = () => {
      finishScrollbarDrag();
      eventWindow.removeEventListener('pointerup', finishScrollbarDrag, true);
      eventWindow.removeEventListener('pointercancel', finishScrollbarDrag, true);
    };
    bindHost();
    const releaseHost = hostEnvironmentRef.current.onMove({ before: unbindHost, after: bindHost });
    const forwardInput = (data: string): void => {
      const targetSessionId = sessionId;
      if (!targetSessionId || !writable) return;
      inputQueue.enqueue(targetSessionId, data);
    };
    const terminfoHandler = terminal.parser.registerDcsHandler(
      { intermediates: '+', final: 'q' },
      (query) => {
        forwardInput(unsupportedTerminalCapabilityResponse(query));
        return true;
      },
    );
    terminal.attachCustomKeyEventHandler((event) => {
      if (
        shortcutRecording ||
        host.ownerDocument.querySelector('[role="dialog"],[role="alertdialog"]')
      )
        return false;
      if (event.isComposing || event.key === 'Process') return true;
      if (isTerminalPasteShortcut(event, platform)) return false;
      const action = resolveTerminalShortcutAction(
        event,
        platform,
        keyboardModeRef.current.currentFlags,
        { hasSelection: terminal.hasSelection(), applicationCopy: canCopyApplicationRef.current() },
      );
      if (!action) return true;
      event.preventDefault();
      event.stopPropagation();
      if (event.type !== 'keydown' && !(event.type === 'keyup' && event.key === 'Enter'))
        return false;
      if (event.repeat && action.kind !== 'input') return false;
      if (action.kind === 'copy') void copySelection();
      else if (action.kind === 'select-all') terminal.selectAll();
      else if (action.kind === 'find') return false;
      else if (action.kind === 'scroll') {
        if (action.position === 'top') terminal.scrollToTop();
        else terminal.scrollToBottom();
      } else forwardInput(action.data);
      return false;
    });
    const fileLinks = terminal.registerLinkProvider(
      createTerminalFileLinkProvider({
        terminal,
        pointerCursor: () => pointerCursorEnabledRef.current,
        resolve: async (pathText) => {
          const targetSessionId = sessionIdRef.current;
          if (!targetSessionId) return { status: 'unavailable' };
          return window.hearth.terminal.resolveLinkTarget({ sessionId: targetSessionId, pathText });
        },
        activate: (event, link, value) => {
          const targetSessionId = sessionIdRef.current;
          if (!targetSessionId) return;
          activateLink(event, {
            kind: 'path',
            value,
            link,
            params: {
              sessionId: targetSessionId,
              pathText: link.pathText,
              resolutionId: value.resolutionId,
            },
          });
        },
      }),
    );
    const cwdHandler = terminal.parser.registerOscHandler(7, (value) => {
      const cwd = parseTerminalCwd(value, platform, cwdRef.current);
      if (cwd) cwdRef.current = cwd;
      return true;
    });

    const reportOutputFailure = (): void => {
      if (disposed) return;
      onParkReadyChangeRef.current(true);
    };
    let parserRecoveryAttempted = false;
    const outputScheduler = new TerminalOutputScheduler(terminal, {
      isVisible: () => activeRef.current,
      observe: terminalTrace
        ? (stage, fields) => terminalTrace?.record(stage, { sessionId, ...fields })
        : undefined,
      onFailure: (reason) => {
        if (disposed) return;
        const id = sessionId;
        if (!id || parserRecoveryAttempted) {
          reportError('display', userErrorMessage(reason, 'workspaceErrors.terminalDisplayFailed'));
          return;
        }
        parserRecoveryAttempted = true;
        void hydrate(id).catch(reportOutputFailure);
      },
    });
    const acknowledge = (event: TerminalDataEvent) => {
      terminalTrace?.record('renderer-parsed', {
        sessionId: event.sessionId,
        sequence: event.sequence,
        bytes: event.byteLength,
      });
      processedBytes += event.byteLength;
      void window.hearth.terminal.ackData({
        sessionId: event.sessionId,
        throughSequence: event.sequence,
        processedBytes,
      });
    };
    const renderData = (event: TerminalDataEvent) => {
      terminalTrace?.record('renderer-received', {
        sessionId: event.sessionId,
        sequence: event.sequence,
        bytes: event.byteLength,
      });
      if (event.sequence <= lastSequence) return;
      if (event.sequence !== lastSequence + 1) {
        void hydrate(event.sessionId).catch(reportOutputFailure);
        return;
      }
      lastSequence = event.sequence;
      keyboardModeRef.current.scan(event.data);
      const recovered = beginErrorOperation('display');
      outputScheduler.write(event.data, () => {
        acknowledge(event);
        recovered.succeed();
      });
    };
    const renderExit = () => {
      if (!hydrated || !exit || exitRenderedGeneration === outputLifecycle.generation) return;
      exitRenderedGeneration = outputLifecycle.generation;
      outputScheduler.write(terminalExitMarker(exit));
    };
    /** Releases a deferred Provider only after this visible xterm can return terminal responses. */
    const releaseAgentLaunchIfReady = async (id: TerminalSessionId): Promise<void> => {
      if (
        disposed ||
        sessionId !== id ||
        !hydrated ||
        !writable ||
        !activeRef.current ||
        readySessionId === id ||
        readyInFlightSessionId === id
      )
        return;
      await inputQueue.waitForDrain();
      if (disposed || sessionId !== id || !hydrated || !writable || !activeRef.current) return;
      readyInFlightSessionId = id;
      try {
        await window.hearth.terminal.ready({ sessionId: id });
        if (!disposed && sessionId === id) readySessionId = id;
      } catch {
        // Runtime replacement reattaches the pane and retries readiness for the new session.
      } finally {
        if (readyInFlightSessionId === id) readyInFlightSessionId = undefined;
      }
    };
    releaseAgentLaunchRef.current = () => {
      const id = sessionId;
      if (id) void releaseAgentLaunchIfReady(id);
    };

    const hydrate = async (id: TerminalSessionId): Promise<boolean> => {
      terminalTrace?.record('hydrate', { sessionId: id });
      const generation = outputLifecycle.beginHydration();
      if (generation === undefined) return false;
      const recovered = beginErrorOperation('display');
      try {
        hydrated = false;
        outputScheduler.reset();
        onParkReadyChangeRef.current(false);
        const snapshot = await window.hearth.terminal.getSnapshot({ sessionId: id });
        if (disposed || sessionId !== id || !outputLifecycle.isCurrent(generation)) return false;
        await waitForTerminalWritesParsed(terminal);
        if (disposed || sessionId !== id || !outputLifecycle.isCurrent(generation)) return false;
        terminal.reset();
        terminal.write(snapshot.ansi);
        await waitForTerminalWritesParsed(terminal);
        keyboardModeRef.current.restore(snapshot.keyboardFlags ?? 0, snapshot.screen);
        if (snapshot.keyboardFlags) {
          terminal.write(`\x1b[=${snapshot.keyboardFlags}u`);
          await waitForTerminalWritesParsed(terminal);
        }
        if (searchOpenRef.current && searchQueryRef.current)
          searchAddon.findNext(searchQueryRef.current, searchOptionsRef.current);
        if (disposed || sessionId !== id || !outputLifecycle.isCurrent(generation)) return false;
        if (activeRef.current && host.getBoundingClientRect().height > 0)
          presentTerminalSurface(terminal);
        lastSequence = snapshot.throughSequence;
        await window.hearth.terminal.ackData({
          sessionId: id,
          throughSequence: snapshot.throughSequence,
          processedBytes,
        });
        if (disposed || sessionId !== id || !outputLifecycle.isCurrent(generation)) return false;
        const queued = terminalEventsAfterSequence(
          [pendingData.splice(0)],
          snapshot.throughSequence,
        );
        if (hasTerminalSequenceGap(queued, snapshot.throughSequence)) {
          pendingData.push(...queued);
          void hydrate(id).catch(reportOutputFailure);
          return false;
        }
        hydrated = true;
        queued.forEach(renderData);
        await outputScheduler.flush();
        await waitForTerminalWritesParsed(terminal);
        if (disposed || sessionId !== id || !outputLifecycle.isCurrent(generation)) return false;
        renderExit();
        const viewport = terminalViewportState[`${workspaceId}:${tab.id}:${pane?.id}`];
        delete terminalViewportState[`${workspaceId}:${tab.id}:${pane?.id}`];
        if (viewport && terminal.buffer.active.type === 'normal') {
          if (viewport.followOutput) terminal.scrollToBottom();
          else
            terminal.scrollToLine(
              Math.max(0, terminal.buffer.active.baseY - viewport.distanceFromBottom),
            );
        }
        onParkReadyChangeRef.current(true);
        await releaseAgentLaunchIfReady(id);
        if (!disposed && sessionId === id && outputLifecycle.isCurrent(generation))
          recovered.succeed();
        return true;
      } catch (reason) {
        // A newer hydration can reset xterm and discard an older parser barrier. Its timeout
        // belongs to the superseded snapshot, not to the live PTY attachment.
        if (disposed || sessionId !== id || !outputLifecycle.isCurrent(generation)) return false;
        recovered.fail(userErrorMessage(reason, 'workspaceErrors.terminalDisplayFailed'));
        throw reason;
      }
    };
    clearRef.current = () => {
      if (clearOperation) return clearOperation;
      const targetSessionId = sessionId;
      if (!targetSessionId) return Promise.resolve();
      const clearGeneration = outputLifecycle.beginClear();
      const hadExitAtClearStart = exit !== undefined;
      const pendingBeforeClear = pendingData.splice(0);
      hydrated = false;
      onParkReadyChangeRef.current(false);
      clearPendingData.length = 0;
      clearOperation = (async () => {
        try {
          const result = await window.hearth.terminal.clear({ sessionId: targetSessionId });
          await outputScheduler.flush();
          // An older snapshot may already be inside xterm's parser queue even though its generation is invalid.
          await waitForTerminalWritesParsed(terminal);
          if (
            disposed ||
            sessionId !== targetSessionId ||
            !outputLifecycle.isCurrent(clearGeneration)
          )
            return;
          terminal.clear();
          terminal.scrollToBottom();
          syncScrollbarOverflow();
          lastSequence = Math.max(lastSequence, result.throughSequence);
          // Runtime owns the clear boundary; only events produced after that sequence may survive locally.
          const survivors = terminalEventsAfterSequence(
            [pendingBeforeClear, clearPendingData.splice(0)],
            result.throughSequence,
          );
          const requiresHydration =
            outputLifecycle.finishClear() || hasTerminalSequenceGap(survivors, lastSequence);
          if (requiresHydration) {
            pendingData.push(...survivors);
            try {
              await hydrate(targetSessionId);
            } catch (reason) {
              onParkReadyChangeRef.current(true);
              throw reason;
            }
            return;
          }
          hydrated = true;
          survivors.forEach(renderData);
          if (hadExitAtClearStart && exit) exitRenderedGeneration = outputLifecycle.generation;
          else renderExit();
          onParkReadyChangeRef.current(true);
        } catch (reason) {
          if (
            !disposed &&
            sessionId === targetSessionId &&
            outputLifecycle.isCurrent(clearGeneration)
          ) {
            // A failed clear can be partially applied, so recover from Runtime instead of replaying stale local state.
            pendingData.push(
              ...terminalEventsAfterSequence([pendingBeforeClear, clearPendingData.splice(0)], 0),
            );
            outputLifecycle.finishClear();
            try {
              await hydrate(targetSessionId);
            } catch {
              onParkReadyChangeRef.current(true);
            }
          }
          throw reason;
        } finally {
          clearOperation = undefined;
        }
      })();
      return clearOperation;
    };
    const unsubscribe = window.hearth.terminal.onEvent((event) => {
      if (event.type === 'terminal.runtimeLost') {
        if (sessionId)
          terminal.write(
            '\r\n\x1b[31m── terminal runtime stopped; a new session is required ──\x1b[0m\r\n',
          );
        sessionId = undefined;
        readyInFlightSessionId = undefined;
        attachedSessionId = undefined;
        writable = false;
        writableRef.current = false;
        hydrated = false;
        exit = undefined;
        exitRenderedGeneration = undefined;
        outputScheduler.reset();
        outputLifecycle.invalidate();
        pendingData.length = 0;
        clearPendingData.length = 0;
        lastSequence = 0;
        processedBytes = 0;
        lastForwardedSize = undefined;
        onParkReadyChangeRef.current(true);
        scheduleAttach();
        return;
      }
      if (event.type === 'terminal.sessionChanged' && event.session.id === sessionId) {
        agentKind = event.session.agent?.kind;
        writable = event.session.state === 'running';
        writableRef.current = writable;
        if (event.session.state === 'failed')
          reportError(
            'session',
            userErrorMessage(
              new Error('Terminal state processing failed.'),
              'workspaceErrors.terminalUnavailable',
            ),
          );
        if (event.session.state === 'running') beginErrorOperation('session').succeed();
        if (event.session.state === 'exited' && event.session.exit) {
          exit = event.session.exit;
          renderExit();
        }
      } else if (event.type === 'terminal.data' && event.sessionId === sessionId) {
        if (outputLifecycle.clearing) clearPendingData.push(event);
        else if (hydrated) renderData(event);
        else pendingData.push(event);
      } else if (event.type === 'terminal.snapshotRequired' && event.sessionId === sessionId) {
        if (outputLifecycle.requestHydration())
          void hydrate(event.sessionId).catch(reportOutputFailure);
      } else if (event.type === 'terminal.exit' && event.sessionId === sessionId) {
        writable = false;
        writableRef.current = false;
        exit = event.exit;
        renderExit();
      }
    });

    /** Releases pending attachment once initial geometry is ready or the view is disposed. */
    const resolveGeometryWaiters = () => {
      for (const resolve of geometryWaiters.splice(0)) resolve();
    };

    /** Forwards xterm's applied grid so xterm remains the sole runtime resize authority. */
    const forwardPtyResize = (dimensions: TerminalDimensions) => {
      const targetSessionId = sessionId;
      if (disposed || !targetSessionId || !writable || !isUsableTerminalDimensions(dimensions))
        return;
      if (
        lastForwardedSize?.sessionId === targetSessionId &&
        lastForwardedSize.cols === dimensions.cols &&
        lastForwardedSize.rows === dimensions.rows
      )
        return;
      const recovered = beginErrorOperation('resize');
      const attemptedSize = { sessionId: targetSessionId, ...dimensions };
      lastForwardedSize = attemptedSize;
      void window.hearth.terminal
        .resize({ sessionId: targetSessionId, ...dimensions })
        .then(() => {
          if (!disposed && sessionId === targetSessionId && lastForwardedSize === attemptedSize)
            recovered.succeed();
        })
        .catch((reason) => {
          if (!disposed && sessionId === targetSessionId) {
            if (lastForwardedSize === attemptedSize) lastForwardedSize = undefined;
            recovered.fail(userErrorMessage(reason, 'workspaceErrors.terminalResizeFailed'));
          }
        });
    };
    const resizeDisposable = terminal.onResize(({ cols, rows }) => {
      syncScrollbarOverflow();
      forwardPtyResize({ cols, rows });
    });

    /** Reads dimensions defensively because xterm has no renderer metrics while hidden. */
    const proposeDimensions = (): TerminalDimensions | undefined => {
      try {
        return fit.proposeDimensions() ?? undefined;
      } catch {
        return undefined;
      }
    };

    /** Captures the visible content anchor before width shrink reflows buffer rows. */
    const captureScrollIntent = () => {
      const buffer = terminal.buffer.active;
      if (buffer.viewportY >= buffer.baseY) return { kind: 'bottom' as const };
      const markerOffset = buffer.viewportY - buffer.baseY - buffer.cursorY;
      return {
        kind: 'pinned' as const,
        fallbackLine: buffer.viewportY,
        marker: terminal.registerMarker(markerOffset),
      };
    };

    /** Restores bottom-follow or the pinned viewport after xterm completes reflow. */
    const restoreScrollIntent = (intent: ReturnType<typeof captureScrollIntent>) => {
      if (intent.kind === 'bottom') {
        terminal.scrollToBottom();
        return;
      }
      try {
        terminal.scrollToLine(
          resolveTerminalScrollLine(
            intent.marker,
            intent.fallbackLine,
            terminal.buffer.active.baseY,
          ),
        );
      } finally {
        intent.marker?.dispose();
      }
    };

    /** Attaches WebGL only after a measurable fit and repairs renderer metric changes. */
    function attachWebglAfterFit() {
      if (
        !shouldAttachTerminalWebgl(platform) ||
        disposed ||
        webgl ||
        webglDisabledAfterContextLoss ||
        webglAttachFailed
      )
        return;
      try {
        const addon = new WebglAddon();
        webgl = addon;
        const onContextLoss = () => {
          if (webgl !== addon) return;
          disposeWebglContextLoss?.();
          disposeWebglContextLoss = undefined;
          webgl = undefined;
          webglDisabledAfterContextLoss = true;
          addon.dispose();
          if (webglRefreshFrame !== undefined) cancelAnimationFrame(webglRefreshFrame);
          webglRefreshFrame = requestAnimationFrame(() => {
            webglRefreshFrame = undefined;
            if (disposed) return;
            safeFit();
            terminal.refresh(0, Math.max(0, terminal.rows - 1));
          });
        };
        addon.onContextLoss(onContextLoss);
        disposeWebglContextLoss = watchTerminalContextLoss(terminalHost, onContextLoss);
        terminal.loadAddon(addon);
        terminal.refresh(0, Math.max(0, terminal.rows - 1));
        // DOM and WebGL may measure a cell differently; settle that transition once.
        if (webglRefreshFrame !== undefined) cancelAnimationFrame(webglRefreshFrame);
        webglRefreshFrame = requestAnimationFrame(() => {
          webglRefreshFrame = undefined;
          requestStableRuntimeFit();
        });
      } catch {
        webglAttachFailed = true;
        disposeWebglContextLoss?.();
        disposeWebglContextLoss = undefined;
        webgl?.dispose();
        webgl = undefined;
        terminal.refresh(0, Math.max(0, terminal.rows - 1));
      }
    }

    /** Applies one measurable grid change and preserves the user's scroll position. */
    function safeFit(): boolean {
      if (disposed) return false;
      const proposed = proposeDimensions();
      if (!isMeasurableTerminalGeometry(terminalHost.getBoundingClientRect(), proposed))
        return false;
      if (terminal.cols !== proposed.cols || terminal.rows !== proposed.rows) {
        const scrollIntent = captureScrollIntent();
        try {
          fit.fit();
        } finally {
          restoreScrollIntent(scrollIntent);
        }
      }
      if (initialGeometryReady) attachWebglAfterFit();
      return true;
    }

    const runtimeFitScheduler = createStableTerminalFitScheduler({
      cancelFrame: cancelAnimationFrame,
      canMeasure: (dimensions) =>
        !disposed &&
        initialGeometryReady &&
        isMeasurableTerminalGeometry(terminalHost.getBoundingClientRect(), dimensions),
      fit: safeFit,
      getCurrent: () => ({ cols: terminal.cols, rows: terminal.rows }),
      measure: proposeDimensions,
      requestFrame: requestAnimationFrame,
    });

    /** Coalesces ResizeObserver bursts and performs at most one fit for a stable grid. */
    function requestStableRuntimeFit() {
      runtimeFitScheduler.request();
    }

    const runInitialFit = () => {
      fitFrame = undefined;
      if (disposed || initialGeometryReady || !fontsReady) return;

      const proposed = proposeDimensions();
      const hostBounds = host.getBoundingClientRect();
      const sampledAt = performance.now();
      geometryStability = sampleTerminalGeometry(geometryStability, proposed, sampledAt);
      if (geometrySettleTimer) {
        clearTimeout(geometrySettleTimer);
        geometrySettleTimer = undefined;
      }
      const measurementDecision = decideInitialTerminalMeasurement(hostBounds, proposed);
      if (measurementDecision !== 'ready') {
        if (
          measurementDecision === 'retry' &&
          initialMeasurementRetryFrames < MAX_INITIAL_TERMINAL_MEASURE_RETRY_FRAMES
        ) {
          // A measurable host can precede xterm character metrics by a few frames.
          initialMeasurementRetryFrames += 1;
          scheduleInitialFit();
        } else if (measurementDecision === 'wait') {
          // ResizeObserver restarts measurement when a hidden or undersized host becomes usable.
          initialMeasurementRetryFrames = 0;
        }
        return;
      }
      initialMeasurementRetryFrames = 0;

      const settled = settledTerminalDimensions(geometryStability, sampledAt);
      if (settled) {
        fit.fit();
        initialGeometryReady = true;
        // DOM geometry is already authoritative; WebGL refits asynchronously if its metrics differ.
        resolveGeometryWaiters();
        attachWebglAfterFit();
        return;
      }

      if (geometryStability.consecutiveSamples < 2) {
        scheduleInitialFit();
        return;
      }
      const elapsed = sampledAt - (geometryStability.changedAt ?? sampledAt);
      geometrySettleTimer = setTimeout(
        scheduleInitialFit,
        Math.max(0, INITIAL_TERMINAL_GEOMETRY_SETTLE_MS - elapsed),
      );
    };
    const scheduleInitialFit = () => {
      if (fitFrame === undefined) fitFrame = window.requestAnimationFrame(runInitialFit);
    };
    /** Wakes pending initialization or repaints an already attached visible surface. */
    const synchronizeTerminalSurface = () => {
      if (disposed) return;
      if (!initialGeometryReady) {
        initialMeasurementRetryFrames = 0;
        scheduleInitialFit();
        return;
      }
      runtimeFitScheduler.runSynchronously();
      attachWebglAfterFit();
      if (activeRef.current && host.getBoundingClientRect().height > 0)
        presentTerminalSurface(terminal);
    };
    fitTerminalRef.current = synchronizeTerminalSurface;
    /** Keeps Provider startup behind a measured grid so terminal queries see final dimensions. */
    const waitForInitialGeometry = () =>
      new Promise<void>((resolve) => {
        if (initialGeometryReady) {
          resolve();
          return;
        }
        geometryWaiters.push(resolve);
        scheduleInitialFit();
      });
    const resizeObserver = new ResizeObserver(() => {
      if (initialGeometryReady) requestStableRuntimeFit();
      else {
        initialMeasurementRetryFrames = 0;
        scheduleInitialFit();
      }
    });
    resizeObserver.observe(host);
    const unsubscribeSyncTerminalFit = onSyncTerminalFit(synchronizeTerminalSurface);
    void host.ownerDocument.fonts.ready.then(() => {
      if (disposed) return;
      fontsReady = true;
      initialMeasurementRetryFrames = 0;
      scheduleInitialFit();
    });
    if (activeRef.current) synchronizeTerminalSurface();
    const unsubscribeResume = window.hearth.system.onResume(() => {
      webglDisabledAfterContextLoss = false;
      webglAttachFailed = false;
      synchronizeTerminalSurface();
      if (sessionId) void hydrate(sessionId).catch(reportOutputFailure);
    });

    const attach = async (config: TerminalPaneConfig) => {
      let recovered = beginErrorOperation('connect');
      try {
        await waitForInitialGeometry();
        if (
          disposed ||
          useAppStore.getState().closedTerminalViewKeys[terminalViewKey(workspaceId, tab.id)]
        )
          return;
        const created = await window.hearth.terminal.create({
          workspaceId,
          tabId: tab.id,
          paneId: config.id,
          target: config.target,
          shellProfileId: config.shellProfileId,
          cwd: config.cwd,
          cols: terminal.cols,
          rows: terminal.rows,
        });
        attachedSessionId = created.session.id;
        writable = created.session.state === 'running';
        writableRef.current = writable;
        cwdRef.current = created.session.cwd;
        exit = created.session.state === 'exited' ? created.session.exit : undefined;
        exitRenderedGeneration = undefined;
        sessionIdRef.current = created.session.id;
        onDefaultTitleResolvedRef.current(
          tab.id,
          createTerminalTabTitle(created.shellName, created.session.cwd),
        );
        if (disposed) {
          void window.hearth.terminal.setVisibility({
            sessionId: created.session.id,
            visible: false,
          });
          return;
        }
        onParkReadyChangeRef.current(false);
        // Subscribe this pane identity before follow-up RPCs so output emitted during attach is buffered.
        sessionId = created.session.id;
        errorNotice.setSession(sessionId);
        recovered = beginErrorOperation('connect');
        agentKind = created.session.agent?.kind;
        lastForwardedSize = {
          sessionId: created.session.id,
          cols: created.session.cols,
          rows: created.session.rows,
        };
        if (created.session.cols !== terminal.cols || created.session.rows !== terminal.rows) {
          forwardPtyResize({ cols: terminal.cols, rows: terminal.rows });
        }
        await window.hearth.terminal.setVisibility({
          sessionId: created.session.id,
          visible: activeRef.current,
        });
        if (disposed) {
          void window.hearth.terminal.setVisibility({
            sessionId: created.session.id,
            visible: false,
          });
          return;
        }
        if (!(await hydrate(sessionId)) || disposed) return;
        recovered.succeed();
        if (created.agentRecovery.status === 'failed') {
          terminal.writeln(`\r\n\x1b[33m${t('terminal.recoveryFailed')}\x1b[0m`);
        } else if (created.agentRecovery.status === 'skipped' && created.agentRecovery.message) {
          terminal.writeln(`\r\n\x1b[2m${created.agentRecovery.message}\x1b[0m`);
        }
        focusSelectedTerminal();
      } catch (reason) {
        if (!disposed)
          recovered.fail(userErrorMessage(reason, 'workspaceErrors.terminalConnectFailed'));
        throw reason;
      }
    };
    function scheduleAttach(delay = 500) {
      if (reattachTimer) clearTimeout(reattachTimer);
      reattachTimer = setTimeout(() => {
        void attach(pane).catch(() => {
          if (!disposed) {
            scheduleAttach(1_500);
          }
        });
      }, delay);
    }
    scheduleAttach(0);

    return () => {
      const buffer = terminal.buffer.active;
      terminalViewportState[`${workspaceId}:${tab.id}:${pane?.id}`] = {
        followOutput: buffer.viewportY >= buffer.baseY,
        distanceFromBottom: Math.max(0, buffer.baseY - buffer.viewportY),
      };
      disposed = true;
      errorNotice.dismiss();
      outputLifecycle.invalidate();
      writableRef.current = false;
      clearRef.current = async () => undefined;
      sessionIdRef.current = undefined;
      if (attachedSessionId)
        void window.hearth.terminal.setVisibility({ sessionId: attachedSessionId, visible: false });
      if (reattachTimer) clearTimeout(reattachTimer);
      if (fitFrame !== undefined) cancelAnimationFrame(fitFrame);
      if (webglRefreshFrame !== undefined) cancelAnimationFrame(webglRefreshFrame);
      if (geometrySettleTimer) clearTimeout(geometrySettleTimer);
      scrollbarActivity.dispose();
      delete host.dataset.scrollbarDragging;
      delete host.dataset.scrollbarOverflow;
      host.removeEventListener('pointerdown', onScrollbarPointerDown, true);
      host.removeEventListener('paste', onPasteCapture, true);
      releaseHost();
      unbindHost();
      resolveGeometryWaiters();
      runtimeFitScheduler.cancel();
      unsubscribe();
      unsubscribeResume();
      unsubscribeSyncTerminalFit();
      resizeObserver.disconnect();
      outputScheduler.dispose();
      inputQueue.dispose();
      traceParsed?.dispose();
      traceRender?.dispose();
      longTasks?.disconnect();
      terminalTrace?.flush();
      clipboard.dispose();
      host.removeEventListener('mousedown', preserveTerminalSelectionOnRightClick, true);
      host.removeEventListener('mouseup', preserveTerminalSelectionOnRightClick, true);
      applicationCopyRef.current = undefined;
      canCopyApplicationRef.current = () => false;
      inputSubscription.dispose();
      releaseAgentLaunchRef.current = () => undefined;
      resizeDisposable.dispose();
      scrollDisposable.dispose();
      writeParsedDisposable.dispose();
      bufferChangeDisposable.dispose();
      searchSubscription.dispose();
      searchAddonRef.current = undefined;
      disposeWebglContextLoss?.();
      webgl?.dispose();
      links.dispose();
      fileLinks.dispose();
      cwdHandler.dispose();
      terminfoHandler.dispose();
      fit.dispose();
      searchAddon.dispose();
      terminal.dispose();
      if (fitTerminalRef.current === synchronizeTerminalSurface)
        fitTerminalRef.current = () => undefined;
      if (terminalRef.current === terminal) terminalRef.current = undefined;
    };
  }, [
    copySelection,
    focusSelectedTerminal,
    beginErrorOperation,
    reportError,
    errorNotice,
    executionKey,
    openSystemLink,
    platform,
    runPrimaryLinkAction,
    t,
    tab.id,
    workspaceId,
  ]);

  if (!pane) return <div className="p-4 text-sm text-destructive">{t('terminal.missingPane')}</div>;
  const linkTarget = menuMode.kind === 'link' ? menuMode.target : undefined;
  const pathTarget = linkTarget?.kind === 'path' ? linkTarget : undefined;
  const primaryLinkLabel =
    pathTarget?.value.status === 'resolved' && pathTarget.value.kind === 'workspace'
      ? t('terminal.switchWorkspace', { defaultValue: 'Switch to Workspace' })
      : pathTarget?.value.status === 'resolved' && pathTarget.value.kind === 'file'
        ? t('terminal.openFileInApp', { defaultValue: 'Open in App' })
        : t('terminal.openInSystem', { defaultValue: 'Open in System' });
  return (
    <>
      <ContextMenu open={contextMenuOpen} onOpenChange={setContextMenuOpen}>
        <ContextMenuTrigger asChild>
          <section
            data-workspace-tab-anchor={tab.id}
            ref={menuTriggerRef}
            className="relative flex min-h-0 min-w-0 flex-1 overflow-hidden p-1 pb-[var(--radius-2xl)]"
            style={{ backgroundColor: 'var(--background)', color: terminalTheme.foreground }}
            onContextMenuCapture={() => {
              menuSelectionRef.current = terminalRef.current?.getSelection() ?? '';
            }}
            onContextMenu={() => {
              if (!linkMenuInvocationRef.current) setMenuMode({ kind: 'terminal' });
            }}
          >
            {/* Keep padding outside the host so FitAddon measures only the usable terminal area. */}
            <div
              ref={hostRef}
              className="terminal-host min-h-0 min-w-0 flex-1"
              style={{ backgroundColor: 'var(--background)', color: terminalTheme.foreground }}
            />
            <ContentFindBar
              open={searchOpen}
              query={searchQuery}
              current={searchResult.current}
              total={searchResult.total}
              onQueryChange={setSearchQuery}
              onNext={searchNext}
              onPrevious={searchPrevious}
              onClose={() => setSearchOpen(false)}
            />
            {error ? (
              <div
                className={`absolute inset-x-3 z-10 flex max-w-lg items-start gap-2 rounded-lg border border-border bg-popover p-3 text-[length:var(--ui-font-size)] text-popover-foreground shadow-overlay ${searchOpen ? 'top-14' : 'top-3'}`}
              >
                <HugeiconsIcon
                  icon={Alert02Icon}
                  size={18}
                  className="mt-0.5 shrink-0 text-muted-foreground"
                  aria-hidden="true"
                />
                <p role="status" className="min-w-0 flex-1 break-words leading-relaxed">
                  {error}
                </p>
                <Button
                  variant="ghost"
                  size="icon-sm"
                  className="-mr-1 -mt-1 shrink-0 text-muted-foreground"
                  aria-label={t('common.close')}
                  onClick={() => {
                    errorNotice.dismiss();
                    terminalRef.current?.focus();
                  }}
                >
                  <HugeiconsIcon icon={Cancel01Icon} />
                </Button>
              </div>
            ) : null}
          </section>
        </ContextMenuTrigger>
        <ContextMenuContent
          className={menuMode.kind === 'link' ? 'w-[19rem]' : undefined}
          onCloseAutoFocus={(event) => {
            if (!pendingSelectAllRef.current) return;
            event.preventDefault();
            pendingSelectAllRef.current = false;
            terminalRef.current?.focus();
            terminalRef.current?.selectAll();
          }}
        >
          {menuMode.kind === 'link' && linkTarget ? (
            <ContextMenuGroup>
              {linkTarget.kind === 'url' ? (
                <>
                  <ContextMenuItem disabled>
                    <HugeiconsIcon icon={BrowserIcon} />
                    {t('terminal.openBrowserInApp', { defaultValue: 'Open in App' })}
                    <ShortcutKbd className="ml-auto" commandId="terminal.openLinkInApp" />
                  </ContextMenuItem>
                  <ContextMenuItem onSelect={() => void runPrimaryLinkAction(linkTarget)}>
                    <HugeiconsIcon icon={LinkSquare01Icon} />
                    {t('terminal.openWithSystemBrowser', {
                      defaultValue: 'Open with System Browser',
                    })}
                    <ShortcutKbd className="ml-auto" commandId="terminal.openLinkInSystem" />
                  </ContextMenuItem>
                </>
              ) : (
                <>
                  <ContextMenuItem onSelect={() => void runPrimaryLinkAction(linkTarget)}>
                    <HugeiconsIcon icon={File01Icon} />
                    {primaryLinkLabel}
                    <ShortcutKbd className="ml-auto" commandId="terminal.openLinkInApp" />
                  </ContextMenuItem>
                  {pathTarget?.value.status === 'resolved' &&
                  (pathTarget.value.kind === 'workspace' || pathTarget.value.kind === 'file') ? (
                    <ContextMenuItem onSelect={() => void openSystemLink(pathTarget.params)}>
                      <HugeiconsIcon
                        icon={pathTarget.value.kind === 'file' ? AppWindowIcon : FolderOpenIcon}
                      />
                      {pathTarget.value.kind === 'file'
                        ? t('terminal.openFileWithDefaultApp', {
                            defaultValue: 'Open with Default App',
                          })
                        : t('terminal.openInSystem', { defaultValue: 'Open in System' })}
                      <ShortcutKbd className="ml-auto" commandId="terminal.openLinkInSystem" />
                    </ContextMenuItem>
                  ) : null}
                </>
              )}
            </ContextMenuGroup>
          ) : (
            <>
              <ContextMenuGroup>
                <ContextMenuItem onSelect={() => setSearchOpen(true)}>
                  <HugeiconsIcon icon={Search01Icon} />
                  {t('editor.find')}
                  <ShortcutKbd className="ml-auto" commandId="terminal.find" />
                </ContextMenuItem>
                <ContextMenuItem
                  disabled={!menuSelectionRef.current && !canCopyApplicationRef.current()}
                  onSelect={() => void copySelection(menuSelectionRef.current)}
                >
                  <HugeiconsIcon icon={Copy01Icon} />
                  {t('terminal.copy', { defaultValue: 'Copy' })}
                  <ShortcutKbd className="ml-auto" commandId="terminal.copy" />
                </ContextMenuItem>
                <ContextMenuItem
                  disabled={!menuSelectionRef.current}
                  onSelect={() => {
                    const text = menuSelectionRef.current;
                    if (text)
                      requestChatContext(workspaceId, {
                        kind: 'terminal',
                        label: tab.title,
                        text: `Terminal: ${tab.title}\nWorking directory: ${cwdRef.current}\n\n${text}`,
                      });
                  }}
                >
                  <HugeiconsIcon icon={Attachment01Icon} />
                  {t('chatComposer.addContext')}
                </ContextMenuItem>
                <ContextMenuItem
                  onSelect={() => {
                    pendingSelectAllRef.current = true;
                  }}
                >
                  <HugeiconsIcon icon={TextSelectionIcon} />
                  {t('terminal.selectAll', { defaultValue: 'Select All' })}
                  <ShortcutKbd className="ml-auto" commandId="terminal.selectAll" />
                </ContextMenuItem>
              </ContextMenuGroup>
              <ContextMenuSeparator />
              <ContextMenuGroup>
                <ContextMenuItem
                  onSelect={() => {
                    setTitleDraft(tab.customTitle ?? tab.title);
                    setTitleDialogOpen(true);
                  }}
                >
                  <HugeiconsIcon icon={PencilEdit01Icon} />
                  {t('terminal.setTitle', { defaultValue: 'Set Title' })}
                </ContextMenuItem>
                <ContextMenuItem
                  onSelect={() => {
                    const recovered = beginErrorOperation('clear');
                    void clearRef
                      .current()
                      .then(recovered.succeed)
                      .catch((reason) =>
                        recovered.fail(
                          userErrorMessage(reason, 'workspaceErrors.terminalClearFailed'),
                        ),
                      );
                  }}
                >
                  <HugeiconsIcon icon={EraserIcon} />
                  {t('terminal.clearScreen', { defaultValue: 'Clear Screen' })}
                </ContextMenuItem>
              </ContextMenuGroup>
            </>
          )}
        </ContextMenuContent>
      </ContextMenu>

      <Dialog open={titleDialogOpen} onOpenChange={setTitleDialogOpen}>
        <DialogContent showCloseButton={false}>
          <form
            onSubmit={(event) => {
              event.preventDefault();
              const title = titleDraft.trim();
              if (!title) return;
              void onTitleChange(tab.id, title).then(() => setTitleDialogOpen(false));
            }}
          >
            <DialogHeader>
              <DialogTitle>
                {t('terminal.setTitle', { defaultValue: 'Set Terminal Title' })}
              </DialogTitle>
              <DialogDescription>
                {t('terminal.setTitleDescription', {
                  defaultValue: 'Choose the title shown on this Terminal tab.',
                })}
              </DialogDescription>
            </DialogHeader>
            <FieldGroup className="py-4">
              <Field>
                <FieldLabel htmlFor={`terminal-title-${tab.id}`}>
                  {t('terminal.title', { defaultValue: 'Title' })}
                </FieldLabel>
                <Input
                  id={`terminal-title-${tab.id}`}
                  autoFocus
                  value={titleDraft}
                  maxLength={128}
                  onChange={(event) => setTitleDraft(event.target.value)}
                />
              </Field>
            </FieldGroup>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setTitleDialogOpen(false)}>
                {t('common.cancel')}
              </Button>
              <Button type="submit" disabled={!titleDraft.trim()}>
                {t('common.save', { defaultValue: 'Save' })}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </>
  );
}
