import { isBrowserTabSwitcherNavigation } from './browser-tab-switcher-shortcut';
import { type BrowserShortcutPolicy } from '@hearth/contracts';
import {
  matchesBinding,
  type KeyboardShortcutBinding,
} from '../renderer/features/shortcuts/shortcut-registry';
import {
  BrowserWindow,
  clipboard,
  nativeImage,
  session,
  webContents,
  type WebContents,
} from 'electron';
import { mkdir, readdir, stat, unlink, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import {
  BrowserAnnotationSchema,
  type BrowserAnnotationResult,
  type BrowserCaptureArtifact,
  type BrowserCaptureOptions,
  type BrowserGuestCommand,
  type BrowserGuestRegistration,
  type BrowserFrameReadyInput,
  type BrowserPickInput,
  type BrowserPreviewFrame,
} from '@hearth/contracts';
import { isAllowedBrowserGuestUrl, isAllowedBrowserPartition } from './browser-guest-policy';
import { waitForBrowserFrame } from './browser-frame-readiness';
import { isBrowserFindShortcut } from './browser-find-shortcut';
import { installNativeTextContextMenu } from './native-text-context-menu';
import {
  BROWSER_ANNOTATION_CHANNELS,
  BROWSER_ANNOTATION_PROTOCOL_VERSION,
  isBrowserAnnotationSessionMessage,
  stopBrowserAnnotationSession,
} from '../preload/browser-annotation-protocol';

const MAX_SCREENSHOTS = 200;
const MAX_SCREENSHOT_BYTES = 200 * 1024 * 1024;
type BrowserColorScheme = 'system' | 'light' | 'dark';

interface RegisteredGuest {
  owner: WebContents;
  guest: WebContents;
  partition: string;
  colorScheme: BrowserColorScheme;
  debuggerOwned: boolean;
  debuggerDetached: () => void;
  findShortcutDetached: () => void;
  nativeTextContextMenuDetached: () => void;
  restoreFrameRequestId?: number;
}

interface PickSession {
  owner: WebContents;
  registered: RegisteredGuest;
  sessionId: string;
  setTheme(theme: BrowserPickInput['theme']): void;
  cancel(): void;
}

/** Owns privileged guest operations and rejects stale or cross-window webContents identifiers. */
export class BrowserGuestManager {
  private readonly guests = new Map<string, RegisteredGuest>();
  /** Resolve only a currently registered guest belonging to this trusted Renderer. */
  menuTarget(owner: WebContents, guestId: number): WebContents {
    for (const entry of this.guests.values()) {
      if (entry.owner === owner && entry.guest.id === guestId && !entry.guest.isDestroyed())
        return entry.guest;
    }
    throw new Error('Browser menu target is unavailable.');
  }

  private readonly previewWindows = new Map<string, BrowserWindow>();
  private readonly pickSessions = new Map<string, PickSession>();
  private readonly lifecycleOperations = new Map<string, Promise<void>>();
  private readonly closedTabIds = new Set<string>();
  private shuttingDown = false;
  private tabSwitchKeys = new WeakMap<WebContents, { guestId: number; releaseKey?: string }>();
  private shortcutPolicies = new WeakMap<WebContents, BrowserShortcutPolicy>();
  /** Policy is owner-scoped; guest pages never choose privileged commands. */
  setShortcutPolicy(owner: WebContents, policy: BrowserShortcutPolicy): void {
    this.shortcutPolicies.set(owner, policy);
    if (!policy.tabSwitcherActive) this.tabSwitchKeys.delete(owner);
  }
  suppressHostMenuShortcut(owner: WebContents, input: Electron.Input): boolean {
    const policy = this.shortcutPolicies.get(owner);
    if (!policy) return false;
    if (policy.recording) return true;
    return policy.bindings.some(
      (binding) =>
        binding.chord.length === 1 &&
        matchesBinding(
          { type: 'keyboard', ...binding.chord[0]! } as KeyboardShortcutBinding,
          this.shortcutInput(input),
        ),
    );
  }

  private shortcutInput(input: Electron.Input) {
    return {
      key: input.key,
      code: input.code,
      altKey: input.alt,
      ctrlKey: input.control,
      metaKey: input.meta,
      shiftKey: input.shift,
    };
  }

  private forwardShortcut(
    owner: WebContents,
    guest: WebContents,
    tabId: string,
    event: Electron.Event,
    input: Electron.Input,
  ): boolean {
    const policy = this.shortcutPolicies.get(owner);
    if (!policy || policy.recording || input.isComposing) return false;
    const switching = this.tabSwitchKeys.get(owner);
    const navigation = isBrowserTabSwitcherNavigation(guest.id, switching, input);
    const matched =
      input.type === 'keyDown'
        ? policy.bindings.find(
            (binding) =>
              binding.guest &&
              binding.chord.length === 1 &&
              matchesBinding(
                { type: 'keyboard', ...binding.chord[0]! } as KeyboardShortcutBinding,
                this.shortcutInput(input),
              ),
          )
        : undefined;
    const startsSwitcher = matched && ['tab.recentNext', 'tab.recentPrevious'].includes(matched.id);
    if (!navigation && !matched) return false;
    event.preventDefault();
    if (startsSwitcher && !switching)
      this.tabSwitchKeys.set(owner, {
        guestId: guest.id,
        releaseKey: input.control ? 'Control' : input.meta ? 'Meta' : input.alt ? 'Alt' : undefined,
      });
    if (navigation && (input.type === 'keyUp' || ['Escape', 'Enter'].includes(input.key)))
      this.tabSwitchKeys.delete(owner);
    if (input.isAutoRepeat && !startsSwitcher && !navigation) return true;
    if (!owner.isDestroyed())
      owner.send('hearth:browser:shortcut', {
        tabId,
        webContentsId: guest.id,
        input: {
          type: input.type as 'keyDown' | 'keyUp',
          key: input.key,
          code: input.code,
          altKey: input.alt,
          ctrlKey: input.control,
          metaKey: input.meta,
          shiftKey: input.shift,
          repeat: input.isAutoRepeat,
          isComposing: input.isComposing,
        },
      });
    return true;
  }

  constructor(private readonly artifactDirectory: string) {}

  async register(owner: WebContents, input: BrowserGuestRegistration): Promise<void> {
    await this.enqueueLifecycle(input.tabId, async () => {
      if (this.shuttingDown || this.closedTabIds.has(input.tabId))
        throw new Error('Browser tab is closed.');
      if (!isAllowedBrowserPartition(input.partition))
        throw new Error('Browser partition is not allowed.');
      const guest = webContents.fromId(input.webContentsId);
      if (
        !guest ||
        guest.isDestroyed() ||
        guest.getType() !== 'webview' ||
        guest.hostWebContents !== owner
      )
        throw new Error('Browser guest is not owned by this window.');
      const current = this.guests.get(input.tabId);
      if (
        current?.owner === owner &&
        current.guest === guest &&
        current.partition === input.partition
      )
        return;
      if (current) this.disposeRegistration(input.tabId, current);
      const registered: RegisteredGuest = {
        owner,
        guest,
        partition: input.partition,
        colorScheme: input.colorScheme,
        debuggerOwned: false,
        debuggerDetached: () => undefined,
        findShortcutDetached: () => undefined,
        nativeTextContextMenuDetached: () => undefined,
      };
      const onFindShortcut = (event: Electron.Event, key: Electron.Input): void => {
        if (this.forwardShortcut(owner, guest, input.tabId, event, key)) return;
        if (this.shortcutPolicies.has(owner) || !isBrowserFindShortcut(key, process.platform))
          return;
        event.preventDefault();
        if (!owner.isDestroyed())
          owner.send('hearth:browser:find-shortcut', {
            tabId: input.tabId,
            webContentsId: guest.id,
          });
      };
      guest.on('before-input-event', onFindShortcut);
      registered.findShortcutDetached = () => guest.off('before-input-event', onFindShortcut);
      registered.nativeTextContextMenuDetached = installNativeTextContextMenu(
        guest,
        BrowserWindow.fromWebContents(owner) ?? undefined,
      );
      registered.debuggerDetached = () => {
        // Navigation and teardown can detach CDP before WebContents reports destruction.
        // The next explicit theme sync restores the session without creating a reattach loop.
        registered.debuggerOwned = false;
      };
      guest.debugger.on('detach', registered.debuggerDetached);
      this.guests.set(input.tabId, registered);
      guest.once('destroyed', () => {
        if (this.guests.get(input.tabId) !== registered) return;
        registered.nativeTextContextMenuDetached();
        registered.debuggerOwned = false;
        this.guests.delete(input.tabId);
        this.pickSessions.get(input.tabId)?.cancel();
        this.closePreview(input.tabId);
      });
      try {
        guest.setZoomFactor(input.zoom);
        await this.applyColorScheme(registered);
        if (this.guests.get(input.tabId) !== registered || guest.isDestroyed())
          throw new Error('Browser guest changed during registration.');
      } catch (error) {
        if (this.guests.get(input.tabId) === registered)
          this.disposeRegistration(input.tabId, registered);
        throw error;
      }
    });
  }

  /** Releases one tab-owned guest before the Renderer removes its Webview. */
  async closeTab(owner: WebContents, tabId: string): Promise<void> {
    this.closedTabIds.add(tabId);
    await this.cancelPick(owner, tabId);
    await this.enqueueLifecycle(tabId, () => {
      const registered = this.guests.get(tabId);
      if (!registered) {
        this.closePreview(tabId);
        return;
      }
      if (registered.owner !== owner) throw new Error('Browser guest is not owned by this window.');
      this.disposeRegistration(tabId, registered);
    });
  }

  async command(owner: WebContents, command: BrowserGuestCommand): Promise<void> {
    if (command.action === 'set-zoom' || command.action === 'set-color-scheme') {
      await this.enqueueLifecycle(command.tabId, async () => {
        const registered = this.requireGuest(owner, command.tabId);
        if (command.action === 'set-zoom') {
          registered.guest.setZoomFactor(command.zoom);
          return;
        }
        registered.colorScheme = command.colorScheme;
        if (!registered.guest.isDevToolsOpened()) await this.applyColorScheme(registered);
      });
      return;
    }
    const registered = this.requireGuest(owner, command.tabId);
    switch (command.action) {
      case 'navigate':
        if (!isAllowedBrowserGuestUrl(command.url)) throw new Error('Browser URL is not allowed.');
        await ignoreAbortedNavigation(registered.guest.loadURL(command.url));
        return;
      case 'back':
        if (registered.guest.navigationHistory.canGoBack())
          registered.guest.navigationHistory.goBack();
        return;
      case 'forward':
        if (registered.guest.navigationHistory.canGoForward())
          registered.guest.navigationHistory.goForward();
        return;
      case 'reload':
        registered.guest.reload();
        return;
      case 'hard-reload':
        registered.guest.reloadIgnoringCache();
        return;
      case 'stop':
        registered.guest.stop();
        return;
      case 'open-devtools':
        await this.openDevTools(command.tabId, registered);
        return;
      case 'clear-cookies':
        await session.fromPartition(registered.partition).cookies.flushStore();
        await session
          .fromPartition(registered.partition)
          .clearStorageData({ storages: ['cookies'] });
        return;
      case 'clear-cache':
        await session.fromPartition(registered.partition).clearCache();
    }
  }

  async capture(
    owner: WebContents,
    tabId: string,
    options: BrowserCaptureOptions,
  ): Promise<BrowserCaptureArtifact> {
    const { guest } = this.requireGuest(owner, tabId);
    const image = await guest.capturePage();
    const png = image.toPNG();
    const createdAt = new Date().toISOString();
    await mkdir(this.artifactDirectory, { recursive: true });
    const path = join(
      this.artifactDirectory,
      `${createdAt.replaceAll(/[:.]/gu, '-')}-${tabId.replaceAll(/[^A-Za-z0-9_-]/gu, '_')}.png`,
    );
    if (options.persist) {
      await writeFile(path, png);
      await pruneArtifacts(this.artifactDirectory);
    }
    let clipboardCopied = false;
    if (options.copyToClipboard) {
      const clipboardImage = nativeImage.createFromBuffer(png);
      if (!clipboardImage.isEmpty()) {
        clipboard.writeImage(clipboardImage);
        clipboardCopied = true;
      }
    }
    return {
      path,
      dataUrl: nativeImage.createFromBuffer(png).toDataURL(),
      createdAt,
      clipboardCopied,
    };
  }

  /** Keeps restoration scoped to the exact guest owned by the requesting window. */
  async waitForFrame(owner: WebContents, input: BrowserFrameReadyInput): Promise<boolean> {
    const registered = this.guests.get(input.tabId);
    if (!registered) return false;
    if (registered.owner !== owner) throw new Error('Browser guest is not owned by this window.');
    if (registered.guest.isDestroyed() || registered.guest.id !== input.webContentsId) return false;
    const requestId = (registered.restoreFrameRequestId ?? 0) + 1;
    registered.restoreFrameRequestId = requestId;
    return waitForBrowserFrame(
      registered.guest,
      input,
      () =>
        this.guests.get(input.tabId) === registered &&
        registered.restoreFrameRequestId === requestId,
    );
  }

  /** Captures a lightweight in-memory frame for the visible floating preview. */
  async captureFrame(owner: WebContents, tabId: string): Promise<BrowserPreviewFrame> {
    const registered = this.requireGuest(owner, tabId);
    const image = await registered.guest.capturePage();
    if (this.guests.get(tabId) !== registered || registered.guest.isDestroyed())
      throw new Error('Browser guest changed during capture.');
    const jpeg = image.toJPEG(80);
    return {
      dataUrl: `data:image/jpeg;base64,${jpeg.toString('base64')}`,
      createdAt: new Date().toISOString(),
    };
  }

  async pickElement(owner: WebContents, input: BrowserPickInput): Promise<null> {
    const registered = this.requireGuest(owner, input.tabId);
    await this.cancelPick(owner, input.tabId);
    const { guest } = registered;
    const sessionId = crypto.randomUUID();
    return new Promise<null>((resolve, reject) => {
      let settled = false;
      let capturing = false;
      let timer: ReturnType<typeof setTimeout> | undefined;
      const finish = (result: null, error?: Error): void => {
        if (settled) return;
        settled = true;
        if (timer) clearTimeout(timer);
        guest.ipc.off(BROWSER_ANNOTATION_CHANNELS.bootstrapReady, onBootstrapReady);
        guest.ipc.off(BROWSER_ANNOTATION_CHANNELS.ready, onReady);
        guest.ipc.off(BROWSER_ANNOTATION_CHANNELS.failed, onFailed);
        guest.ipc.off(BROWSER_ANNOTATION_CHANNELS.submit, onSubmit);
        guest.ipc.off(BROWSER_ANNOTATION_CHANNELS.deleted, onDeleted);
        guest.ipc.off(BROWSER_ANNOTATION_CHANNELS.cancelled, onCancelled);
        guest.off('destroyed', onUnavailable);
        guest.off('did-start-navigation', onNavigation);
        if (this.pickSessions.get(input.tabId) === pickSession)
          this.pickSessions.delete(input.tabId);
        if (error) reject(error);
        else resolve(result);
      };
      const failAfter = (milliseconds: number, message: string): void => {
        if (timer) clearTimeout(timer);
        timer = setTimeout(() => finish(null, new Error(message)), milliseconds);
      };
      const onBootstrapReady = (_event: Electron.IpcMainEvent, message: unknown): void => {
        if (!isBrowserAnnotationSessionMessage(message) || message.sessionId !== sessionId) return;
        if ((message as { version?: unknown }).version !== BROWSER_ANNOTATION_PROTOCOL_VERSION)
          return finish(null, new Error('Browser annotation preload is incompatible.'));
        guest.send(BROWSER_ANNOTATION_CHANNELS.start, { ...input, sessionId });
        failAfter(5_000, 'Browser annotation editor did not start.');
      };
      const onReady = (_event: Electron.IpcMainEvent, message: unknown): void => {
        if (!isBrowserAnnotationSessionMessage(message) || message.sessionId !== sessionId) return;
        if (timer) clearTimeout(timer);
      };
      const onFailed = (_event: Electron.IpcMainEvent, message: unknown): void => {
        if (!isBrowserAnnotationSessionMessage(message) || message.sessionId !== sessionId) return;
        const failureMessage =
          'message' in message && typeof message.message === 'string'
            ? message.message
            : 'Browser annotation editor failed.';
        finish(null, new Error(failureMessage));
      };
      const onCancelled = (_event: Electron.IpcMainEvent, message: unknown): void => {
        if (isBrowserAnnotationSessionMessage(message) && message.sessionId === sessionId)
          finish(null);
      };
      const onDeleted = (_event: Electron.IpcMainEvent, message: unknown): void => {
        if (
          !isBrowserAnnotationSessionMessage(message) ||
          message.sessionId !== sessionId ||
          this.pickSessions.get(input.tabId) !== pickSession
        )
          return;
        const annotationId = (message as { annotationId?: unknown }).annotationId;
        if (typeof annotationId !== 'string' || !annotationId || annotationId.length > 256) return;
        if (!owner.isDestroyed())
          owner.send('hearth:browser:annotation-deleted', { tabId: input.tabId, annotationId });
      };
      const onUnavailable = (): void => finish(null);
      const onNavigation = (
        _event: Electron.Event,
        _url: string,
        _inPlace: boolean,
        isMainFrame: boolean,
      ): void => {
        if (isMainFrame) finish(null);
      };
      const onSubmit = (_event: Electron.IpcMainEvent, message: unknown): void => {
        if (
          capturing ||
          !isBrowserAnnotationSessionMessage(message) ||
          message.sessionId !== sessionId ||
          this.pickSessions.get(input.tabId) !== pickSession
        )
          return;
        const parsed = BrowserAnnotationSchema.safeParse(
          (message as { annotation?: unknown }).annotation,
        );
        if (!parsed.success) {
          stopBrowserAnnotationSession(guest, sessionId);
          return finish(null, new Error('Browser annotation payload is invalid.'));
        }
        const viewportRect = normalizeCaptureRect(
          (message as { viewportRect?: unknown }).viewportRect,
        );
        if (!viewportRect || viewportRect.x !== 0 || viewportRect.y !== 0) {
          stopBrowserAnnotationSession(guest, sessionId);
          return finish(null, new Error('Browser annotation viewport is invalid.'));
        }
        capturing = true;
        void captureAnnotationScreenshot(guest, viewportRect)
          .then((screenshot) => {
            if (this.pickSessions.get(input.tabId) !== pickSession || guest.isDestroyed()) return;
            try {
              guest.send(BROWSER_ANNOTATION_CHANNELS.captured, {
                sessionId,
                annotationId: parsed.data.id,
              });
            } catch {
              /* Guest teardown won the race. */
            }
            const result: BrowserAnnotationResult = {
              annotation: { ...parsed.data, screenshot },
              ...(screenshot ? {} : { screenshotFailed: true }),
            };
            if (!owner.isDestroyed())
              owner.send('hearth:browser:annotation-saved', { tabId: input.tabId, result });
            capturing = false;
          })
          .catch(() => {
            if (this.pickSessions.get(input.tabId) !== pickSession) return;
            try {
              guest.send(BROWSER_ANNOTATION_CHANNELS.captured, {
                sessionId,
                annotationId: parsed.data.id,
              });
            } catch {
              /* Guest teardown won the race. */
            }
            if (!owner.isDestroyed())
              owner.send('hearth:browser:annotation-saved', {
                tabId: input.tabId,
                result: { annotation: parsed.data, screenshotFailed: true },
              });
            capturing = false;
          });
      };
      const pickSession: PickSession = {
        owner,
        registered,
        sessionId,
        setTheme: (theme) => {
          input.theme = theme;
        },
        cancel: () => {
          stopBrowserAnnotationSession(guest, sessionId);
          finish(null);
        },
      };
      this.pickSessions.set(input.tabId, pickSession);
      guest.ipc.on(BROWSER_ANNOTATION_CHANNELS.bootstrapReady, onBootstrapReady);
      guest.ipc.on(BROWSER_ANNOTATION_CHANNELS.ready, onReady);
      guest.ipc.on(BROWSER_ANNOTATION_CHANNELS.failed, onFailed);
      guest.ipc.on(BROWSER_ANNOTATION_CHANNELS.submit, onSubmit);
      guest.ipc.on(BROWSER_ANNOTATION_CHANNELS.deleted, onDeleted);
      guest.ipc.on(BROWSER_ANNOTATION_CHANNELS.cancelled, onCancelled);
      guest.once('destroyed', onUnavailable);
      guest.on('did-start-navigation', onNavigation);
      failAfter(2_000, 'Browser annotation preload is unavailable.');
      guest.send(BROWSER_ANNOTATION_CHANNELS.bootstrap, { sessionId });
    });
  }

  /** Synchronizes only the requesting window's active annotation session. */
  setAnnotationTheme(owner: WebContents, tabId: string, theme: BrowserPickInput['theme']): void {
    const current = this.pickSessions.get(tabId);
    if (!current) return;
    if (current.owner !== owner)
      throw new Error('Browser annotation session is not owned by this window.');
    current.setTheme(theme);
    if (!current.registered.guest.isDestroyed())
      current.registered.guest.send(BROWSER_ANNOTATION_CHANNELS.theme, {
        sessionId: current.sessionId,
        theme,
      });
  }

  /** Cancels only the current owner session and treats an absent session as settled. */
  async cancelPick(owner: WebContents, tabId: string): Promise<void> {
    const current = this.pickSessions.get(tabId);
    if (!current) return;
    if (current.owner !== owner)
      throw new Error('Browser annotation session is not owned by this window.');
    current.cancel();
  }

  /** Keeps Guest markers in sync with the Renderer-owned pending annotation queue. */
  removeAnnotationMarker(owner: WebContents, tabId: string, annotationId: string): void {
    const current = this.pickSessions.get(tabId);
    if (!current || current.owner !== owner || !annotationId || annotationId.length > 256) return;
    if (!current.registered.guest.isDestroyed())
      current.registered.guest.send(BROWSER_ANNOTATION_CHANNELS.removeMarker, {
        sessionId: current.sessionId,
        annotationId,
      });
  }

  async togglePreview(owner: WebContents, tabId: string): Promise<boolean> {
    const existing = this.previewWindows.get(tabId);
    if (existing && !existing.isDestroyed()) {
      existing.close();
      return false;
    }
    const { guest, partition } = this.requireGuest(owner, tabId);
    const window = new BrowserWindow({
      width: 480,
      height: 320,
      minWidth: 240,
      minHeight: 160,
      alwaysOnTop: true,
      title: guest.getTitle() || 'Browser Preview',
      webPreferences: { partition, sandbox: true, contextIsolation: true },
    });
    this.previewWindows.set(tabId, window);
    window.once('closed', () => this.previewWindows.delete(tabId));
    window.webContents.setWindowOpenHandler(() => ({ action: 'deny' }));
    await ignoreAbortedNavigation(window.loadURL(guest.getURL()));
    return true;
  }

  closeAll(): void {
    this.shuttingDown = true;
    const registrations = [...this.guests.entries()];
    this.guests.clear();
    for (const activePick of [...this.pickSessions.values()]) activePick.cancel();
    this.pickSessions.clear();
    for (const tabId of [...this.previewWindows.keys()]) this.closePreview(tabId);
    for (const [tabId, registered] of registrations) this.disposeRegistration(tabId, registered);
  }

  /** Opens DevTools without losing the tab's emulated color scheme after it closes. */
  private async openDevTools(tabId: string, registered: RegisteredGuest): Promise<void> {
    const { guest } = registered;
    if (guest.isDevToolsOpened()) {
      guest.devToolsWebContents?.focus();
      return;
    }
    this.releaseDebugger(registered);
    guest.once('devtools-closed', () => {
      const current = this.guests.get(tabId);
      if (current !== registered || guest.isDestroyed()) return;
      void this.applyColorScheme(registered).catch(() => undefined);
    });
    try {
      guest.openDevTools({ mode: 'detach' });
    } catch (error) {
      await this.applyColorScheme(registered).catch(() => undefined);
      throw error;
    }
  }

  /** Keeps one owned CDP session attached so media emulation survives after the command returns. */
  private async applyColorScheme(registered: RegisteredGuest): Promise<void> {
    const { guest, colorScheme } = registered;
    if (guest.isDestroyed()) return;
    if (registered.debuggerOwned && !guest.debugger.isAttached()) registered.debuggerOwned = false;
    if (!registered.debuggerOwned) {
      if (guest.debugger.isAttached())
        throw new Error('Browser appearance is unavailable while another debugger is attached.');
      guest.debugger.attach('1.3');
      registered.debuggerOwned = true;
    }
    try {
      await guest.debugger.sendCommand('Emulation.setEmulatedMedia', {
        features: [
          { name: 'prefers-color-scheme', value: colorScheme === 'system' ? '' : colorScheme },
        ],
      });
      await guest.executeJavaScript(
        `document.documentElement.style.colorScheme = ${JSON.stringify(colorScheme === 'system' ? '' : colorScheme)}`,
        true,
      );
    } catch (error) {
      if (guest.isDestroyed()) {
        registered.debuggerOwned = false;
        return;
      }
      try {
        if (!guest.debugger.isAttached()) registered.debuggerOwned = false;
      } catch {
        registered.debuggerOwned = false;
      }
      throw error;
    }
  }

  /** Detaches only the debugger session created by this manager. */
  private releaseDebugger(registered: RegisteredGuest): void {
    if (!registered.debuggerOwned) return;
    registered.debuggerOwned = false;
    try {
      if (!registered.guest.isDestroyed() && registered.guest.debugger.isAttached())
        registered.guest.debugger.detach();
    } catch {
      // WebContents teardown may win the race after the liveness check.
    }
  }

  /** Removes registration-owned listeners and releases its CDP session. */
  private disposeRegistration(tabId: string, registered: RegisteredGuest): void {
    registered.findShortcutDetached();
    registered.nativeTextContextMenuDetached();
    if (this.guests.get(tabId) === registered) this.guests.delete(tabId);
    const pick = this.pickSessions.get(tabId);
    if (pick?.registered === registered) pick.cancel();
    this.closePreview(tabId);
    if (registered.guest.isDestroyed()) {
      registered.debuggerOwned = false;
      return;
    }
    try {
      registered.guest.debugger.off('detach', registered.debuggerDetached);
    } catch {
      registered.debuggerOwned = false;
      return;
    }
    this.releaseDebugger(registered);
  }

  private requireGuest(owner: WebContents, tabId: string): RegisteredGuest {
    const registered = this.guests.get(tabId);
    if (!registered || registered.owner !== owner || registered.guest.isDestroyed())
      throw new Error('Browser guest is not available.');
    return registered;
  }

  private closePreview(tabId: string): void {
    const window = this.previewWindows.get(tabId);
    this.previewWindows.delete(tabId);
    try {
      if (window && !window.isDestroyed()) window.close();
    } catch {
      // Native preview teardown may complete between the liveness check and close.
    }
  }

  /** Serializes registration and teardown for one tab without blocking unrelated guests. */
  private async enqueueLifecycle<T>(tabId: string, operation: () => Promise<T> | T): Promise<T> {
    const previous = this.lifecycleOperations.get(tabId);
    const result = previous
      ? previous.catch(() => undefined).then(operation)
      : Promise.resolve().then(operation);
    const tail = result.then(
      () => undefined,
      () => undefined,
    );
    this.lifecycleOperations.set(tabId, tail);
    try {
      return await result;
    } finally {
      if (this.lifecycleOperations.get(tabId) === tail) this.lifecycleOperations.delete(tabId);
    }
  }
}

/** ERR_ABORTED indicates that a newer navigation replaced the previous request. */
export async function ignoreAbortedNavigation(navigation: Promise<unknown>): Promise<void> {
  try {
    await navigation;
  } catch (error) {
    if ((error as NodeJS.ErrnoException)?.code !== 'ERR_ABORTED') throw error;
  }
}

async function pruneArtifacts(directory: string): Promise<void> {
  const files = await Promise.all(
    (await readdir(directory)).map(async (name) => {
      const path = join(directory, name);
      const metadata = await stat(path);
      return { path, size: metadata.size, modifiedAt: metadata.mtimeMs };
    }),
  );
  files.sort((left, right) => right.modifiedAt - left.modifiedAt);
  let bytes = 0;
  await Promise.all(
    files.map(async (file, index) => {
      bytes += file.size;
      if (index >= MAX_SCREENSHOTS || bytes > MAX_SCREENSHOT_BYTES) await unlink(file.path);
    }),
  );
}

/** Rejects unbounded or off-viewport crop rectangles from an inspected page. */
function normalizeCaptureRect(value: unknown): Electron.Rectangle | null {
  if (!value || typeof value !== 'object') return null;
  const rect = value as Record<string, unknown>;
  if (
    ![rect.x, rect.y, rect.width, rect.height].every(
      (entry) => typeof entry === 'number' && Number.isFinite(entry),
    )
  )
    return null;
  const x = Math.max(0, Math.floor(rect.x as number));
  const y = Math.max(0, Math.floor(rect.y as number));
  const width = Math.min(16_384, Math.max(1, Math.ceil(rect.width as number)));
  const height = Math.min(16_384, Math.max(1, Math.ceil(rect.height as number)));
  return { x, y, width, height };
}

/** Captures the visible Guest viewport without allowing a wedged compositor to strand the picker. */
async function captureAnnotationScreenshot(guest: WebContents, viewportRect: Electron.Rectangle) {
  const image = await Promise.race([
    guest.capturePage(),
    new Promise<null>((resolve) => setTimeout(() => resolve(null), 5_000)),
  ]);
  if (!image || image.isEmpty()) return null;
  const size = image.getSize();
  return {
    dataUrl: image.toDataURL(),
    width: size.width,
    height: size.height,
    cropRect: viewportRect,
  };
}
