import { userErrorMessage } from '../../user-error-message';
import { useShortcutHandler, type ShortcutContext } from '../shortcuts/shortcut-dispatch';
import {
  ArrowLeft02Icon,
  ArrowRight02Icon,
  Camera01Icon,
  Cancel01Icon,
  ComputerIcon,
  CookieIcon,
  CursorPointer01Icon,
  Delete02Icon,
  Folder01Icon,
  Globe02Icon,
  IncognitoIcon,
  LinkSquare01Icon,
  Moon02Icon,
  MoreVerticalIcon,
  PictureInPictureIcon,
  Radio01Icon,
  Refresh01Icon,
  ReloadIcon,
  Search01Icon,
  SearchAreaIcon,
  SmartPhone01Icon,
  SourceCodeIcon,
  Sun03Icon,
  Tablet01Icon,
  TabletSmartphoneIcon,
  Tick02Icon,
  UserCircleIcon,
  ZoomInAreaIcon,
  ZoomOutAreaIcon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { DeviceRotateIcon, WindowAttachIcon, WindowDetachIcon } from '../../components/app-icons';
import type {
  BrowserAnnotation,
  BrowserLocalServer,
  BrowserRecentEntry,
  BrowserTab,
} from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@hearth/ui/components/dropdown-menu';
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from '@hearth/ui/components/empty';
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from '@hearth/ui/components/input-group';
import { Spinner } from '@hearth/ui/components/spinner';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { cn } from '@hearth/ui/lib/utils';
import { memo, useCallback, useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from '@hearth/ui/components/sonner';
import { useAppStore } from '../../store/app-store';
import { floatingBrowserReturnTabId, useBrowserWorkspaceState } from './browser-workspace-state';
import { useBrowserRestoredFrame } from './use-browser-restored-frame';
import { replaceBrowserAnnotationInChatDraft } from './browser-annotation-chat-draft';
import { ContentFindBar } from '../shortcuts/content-find-bar';

const ZOOM_STEP = 0.1;
const NAVIGATION_METADATA_DELAY_MS = 250;
const BROWSER_ANNOTATION_THEME_PROPERTIES = [
  '--accent',
  '--accent-foreground',
  '--background',
  '--border',
  '--foreground',
  '--input',
  '--muted',
  '--muted-foreground',
  '--popover',
  '--popover-foreground',
  '--primary',
  '--primary-foreground',
  '--primary-hover',
  '--ring',
  '--ui-font-family',
  '--ui-font-size',
] as const;

/** Copies the semantic Hearth tokens required by the isolated Browser annotation surface. */
export function readBrowserAnnotationTheme(
  styles: Pick<CSSStyleDeclaration, 'getPropertyValue'>,
): Record<string, string> {
  return Object.fromEntries(
    BROWSER_ANNOTATION_THEME_PROPERTIES.flatMap((name) => {
      const value = styles.getPropertyValue(name).trim().slice(0, 4096);
      return value ? [[name, value]] : [];
    }),
  );
}

/** Converts address-bar input into an allowed browser URL or a web search. */
export function resolveBrowserAddress(input: string): string {
  const value = input.trim();
  if (!value) return 'about:blank';
  if (value === 'about:blank') return value;
  if (/^https?:\/\//i.test(value)) return value;
  if (/^(?:localhost|127\.0\.0\.1|\[::1\])(?::\d+)?(?:\/.*)?$/i.test(value))
    return `http://${value}`;
  if (/^[\w.-]+(?::\d+)?(?:\/.*)?$/.test(value)) return `https://${value}`;
  return `https://www.google.com/search?q=${encodeURIComponent(value)}`;
}

/** Keeps guest storage isolated while allowing explicit durable profiles. */
export function browserPartition(tab: BrowserTab): string {
  if (tab.profileId === 'private') return `hearth-browser-private-${tab.id}`;
  if (tab.profileId === 'workspace') return `persist:hearth-browser-workspace-${tab.workspaceId}`;
  return 'persist:hearth-browser-default';
}

/** Selects the first bounded HTTP favicon URL and resolves relative candidates against the page. */
export function selectBrowserFaviconUrl(
  candidates: readonly string[],
  pageUrl: string,
): string | undefined {
  for (const candidate of candidates.slice(0, 16)) {
    try {
      const url = new URL(candidate, pageUrl);
      if (
        (url.protocol === 'http:' || url.protocol === 'https:') &&
        !url.username &&
        !url.password &&
        url.href.length <= 4_096
      )
        return url.href;
    } catch {
      // Malformed page metadata is ignored in favor of the next candidate.
    }
  }
  return undefined;
}

/** Reads the guest ID only after Electron has attached a live Webview guest. */
export function readBrowserGuestId(
  webview: Pick<Electron.WebviewTag, 'getWebContentsId'> | null | undefined,
): number | undefined {
  if (!webview) return undefined;
  try {
    const webContentsId = webview.getWebContentsId();
    return Number.isInteger(webContentsId) && webContentsId > 0 ? webContentsId : undefined;
  } catch {
    // A newly mounted or recently destroyed Webview does not have a readable guest yet.
    return undefined;
  }
}

interface BrowserTabViewProps {
  tab: BrowserTab;
  visible: boolean;
  recentEntries: readonly BrowserRecentEntry[];
}

/** Compares local server snapshots without replacing stable React state. */
export function browserLocalServersEqual(
  left: readonly BrowserLocalServer[],
  right: readonly BrowserLocalServer[],
): boolean {
  return (
    left.length === right.length &&
    left.every((server, index) => {
      const other = right[index];
      return (
        other !== undefined &&
        server.host === other.host &&
        server.port === other.port &&
        server.url === other.url &&
        server.pid === other.pid &&
        server.processName === other.processName
      );
    })
  );
}

/** Hosts one isolated Chromium guest with compact navigation and inspection controls. */
function BrowserTabViewComponent({ tab, visible, recentEntries }: BrowserTabViewProps) {
  const { t, i18n } = useTranslation();
  const webviewRef = useRef<Electron.WebviewTag>(null);
  const addressRef = useRef<HTMLInputElement>(null);
  const guestSourceRef = useRef<{ partition: string; src: string } | undefined>(undefined);
  const latestUrlRef = useRef(tab.url);
  const zoomRef = useRef(tab.zoom);
  const colorSchemeRef = useRef(tab.colorScheme);
  const loadFailedRef = useRef(false);
  const registrationRef = useRef<{ webContentsId: number; promise: Promise<void> } | undefined>(
    undefined,
  );
  const appliedZoomRef = useRef<{ webContentsId: number; value: number } | undefined>(undefined);
  const appliedColorSchemeRef = useRef<
    { webContentsId: number; value: BrowserTab['colorScheme'] } | undefined
  >(undefined);
  const pendingMetadataRef = useRef<
    { url: string; title?: string; faviconUrl?: string } | undefined
  >(undefined);
  const metadataTimerRef = useRef<number | undefined>(undefined);
  // The request generation prevents a cancelled picker from clearing a newer active session.
  const pickerRequestRef = useRef(0);
  const pickingRef = useRef(false);
  const deletedAnnotationIdsRef = useRef(new Set<string>());
  const startedEditRef = useRef<string | null>(null);
  const updateBrowserTab = useAppStore((state) => state.updateBrowserTab);
  const removeBrowserRecentEntry = useAppStore((state) => state.removeBrowserRecentEntry);
  const [displayUrl, setDisplayUrl] = useState(tab.url);
  const [address, setAddress] = useState(tab.url === 'about:blank' ? '' : tab.url);
  const acceptsShortcut = (context: ShortcutContext) => visible && context.tabId === tab.id;
  useShortcutHandler('browser.find', (context) => {
    if (!acceptsShortcut(context)) return false;
    setFindOpen(true);
    return true;
  });
  useShortcutHandler('browser.address', (context) => {
    if (!acceptsShortcut(context)) return false;
    addressRef.current?.focus();
    addressRef.current?.select();
    return true;
  });
  useShortcutHandler('browser.reload', (context) => {
    if (!acceptsShortcut(context)) return false;
    void runCommand({ tabId: tab.id, action: 'reload' });
    return true;
  });
  useShortcutHandler('browser.hardReload', (context) => {
    if (!acceptsShortcut(context)) return false;
    void runCommand({ tabId: tab.id, action: 'hard-reload' });
    return true;
  });
  useShortcutHandler('browser.back', (context) => {
    if (!acceptsShortcut(context)) return false;
    void runCommand({ tabId: tab.id, action: 'back' });
    return true;
  });
  useShortcutHandler('browser.forward', (context) => {
    if (!acceptsShortcut(context)) return false;
    void runCommand({ tabId: tab.id, action: 'forward' });
    return true;
  });
  useShortcutHandler('browser.zoomIn', (context) => {
    if (!acceptsShortcut(context)) return false;
    changeZoom(tab.zoom + ZOOM_STEP);
    return true;
  });
  useShortcutHandler('browser.zoomOut', (context) => {
    if (!acceptsShortcut(context)) return false;
    changeZoom(tab.zoom - ZOOM_STEP);
    return true;
  });
  useShortcutHandler('browser.zoomReset', (context) => {
    if (!acceptsShortcut(context)) return false;
    changeZoom(1);
    return true;
  });
  const [inputFocused, setInputFocused] = useState(false);
  const [loading, setLoading] = useState(false);
  const [guestReady, setGuestReady] = useState(false);
  const [canGoBack, setCanGoBack] = useState(false);
  const [canGoForward, setCanGoForward] = useState(false);
  const [picking, setPicking] = useState(false);
  const [nativePreview, setNativePreview] = useState(false);
  const [localServers, setLocalServers] = useState<BrowserLocalServer[]>([]);
  const [webviewGeneration, setWebviewGeneration] = useState(0);
  const [captureFlash, setCaptureFlash] = useState(false);
  const [captureCopied, setCaptureCopied] = useState(false);
  const [findOpen, setFindOpen] = useState(false);
  const [findQuery, setFindQuery] = useState('');
  const [findResult, setFindResult] = useState({ current: 0, total: 0 });
  const activeFindQueryRef = useRef('');
  const findRequestRef = useRef<number | undefined>(undefined);
  const captureCopiedTimer = useRef<number | undefined>(undefined);
  const captureRequestId = useRef(0);
  useEffect(
    () => () => {
      captureRequestId.current += 1;
      window.clearTimeout(captureCopiedTimer.current);
    },
    [],
  );
  const floating = useBrowserWorkspaceState(
    (state) => state.floatingByWorkspace[tab.workspaceId]?.tabId === tab.id,
  );
  const restoringFrame = useBrowserRestoredFrame({
    floating,
    visible,
    guestReady,
    tabId: tab.id,
    webviewRef,
  });
  const appearance = useAppStore((state) => state.appearance);
  const resolvedTheme = useAppStore((state) => state.resolvedTheme);
  const uiFontFamilies = useAppStore((state) => state.uiFontFamilies);
  const uiFontSize = useAppStore((state) => state.uiFontSize);
  useEffect(() => {
    const theme = readBrowserAnnotationTheme(getComputedStyle(document.documentElement));
    void window.hearth.browser.setAnnotationTheme(tab.id, theme).catch(() => {
      // A Guest may close while its annotation typography is being synchronized.
    });
  }, [tab.id, uiFontFamilies, uiFontSize, appearance, resolvedTheme]);
  const editRequest = useBrowserWorkspaceState(
    (state) => state.annotationEditByWorkspace[tab.workspaceId],
  );
  const hasWebview = tab.url !== 'about:blank';

  const stopFind = useCallback(() => {
    activeFindQueryRef.current = '';
    findRequestRef.current = undefined;
    setFindResult({ current: 0, total: 0 });
    try {
      webviewRef.current?.stopFindInPage('clearSelection');
    } catch {
      /* Guest may be closing. */
    }
  }, []);
  const closeFind = useCallback(() => {
    setFindOpen(false);
    stopFind();
  }, [stopFind]);
  const findMatch = useCallback(
    (forward: boolean) => {
      const webview = webviewRef.current;
      if (!webview || !findQuery || !guestReady) return;
      try {
        findRequestRef.current = webview.findInPage(findQuery, {
          forward,
          findNext: activeFindQueryRef.current === findQuery,
        });
        activeFindQueryRef.current = findQuery;
      } catch {
        stopFind();
      }
    },
    [findQuery, guestReady, stopFind],
  );

  useEffect(() => {
    if (!visible || !guestReady) {
      closeFind();
      return;
    }
    const webview = webviewRef.current;
    if (!webview) return;
    const onResult = (event: Electron.FoundInPageEvent) => {
      if (!findOpen || event.result.requestId !== findRequestRef.current) return;
      setFindResult({ current: event.result.activeMatchOrdinal, total: event.result.matches });
    };
    webview.addEventListener('found-in-page', onResult);
    return () => {
      webview.removeEventListener('found-in-page', onResult);
    };
  }, [closeFind, findOpen, guestReady, visible, webviewGeneration]);

  useEffect(() => {
    if (!findOpen || !findQuery || !guestReady) {
      stopFind();
      return;
    }
    const timer = window.setTimeout(() => {
      const webview = webviewRef.current;
      if (!webview) return;
      try {
        findRequestRef.current = webview.findInPage(findQuery, { findNext: false });
        activeFindQueryRef.current = findQuery;
      } catch {
        stopFind();
      }
    }, 150);
    return () => window.clearTimeout(timer);
  }, [findOpen, findQuery, guestReady, stopFind, webviewGeneration]);

  useEffect(
    () =>
      window.hearth.browser.onFindShortcut((event) => {
        if (
          event.tabId === tab.id &&
          visible &&
          readBrowserGuestId(webviewRef.current) === event.webContentsId
        )
          setFindOpen(true);
      }),
    [tab.id, visible],
  );

  useEffect(() => {
    if (!visible) closeFind();
  }, [closeFind, visible]);
  const [preparedNetwork, setPreparedNetwork] = useState<{ key: string; partition: string }>();
  const [networkError, setNetworkError] = useState('');
  const networkKey = `${tab.workspaceId}:${tab.id}:${tab.profileId}`;
  useEffect(() => {
    let active = true;
    setNetworkError('');
    void window.hearth.browser
      .prepareNetwork({ workspaceId: tab.workspaceId, tabId: tab.id, profileId: tab.profileId })
      .then((partition) => {
        if (active) setPreparedNetwork({ key: networkKey, partition });
      })
      .catch((error: Error) => {
        if (active) setNetworkError(userErrorMessage(error, 'userErrors.ssh'));
      });
    return () => {
      active = false;
    };
  }, [networkKey, tab.workspaceId, tab.id, tab.profileId, webviewGeneration]);
  const networkReady = preparedNetwork?.key === networkKey;
  const partition = networkReady ? preparedNetwork.partition : browserPartition(tab);
  const viewport = tab.viewport.mode === 'responsive' ? tab.viewport : undefined;
  zoomRef.current = tab.zoom;
  colorSchemeRef.current = tab.colorScheme;
  if (!hasWebview) guestSourceRef.current = undefined;
  else if (guestSourceRef.current?.partition !== partition)
    guestSourceRef.current = { partition, src: tab.url };

  const runCommand = useCallback(
    (command: Parameters<typeof window.hearth.browser.command>[0]) =>
      window.hearth.browser.command(command).catch((error) => {
        toast.error(t('browser.actionFailed'), {
          description: userErrorMessage(error),
        });
        return null;
      }),
    [t],
  );

  const flushNavigationMetadata = useCallback(() => {
    if (metadataTimerRef.current !== undefined) window.clearTimeout(metadataTimerRef.current);
    metadataTimerRef.current = undefined;
    const pending = pendingMetadataRef.current;
    pendingMetadataRef.current = undefined;
    if (!pending || latestUrlRef.current !== pending.url) return;
    void updateBrowserTab(tab.id, {
      ...(pending.title ? { title: pending.title } : {}),
      ...(pending.faviconUrl ? { faviconUrl: pending.faviconUrl } : {}),
    });
  }, [tab.id, updateBrowserTab]);

  const scheduleNavigationMetadata = useCallback(
    (url: string, patch: { title?: string; faviconUrl?: string }) => {
      if (latestUrlRef.current !== url) return;
      const current =
        pendingMetadataRef.current?.url === url ? pendingMetadataRef.current : { url };
      pendingMetadataRef.current = { ...current, ...patch };
      if (metadataTimerRef.current !== undefined) window.clearTimeout(metadataTimerRef.current);
      metadataTimerRef.current = window.setTimeout(
        flushNavigationMetadata,
        NAVIGATION_METADATA_DELAY_MS,
      );
    },
    [flushNavigationMetadata],
  );

  const persistNavigation = useCallback(
    (url: string) => {
      if (pendingMetadataRef.current?.url !== url) {
        if (metadataTimerRef.current !== undefined) window.clearTimeout(metadataTimerRef.current);
        metadataTimerRef.current = undefined;
        pendingMetadataRef.current = undefined;
      }
      latestUrlRef.current = url;
      setDisplayUrl(url);
      void updateBrowserTab(tab.id, { url });
    },
    [tab.id, updateBrowserTab],
  );

  useEffect(() => {
    latestUrlRef.current = tab.url;
    setDisplayUrl(tab.url);
  }, [tab.url]);

  useEffect(() => {
    registrationRef.current = undefined;
    appliedZoomRef.current = undefined;
    appliedColorSchemeRef.current = undefined;
    if (!hasWebview || !networkReady) return;
    const webview = webviewRef.current;
    if (!webview) return;
    let disposed = false;
    const syncHistory = (): void => {
      setCanGoBack(webview.canGoBack());
      setCanGoForward(webview.canGoForward());
    };
    const handleStart = (): void => {
      closeFind();
      if (metadataTimerRef.current !== undefined) window.clearTimeout(metadataTimerRef.current);
      metadataTimerRef.current = undefined;
      pendingMetadataRef.current = undefined;
      loadFailedRef.current = false;
      setLoading(true);
    };
    const handleStop = (): void => {
      setLoading(false);
      syncHistory();
      if (loadFailedRef.current) return;
      const url = webview.getURL() || 'about:blank';
      persistNavigation(url);
      const title = webview.getTitle().trim().slice(0, 512);
      if (title) scheduleNavigationMetadata(url, { title });
    };
    const handleNavigate = (): void => {
      closeFind();
      loadFailedRef.current = false;
      syncHistory();
      const url = webview.getURL();
      if (url) persistNavigation(url);
    };
    const handleTitle = (event: Electron.PageTitleUpdatedEvent): void => {
      const url = webview.getURL();
      const title = event.title.trim().slice(0, 512);
      if (url && title) scheduleNavigationMetadata(url, { title });
    };
    const handleFavicon = (event: Electron.PageFaviconUpdatedEvent): void => {
      const url = webview.getURL();
      const faviconUrl = selectBrowserFaviconUrl(event.favicons, url);
      if (url && faviconUrl) scheduleNavigationMetadata(url, { faviconUrl });
    };
    /** Registers the currently attached guest and restores tab-owned presentation state. */
    const ensureGuestRegistered = ():
      { promise: Promise<void>; newlyStarted: boolean } | undefined => {
      const webContentsId = readBrowserGuestId(webview);
      if (webContentsId === undefined) return undefined;
      const current = registrationRef.current;
      if (current?.webContentsId === webContentsId)
        return { promise: current.promise, newlyStarted: false };
      const zoom = zoomRef.current;
      const colorScheme = colorSchemeRef.current;
      const promise = window.hearth.browser
        .register({
          tabId: tab.id,
          workspaceId: tab.workspaceId,
          webContentsId,
          partition,
          zoom,
          colorScheme,
        })
        .then(() => {
          if (
            disposed ||
            webviewRef.current !== webview ||
            registrationRef.current?.webContentsId !== webContentsId
          )
            return;
          appliedZoomRef.current = { webContentsId, value: zoom };
          appliedColorSchemeRef.current = { webContentsId, value: colorScheme };
          setGuestReady(true);
        })
        .catch((error) => {
          if (registrationRef.current?.webContentsId === webContentsId)
            registrationRef.current = undefined;
          if (!disposed && webviewRef.current === webview) setGuestReady(false);
          throw error;
        });
      registrationRef.current = { webContentsId, promise };
      void promise.catch(() => undefined);
      return { promise, newlyStarted: true };
    };
    const registerGuest = (): void => {
      ensureGuestRegistered();
    };
    const handleDomReady = (): void => {
      const registration = ensureGuestRegistered();
      if (!registration || registration.newlyStarted) return;
      void registration.promise
        .then(() =>
          window.hearth.browser.command({
            tabId: tab.id,
            action: 'set-color-scheme',
            colorScheme: colorSchemeRef.current,
          }),
        )
        .then(() => {
          if (registrationRef.current?.promise === registration.promise) {
            const webContentsId = readBrowserGuestId(webview);
            if (webContentsId !== undefined)
              appliedColorSchemeRef.current = { webContentsId, value: colorSchemeRef.current };
          }
        })
        .catch(() => undefined);
    };
    const handleGuestGone = (): void => {
      if (disposed) return;
      setGuestReady(false);
      setLoading(false);
      guestSourceRef.current = { partition, src: latestUrlRef.current };
      setWebviewGeneration((generation) => generation + 1);
    };
    const handleFailure = (event: Electron.DidFailLoadEvent): void => {
      if (event.errorCode === -3 || !event.isMainFrame) return;
      const url = event.validatedURL || latestUrlRef.current;
      loadFailedRef.current = true;
      latestUrlRef.current = url;
      setDisplayUrl(url);
      setLoading(false);
      toast.error(t('browser.pageLoadFailed'), {
        description: userErrorMessage(event.errorDescription, 'userErrors.network'),
      });
    };
    webview.addEventListener('did-start-loading', handleStart);
    webview.addEventListener('did-stop-loading', handleStop);
    webview.addEventListener('did-navigate', handleNavigate);
    webview.addEventListener('did-navigate-in-page', handleNavigate);
    webview.addEventListener('page-title-updated', handleTitle);
    webview.addEventListener('page-favicon-updated', handleFavicon);
    webview.addEventListener('did-fail-load', handleFailure);
    webview.addEventListener('did-attach', registerGuest);
    webview.addEventListener('dom-ready', handleDomReady);
    webview.addEventListener('render-process-gone', handleGuestGone);
    registerGuest();
    return () => {
      disposed = true;
      webview.removeEventListener('did-start-loading', handleStart);
      webview.removeEventListener('did-stop-loading', handleStop);
      webview.removeEventListener('did-navigate', handleNavigate);
      webview.removeEventListener('did-navigate-in-page', handleNavigate);
      webview.removeEventListener('page-title-updated', handleTitle);
      webview.removeEventListener('page-favicon-updated', handleFavicon);
      webview.removeEventListener('did-fail-load', handleFailure);
      webview.removeEventListener('did-attach', registerGuest);
      webview.removeEventListener('dom-ready', handleDomReady);
      webview.removeEventListener('render-process-gone', handleGuestGone);
      flushNavigationMetadata();
    };
  }, [
    flushNavigationMetadata,
    hasWebview,
    networkReady,
    partition,
    persistNavigation,
    scheduleNavigationMetadata,
    t,
    tab.id,
    tab.workspaceId,
    webviewGeneration,
  ]);

  useEffect(() => {
    setGuestReady(false);
    setLoading(false);
    setCanGoBack(false);
    setCanGoForward(false);
  }, [hasWebview, partition]);

  useEffect(
    () => () => {
      pickerRequestRef.current += 1;
      pickingRef.current = false;
      void window.hearth.browser.cancelPickElement(tab.id).catch(() => undefined);
    },
    [tab.id],
  );

  useEffect(
    () =>
      window.hearth.browser.onAnnotationSaved(({ tabId, result }) => {
        if (tabId !== tab.id || !pickingRef.current) return;
        if (deletedAnnotationIdsRef.current.has(result.annotation.id)) return;
        const state = useBrowserWorkspaceState.getState();
        const edit = state.annotationEditByWorkspace[tab.workspaceId];
        if (edit?.tabId === tab.id && startedEditRef.current === edit.id) {
          state.clearAnnotationEdit(tab.workspaceId, edit.id);
          void window.hearth.browser.cancelPickElement(tab.id).catch(() => undefined);
          void replaceBrowserAnnotationInChatDraft(edit.threadId, edit.contextId, result.annotation)
            .then(() => {
              if (result.screenshotFailed) toast.error(t('browser.annotationScreenshotFailed'));
            })
            .catch((error) => {
              if (error instanceof Error && error.message === 'CHAT_IMAGE_LIMIT') {
                toast.error(t('chatComposer.imageLimit'));
                return;
              }
              toast.error(t('browser.annotationEditUnavailable'), {
                description: userErrorMessage(error),
              });
            });
          return;
        }
        const before = state.pendingByWorkspace[tab.workspaceId] ?? [];
        state.addPending({
          id: result.annotation.id,
          workspaceId: tab.workspaceId,
          tabId: tab.id,
          tabTitle: tab.title,
          annotation: result.annotation,
        });
        const retained = new Set(
          useBrowserWorkspaceState
            .getState()
            .pendingByWorkspace[tab.workspaceId]?.map(({ id }) => id),
        );
        for (const entry of before)
          if (entry.tabId === tab.id && !retained.has(entry.id))
            void window.hearth.browser.removeAnnotationMarker(tab.id, entry.id);
        if (result.screenshotFailed) toast.error(t('browser.annotationScreenshotFailed'));
      }),
    [t, tab.id, tab.title, tab.workspaceId],
  );

  useEffect(
    () =>
      window.hearth.browser.onAnnotationDeleted(({ tabId, annotationId }) => {
        if (tabId !== tab.id) return;
        deletedAnnotationIdsRef.current.add(annotationId);
        useBrowserWorkspaceState.getState().removePending(tab.workspaceId, annotationId);
      }),
    [tab.id, tab.workspaceId],
  );

  useEffect(() => {
    if (visible || !pickingRef.current) return;
    pickerRequestRef.current += 1;
    pickingRef.current = false;
    setPicking(false);
    void window.hearth.browser.cancelPickElement(tab.id).catch(() => undefined);
  }, [tab.id, visible]);

  useEffect(() => {
    if (!guestReady) return;
    const webContentsId = readBrowserGuestId(webviewRef.current);
    if (
      webContentsId === undefined ||
      (appliedZoomRef.current?.webContentsId === webContentsId &&
        appliedZoomRef.current.value === tab.zoom)
    )
      return;
    void window.hearth.browser
      .command({ tabId: tab.id, action: 'set-zoom', zoom: tab.zoom })
      .then(() => {
        if (readBrowserGuestId(webviewRef.current) === webContentsId)
          appliedZoomRef.current = { webContentsId, value: tab.zoom };
      })
      .catch(() => undefined);
  }, [guestReady, runCommand, tab.id, tab.zoom]);

  useEffect(() => {
    if (!guestReady) return;
    const webContentsId = readBrowserGuestId(webviewRef.current);
    if (
      webContentsId === undefined ||
      (appliedColorSchemeRef.current?.webContentsId === webContentsId &&
        appliedColorSchemeRef.current.value === tab.colorScheme)
    )
      return;
    void window.hearth.browser
      .command({ tabId: tab.id, action: 'set-color-scheme', colorScheme: tab.colorScheme })
      .then(() => {
        if (readBrowserGuestId(webviewRef.current) === webContentsId)
          appliedColorSchemeRef.current = { webContentsId, value: tab.colorScheme };
      })
      .catch(() => undefined);
  }, [guestReady, tab.colorScheme, tab.id]);

  useEffect(() => {
    if (hasWebview || !visible) return;
    let cancelled = false;
    let inFlight = false;
    const refresh = (): void => {
      if (inFlight) return;
      inFlight = true;
      void window.hearth.browser
        .listLocalServers(tab.workspaceId)
        .then((servers) => {
          if (!cancelled)
            setLocalServers((current) =>
              browserLocalServersEqual(current, servers) ? current : servers,
            );
        })
        .catch(() => {
          if (!cancelled) setLocalServers((current) => (current.length === 0 ? current : []));
        })
        .finally(() => {
          inFlight = false;
        });
    };
    refresh();
    const timer = window.setInterval(refresh, 3_000);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [hasWebview, tab.workspaceId, visible]);

  const navigate = (raw = address): void => {
    const url = resolveBrowserAddress(raw);
    latestUrlRef.current = url;
    setDisplayUrl(url);
    setAddress(url === 'about:blank' ? '' : url);
    if (guestReady) void runCommand({ tabId: tab.id, action: 'navigate', url });
    else void updateBrowserTab(tab.id, { url });
    addressRef.current?.blur();
  };

  const changeZoom = (next: number): void => {
    void updateBrowserTab(tab.id, {
      zoom: Math.min(5, Math.max(0.25, Math.round(next * 10) / 10)),
    });
  };

  const pickElement = (initialAnnotation?: Omit<BrowserAnnotation, 'screenshot'>): void => {
    if (!guestReady) return;
    if (pickingRef.current) {
      void window.hearth.browser.cancelPickElement(tab.id).catch((error) => {
        toast.error(t('browser.elementPickerFailed'), {
          description: userErrorMessage(error),
        });
      });
      return;
    }
    const requestId = pickerRequestRef.current + 1;
    const editId = initialAnnotation
      ? useBrowserWorkspaceState.getState().annotationEditByWorkspace[tab.workspaceId]?.id
      : undefined;
    pickerRequestRef.current = requestId;
    pickingRef.current = true;
    const theme = readBrowserAnnotationTheme(getComputedStyle(document.documentElement));
    setPicking(true);
    void window.hearth.browser
      .pickElement({
        tabId: tab.id,
        locale: i18n.resolvedLanguage?.startsWith('zh') ? 'zh-CN' : 'en',
        theme,
        ...(initialAnnotation ? { initialAnnotation } : {}),
      })
      .catch((error) =>
        toast.error(t('browser.elementPickerFailed'), {
          description: userErrorMessage(error),
        }),
      )
      .finally(() => {
        if (editId)
          useBrowserWorkspaceState.getState().clearAnnotationEdit(tab.workspaceId, editId);
        if (pickerRequestRef.current !== requestId) return;
        pickingRef.current = false;
        setPicking(false);
      });
  };

  useEffect(() => {
    if (!editRequest || editRequest.tabId !== tab.id || !visible || !guestReady) return;
    if (startedEditRef.current === editRequest.id) return;
    if (pickingRef.current) {
      void window.hearth.browser.cancelPickElement(tab.id).catch(() => undefined);
      return;
    }
    startedEditRef.current = editRequest.id;
    pickElement(editRequest.annotation);
  }, [editRequest, guestReady, picking, tab.id, visible]);

  const capture = (): void => {
    if (!guestReady) return;
    const requestId = ++captureRequestId.current;
    setCaptureCopied(false);
    window.clearTimeout(captureCopiedTimer.current);
    setCaptureFlash(true);
    window.setTimeout(() => setCaptureFlash(false), 180);
    void window.hearth.browser
      .capture(tab.id, { persist: true, copyToClipboard: true })
      .then((artifact) => {
        if (requestId !== captureRequestId.current) return;
        useBrowserWorkspaceState.getState().showScreenshot(tab.workspaceId, {
          id: crypto.randomUUID(),
          dataUrl: artifact.dataUrl,
          createdAt: artifact.createdAt,
        });
        if (artifact.clipboardCopied) {
          setCaptureCopied(true);
          window.clearTimeout(captureCopiedTimer.current);
          captureCopiedTimer.current = window.setTimeout(() => setCaptureCopied(false), 1600);
        } else toast.error(t('browser.screenshotCopyFailed'));
      })
      .catch((error) => {
        if (requestId !== captureRequestId.current) return;
        toast.error(t('browser.screenshotFailed'), {
          description: userErrorMessage(error),
        });
      });
  };

  return (
    <div
      data-workspace-tab-anchor={tab.id}
      data-browser-shortcut-surface
      className="relative flex h-full min-h-0 min-w-0 flex-1 flex-col bg-background"
    >
      {captureFlash ? (
        <div
          aria-hidden="true"
          className="pointer-events-none absolute inset-0 z-50 animate-pulse bg-white/55"
        />
      ) : null}
      {!floating ? (
        <form
          className="flex h-10 shrink-0 items-center gap-1 border-b border-edge bg-background px-2"
          onSubmit={(event) => {
            event.preventDefault();
            navigate();
          }}
        >
          <div
            className="flex items-center gap-0.5"
            role="group"
            aria-label={t('browser.navigation')}
          >
            <BrowserAction
              label={t('browser.back')}
              disabled={!canGoBack}
              onClick={() => void runCommand({ tabId: tab.id, action: 'back' })}
              icon={ArrowLeft02Icon}
            />
            <BrowserAction
              label={t('browser.forward')}
              disabled={!canGoForward}
              onClick={() => void runCommand({ tabId: tab.id, action: 'forward' })}
              icon={ArrowRight02Icon}
            />
            <BrowserAction
              label={loading ? t('browser.stop') : t('browser.refresh')}
              disabled={!guestReady}
              loading={loading}
              onClick={() =>
                void runCommand({ tabId: tab.id, action: loading ? 'stop' : 'reload' })
              }
              icon={Refresh01Icon}
            />
          </div>
          <InputGroup className="group/address h-7 flex-1 bg-well">
            <InputGroupInput
              ref={addressRef}
              value={inputFocused ? address : displayUrl === 'about:blank' ? '' : displayUrl}
              onChange={(event) => setAddress(event.target.value)}
              onFocus={() => {
                setAddress(displayUrl === 'about:blank' ? '' : displayUrl);
                setInputFocused(true);
                queueMicrotask(() => addressRef.current?.select());
              }}
              onBlur={() => setInputFocused(false)}
              onKeyDown={(event) => {
                if (event.key === 'Escape') {
                  setAddress(displayUrl === 'about:blank' ? '' : displayUrl);
                  addressRef.current?.blur();
                }
              }}
              placeholder={t('browser.addressPlaceholder')}
              aria-label={t('browser.address')}
              spellCheck={false}
              className={cn(hasWebview && !inputFocused && 'group-hover/address:pr-8')}
            />
            {hasWebview && !inputFocused ? (
              <InputGroupAddon
                align="inline-end"
                className="pointer-events-none absolute inset-y-0 right-0 opacity-0 transition-opacity group-hover/address:pointer-events-auto group-hover/address:opacity-100"
              >
                <Tooltip>
                  <TooltipTrigger asChild>
                    <InputGroupButton
                      size="icon-xs"
                      aria-label={t('browser.openInSystemBrowser')}
                      onClick={() => void window.hearth.openExternal(displayUrl)}
                    >
                      <HugeiconsIcon icon={LinkSquare01Icon} />
                    </InputGroupButton>
                  </TooltipTrigger>
                  <TooltipContent>{t('browser.openInSystemBrowser')}</TooltipContent>
                </Tooltip>
              </InputGroupAddon>
            ) : null}
          </InputGroup>
          <BrowserAction
            label={t('editor.find')}
            disabled={!guestReady}
            onClick={() => setFindOpen(true)}
            icon={Search01Icon}
          />
          <BrowserAction
            label={picking ? t('browser.cancelPicker') : t('browser.pickElement')}
            disabled={!guestReady}
            pressed={picking}
            onClick={() => pickElement()}
            icon={CursorPointer01Icon}
          />
          <BrowserAction
            label={t('browser.captureScreenshot')}
            disabled={!guestReady}
            onClick={capture}
            icon={Camera01Icon}
            success={captureCopied}
          />
          <BrowserAction
            label={floating ? t('browser.closeFloatingPreview') : t('browser.floatPreview')}
            disabled={!guestReady}
            pressed={floating}
            onClick={() => {
              const browser = useBrowserWorkspaceState.getState();
              if (floating) {
                browser.closeFloating(tab.workspaceId);
                return;
              }
              const app = useAppStore.getState();
              const session = app.workspaceSession;
              const returnTabId =
                session?.workspaceId === tab.workspaceId
                  ? floatingBrowserReturnTabId(session, tab.id)
                  : undefined;
              browser.openFloating(tab.workspaceId, tab.id);
              if (returnTabId) void app.activateTab(returnTabId);
            }}
            icon={PictureInPictureIcon}
          />
          <BrowserMoreMenu
            tab={tab}
            disabled={!guestReady}
            nativePreview={nativePreview}
            onCommand={runCommand}
            onNativePreview={() =>
              void window.hearth.browser
                .togglePreview(tab.id)
                .then(setNativePreview)
                .catch(() => undefined)
            }
            onZoom={changeZoom}
            onUpdate={(patch) => void updateBrowserTab(tab.id, patch)}
          />
        </form>
      ) : null}
      {viewport && !floating ? (
        <BrowserDeviceToolbar
          viewport={viewport}
          onChange={(width, height) =>
            void updateBrowserTab(tab.id, { viewport: { mode: 'responsive', width, height } })
          }
        />
      ) : null}
      <ContentFindBar
        open={findOpen}
        query={findQuery}
        current={findResult.current}
        total={findResult.total}
        onQueryChange={setFindQuery}
        onNext={() => findMatch(true)}
        onPrevious={() => findMatch(false)}
        onClose={closeFind}
        className={floating ? undefined : 'top-12'}
      />
      <div
        className={cn(
          'app-scrollbar flex min-h-0 flex-1 justify-center overflow-auto',
          viewport && !floating && 'bg-sunken p-4',
        )}
      >
        {!hasWebview ? (
          <BrowserEmptyState
            address={address}
            servers={localServers}
            recentEntries={recentEntries}
            onAddress={setAddress}
            onOpen={navigate}
            onRemoveRecent={(url) => void removeBrowserRecentEntry(url)}
          />
        ) : !networkReady ? (
          <div className="flex min-h-0 flex-1 items-center justify-center p-4 text-muted-foreground">
            {networkError || t('ssh.status.connecting')}
          </div>
        ) : (
          <webview
            data-browser-restoring-frame={restoringFrame ? '' : undefined}
            key={`${partition}:${webviewGeneration}`}
            ref={webviewRef}
            src={guestSourceRef.current?.src ?? tab.url}
            partition={partition}
            className="min-h-0 bg-white shadow-raised"
            style={
              floating
                ? { width: '100%', height: '100%' }
                : viewport
                  ? { width: viewport.width, minHeight: viewport.height, height: viewport.height }
                  : { width: '100%', height: '100%' }
            }
          />
        )}
      </div>
    </div>
  );
}

export const BrowserTabView = memo(BrowserTabViewComponent);
BrowserTabView.displayName = 'BrowserTabView';

function BrowserDeviceToolbar({
  viewport,
  onChange,
}: {
  viewport: Extract<BrowserTab['viewport'], { mode: 'responsive' }>;
  onChange: (width: number, height: number) => void;
}) {
  const { t } = useTranslation();
  const updateDimension = (dimension: 'width' | 'height', raw: string): void => {
    const value = Number.parseInt(raw, 10);
    if (!Number.isInteger(value)) return;
    const width = dimension === 'width' ? Math.min(3_840, Math.max(320, value)) : viewport.width;
    const height = dimension === 'height' ? Math.min(2_160, Math.max(240, value)) : viewport.height;
    onChange(width, height);
  };
  return (
    <div className="flex h-9 shrink-0 items-center justify-center gap-1.5 border-b border-edge bg-well px-2">
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button type="button" variant="ghost" size="xs">
            {t('browser.responsive')}
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="center">
          <DropdownMenuGroup>
            <DropdownMenuItem onSelect={() => onChange(390, 844)}>
              <HugeiconsIcon icon={SmartPhone01Icon} />
              {t('browser.mobile')} · 390 × 844
            </DropdownMenuItem>
            <DropdownMenuItem onSelect={() => onChange(768, 1024)}>
              <HugeiconsIcon icon={Tablet01Icon} />
              {t('browser.tablet')} · 768 × 1024
            </DropdownMenuItem>
            <DropdownMenuItem onSelect={() => onChange(1440, 900)}>
              <HugeiconsIcon icon={ComputerIcon} />
              {t('browser.desktop')} · 1440 × 900
            </DropdownMenuItem>
          </DropdownMenuGroup>
        </DropdownMenuContent>
      </DropdownMenu>
      <InputGroup className="h-7 w-20">
        <InputGroupInput
          type="number"
          min={320}
          max={3840}
          value={viewport.width}
          aria-label={t('browser.viewportWidth')}
          onChange={(event) => updateDimension('width', event.target.value)}
          className="text-center text-xs tabular-nums"
        />
      </InputGroup>
      <span className="text-xs text-muted-foreground">×</span>
      <InputGroup className="h-7 w-20">
        <InputGroupInput
          type="number"
          min={240}
          max={2160}
          value={viewport.height}
          aria-label={t('browser.viewportHeight')}
          onChange={(event) => updateDimension('height', event.target.value)}
          className="text-center text-xs tabular-nums"
        />
      </InputGroup>
      <Tooltip>
        <TooltipTrigger asChild>
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-label={t('browser.rotateViewport')}
            onClick={() =>
              onChange(
                Math.min(3_840, Math.max(320, viewport.height)),
                Math.min(2_160, Math.max(240, viewport.width)),
              )
            }
          >
            <HugeiconsIcon icon={DeviceRotateIcon} />
          </Button>
        </TooltipTrigger>
        <TooltipContent>{t('browser.rotateViewport')}</TooltipContent>
      </Tooltip>
    </div>
  );
}

function BrowserAction({
  label,
  disabled,
  loading,
  pressed,
  onClick,
  icon,
  success,
}: {
  label: string;
  disabled?: boolean;
  loading?: boolean;
  pressed?: boolean;
  onClick: () => void;
  icon: typeof ArrowLeft02Icon;
  success?: boolean;
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button
          type="button"
          variant={pressed ? 'secondary' : 'ghost'}
          size="icon-sm"
          disabled={disabled}
          aria-label={label}
          aria-pressed={pressed}
          onClick={onClick}
        >
          {loading ? (
            <Spinner />
          ) : (
            <HugeiconsIcon
              icon={success ? Tick02Icon : icon}
              className={success ? 'text-emerald-600 dark:text-emerald-400' : undefined}
            />
          )}
        </Button>
      </TooltipTrigger>
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  );
}

function BrowserMoreMenu({
  tab,
  disabled,
  nativePreview,
  onCommand,
  onNativePreview,
  onZoom,
  onUpdate,
}: {
  tab: BrowserTab;
  disabled: boolean;
  nativePreview: boolean;
  onCommand: (command: Parameters<typeof window.hearth.browser.command>[0]) => Promise<null>;
  onNativePreview: () => void;
  onZoom: (zoom: number) => void;
  onUpdate: (patch: Partial<Pick<BrowserTab, 'profileId' | 'viewport' | 'colorScheme'>>) => void;
}) {
  const { t } = useTranslation();
  const command = (
    action: 'hard-reload' | 'open-devtools' | 'clear-cookies' | 'clear-cache',
  ): void => {
    void onCommand({ tabId: tab.id, action });
  };
  const profileLabel =
    tab.profileId === 'workspace'
      ? t('browser.profileWorkspace')
      : tab.profileId === 'private'
        ? t('browser.profilePrivate')
        : t('browser.profileDefault');
  return (
    <DropdownMenu>
      <Tooltip>
        <TooltipTrigger asChild>
          <DropdownMenuTrigger asChild>
            <Button type="button" variant="ghost" size="icon-sm" aria-label={t('browser.more')}>
              <HugeiconsIcon icon={MoreVerticalIcon} />
            </Button>
          </DropdownMenuTrigger>
        </TooltipTrigger>
        <TooltipContent>{t('browser.more')}</TooltipContent>
      </Tooltip>
      <DropdownMenuContent align="end" className="w-60">
        <DropdownMenuGroup>
          <DropdownMenuItem disabled={disabled} onSelect={() => command('hard-reload')}>
            <HugeiconsIcon icon={ReloadIcon} />
            {t('browser.hardReload')}
          </DropdownMenuItem>
          <DropdownMenuItem disabled={disabled} onSelect={() => command('open-devtools')}>
            <HugeiconsIcon icon={SourceCodeIcon} />
            {t('browser.openDevTools')}
          </DropdownMenuItem>
          <DropdownMenuItem disabled={disabled} onSelect={onNativePreview}>
            <HugeiconsIcon icon={nativePreview ? WindowAttachIcon : WindowDetachIcon} />
            {nativePreview ? t('browser.closeSeparatePreview') : t('browser.openSeparatePreview')}
          </DropdownMenuItem>
          <DropdownMenuItem
            disabled={disabled}
            onSelect={() =>
              onUpdate({
                viewport:
                  tab.viewport.mode === 'fill'
                    ? { mode: 'responsive', width: 390, height: 844 }
                    : { mode: 'fill' },
              })
            }
          >
            <HugeiconsIcon icon={TabletSmartphoneIcon} />
            {tab.viewport.mode === 'fill'
              ? t('browser.showDeviceToolbar')
              : t('browser.hideDeviceToolbar')}
          </DropdownMenuItem>
        </DropdownMenuGroup>
        <DropdownMenuSub>
          <DropdownMenuSubTrigger>
            <HugeiconsIcon icon={Sun03Icon} />
            {t('browser.appearance')}
          </DropdownMenuSubTrigger>
          <DropdownMenuSubContent>
            <DropdownMenuRadioGroup
              value={tab.colorScheme}
              onValueChange={(value) =>
                onUpdate({ colorScheme: value as BrowserTab['colorScheme'] })
              }
            >
              <DropdownMenuRadioItem value="system">
                <HugeiconsIcon icon={ComputerIcon} />
                {t('browser.system')}
              </DropdownMenuRadioItem>
              <DropdownMenuRadioItem value="light">
                <HugeiconsIcon icon={Sun03Icon} />
                {t('browser.light')}
              </DropdownMenuRadioItem>
              <DropdownMenuRadioItem value="dark">
                <HugeiconsIcon icon={Moon02Icon} />
                {t('browser.dark')}
              </DropdownMenuRadioItem>
            </DropdownMenuRadioGroup>
          </DropdownMenuSubContent>
        </DropdownMenuSub>
        <DropdownMenuSub>
          <DropdownMenuSubTrigger>
            <HugeiconsIcon icon={UserCircleIcon} />
            {t('browser.profile')}
          </DropdownMenuSubTrigger>
          <DropdownMenuSubContent>
            <DropdownMenuRadioGroup
              value={tab.profileId}
              onValueChange={(profileId) => onUpdate({ profileId })}
            >
              <DropdownMenuRadioItem value="default">
                <HugeiconsIcon icon={UserCircleIcon} />
                {t('browser.profileDefault')}
              </DropdownMenuRadioItem>
              <DropdownMenuRadioItem value="workspace">
                <HugeiconsIcon icon={Folder01Icon} />
                {t('browser.profileWorkspace')}
              </DropdownMenuRadioItem>
              <DropdownMenuRadioItem value="private">
                <HugeiconsIcon icon={IncognitoIcon} />
                {t('browser.profilePrivate')}
              </DropdownMenuRadioItem>
            </DropdownMenuRadioGroup>
          </DropdownMenuSubContent>
        </DropdownMenuSub>
        <DropdownMenuSeparator />
        <DropdownMenuItem
          disabled={disabled}
          onSelect={(event) => event.preventDefault()}
          className="justify-between"
        >
          <span className="flex items-center gap-2">
            <HugeiconsIcon icon={SearchAreaIcon} />
            {t('browser.zoom')}
          </span>
          <span className="flex items-center gap-1">
            <Button
              variant="outline"
              size="icon-xs"
              onClick={(event) => {
                event.stopPropagation();
                onZoom(tab.zoom - ZOOM_STEP);
              }}
              aria-label={t('browser.zoomOut')}
            >
              <HugeiconsIcon icon={ZoomOutAreaIcon} />
            </Button>
            <span className="min-w-12 text-center text-xs tabular-nums text-muted-foreground">
              {Math.round(tab.zoom * 100)}%
            </span>
            <Button
              variant="outline"
              size="icon-xs"
              onClick={(event) => {
                event.stopPropagation();
                onZoom(tab.zoom + ZOOM_STEP);
              }}
              aria-label={t('browser.zoomIn')}
            >
              <HugeiconsIcon icon={ZoomInAreaIcon} />
            </Button>
            <Button
              variant="ghost"
              size="icon-xs"
              onClick={(event) => {
                event.stopPropagation();
                onZoom(1);
              }}
              aria-label={t('browser.resetZoom')}
            >
              <HugeiconsIcon icon={ReloadIcon} />
            </Button>
          </span>
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuLabel>
          {t('browser.profileCurrent', { profile: profileLabel })}
        </DropdownMenuLabel>
        <DropdownMenuItem disabled={disabled} onSelect={() => command('clear-cookies')}>
          <HugeiconsIcon icon={CookieIcon} />
          {t('browser.clearCookies')}
        </DropdownMenuItem>
        <DropdownMenuItem disabled={disabled} onSelect={() => command('clear-cache')}>
          <HugeiconsIcon icon={Delete02Icon} />
          {t('browser.clearCache')}
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

function BrowserEmptyState({
  address,
  servers,
  recentEntries,
  onAddress,
  onOpen,
  onRemoveRecent,
}: {
  address: string;
  servers: BrowserLocalServer[];
  recentEntries: readonly BrowserRecentEntry[];
  onAddress: (value: string) => void;
  onOpen: (value?: string) => void;
  onRemoveRecent: (url: string) => void;
}) {
  const { t } = useTranslation();
  if (servers.length === 0 && recentEntries.length === 0)
    return (
      <Empty>
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <HugeiconsIcon icon={Globe02Icon} />
          </EmptyMedia>
          <EmptyTitle>{t('browser.noPreviewTitle')}</EmptyTitle>
          <EmptyDescription>{t('browser.noPreviewDescription')}</EmptyDescription>
        </EmptyHeader>
        <form
          className="w-full max-w-xl"
          onSubmit={(event) => {
            event.preventDefault();
            onOpen(address);
          }}
        >
          <InputGroup className="h-10">
            <InputGroupAddon>
              <HugeiconsIcon icon={Search01Icon} />
            </InputGroupAddon>
            <InputGroupInput
              value={address}
              onChange={(event) => onAddress(event.target.value)}
              placeholder={t('browser.addressEmptyPlaceholder')}
              aria-label={t('browser.address')}
            />
          </InputGroup>
        </form>
      </Empty>
    );
  return (
    <div className="app-scrollbar flex h-full min-h-0 w-full overflow-y-auto px-5 py-8">
      <div className="mx-auto flex w-full max-w-xl flex-col gap-6">
        {recentEntries.length > 0 ? (
          <BrowserLinkGroup
            title={t('browser.recentlyUsed')}
            entries={recentEntries.slice(0, 8)}
            onOpen={onOpen}
            onRemove={onRemoveRecent}
          />
        ) : null}
        {servers.length > 0 ? (
          <div className="flex flex-col gap-3">
            <div className="flex items-center gap-2 text-sm text-muted-foreground">
              <HugeiconsIcon icon={Radio01Icon} className="size-4 shrink-0" />
              <h2 className="font-medium">{t('browser.localServers')}</h2>
            </div>
            <div className="flex flex-col divide-y divide-edge overflow-hidden rounded-xl border border-edge bg-background">
              {servers.map((server) => (
                <Button
                  key={server.port}
                  type="button"
                  variant="ghost"
                  onClick={() => onOpen(server.url)}
                  className="h-auto w-full justify-start gap-3 rounded-lg px-3 py-3 text-left"
                >
                  <HugeiconsIcon
                    icon={Globe02Icon}
                    className="size-5 shrink-0 text-muted-foreground"
                  />
                  <span className="flex min-w-0 flex-1 flex-col items-start">
                    <span className="max-w-full truncate text-sm font-medium">
                      {server.processName ?? t('browser.localServer')}
                    </span>
                    <span className="max-w-full truncate text-xs text-muted-foreground">
                      {server.host}:{server.port}
                    </span>
                  </span>
                </Button>
              ))}
            </div>
            <p className="px-1 text-xs text-muted-foreground">
              {t('browser.localServersDescription')}
            </p>
          </div>
        ) : null}
      </div>
    </div>
  );
}

function BrowserLinkGroup({
  title,
  entries,
  onOpen,
  onRemove,
}: {
  title: string;
  entries: readonly BrowserRecentEntry[];
  onOpen: (url?: string) => void;
  onRemove: (url: string) => void;
}) {
  const { t } = useTranslation();
  return (
    <div className="flex flex-col gap-3">
      <div className="flex items-center gap-2 text-sm text-muted-foreground">
        <HugeiconsIcon icon={Globe02Icon} className="size-4 shrink-0" />
        <h2 className="font-medium">{title}</h2>
      </div>
      <div className="flex flex-col divide-y divide-edge overflow-hidden rounded-xl border border-edge bg-background">
        {entries.map((entry) => (
          <div
            key={entry.url}
            className="group flex items-center rounded-lg hover:bg-state-hover focus-within:bg-state-hover"
          >
            <Button
              type="button"
              variant="ghost"
              onClick={() => onOpen(entry.url)}
              className="h-auto min-w-0 flex-1 justify-start gap-3 rounded-none px-3 py-3 text-left hover:bg-transparent dark:hover:bg-transparent"
            >
              <BrowserRecentIcon entry={entry} />
              <span className="flex min-w-0 flex-1 flex-col items-start">
                <span className="max-w-full truncate text-sm font-medium">
                  {entry.title ?? entry.url}
                </span>
                {entry.title ? (
                  <span className="max-w-full truncate text-xs text-muted-foreground">
                    {entry.url}
                  </span>
                ) : null}
              </span>
            </Button>
            <Tooltip>
              <TooltipTrigger asChild>
                <Button
                  type="button"
                  variant="destructive"
                  size="icon-sm"
                  className="pointer-events-none mr-2 shrink-0 opacity-0 transition-opacity group-hover:pointer-events-auto group-hover:opacity-100 group-focus-within:pointer-events-auto group-focus-within:opacity-100"
                  aria-label={t('browser.removeRecent')}
                  onClick={() => onRemove(entry.url)}
                >
                  <HugeiconsIcon icon={Cancel01Icon} />
                </Button>
              </TooltipTrigger>
              <TooltipContent>{t('browser.removeRecent')}</TooltipContent>
            </Tooltip>
          </div>
        ))}
      </div>
    </div>
  );
}

/** Displays the persisted favicon or a stable globe fallback without an icon container. */
function BrowserRecentIcon({ entry }: { entry: BrowserRecentEntry }) {
  const [failedUrl, setFailedUrl] = useState<string>();
  const showFavicon = entry.faviconUrl && failedUrl !== entry.faviconUrl;
  return showFavicon ? (
    <img
      src={entry.faviconUrl}
      alt=""
      aria-hidden="true"
      draggable={false}
      referrerPolicy="no-referrer"
      className="size-5 shrink-0 rounded-sm object-contain"
      onError={() => setFailedUrl(entry.faviconUrl)}
    />
  ) : (
    <HugeiconsIcon icon={Globe02Icon} className="size-5 shrink-0 text-muted-foreground" />
  );
}
