import { BrowserWindow, nativeImage, session, webContents, type WebContents } from 'electron';
import { mkdir, readdir, stat, unlink, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import type { BrowserCaptureArtifact, BrowserElementReference, BrowserGuestCommand, BrowserGuestRegistration, BrowserPreviewFrame } from '@hearth/contracts';
import { isAllowedBrowserGuestUrl, isAllowedBrowserPartition } from './browser-guest-policy';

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
}

/** Owns privileged guest operations and rejects stale or cross-window webContents identifiers. */
export class BrowserGuestManager {
  private readonly guests = new Map<string, RegisteredGuest>();
  private readonly previewWindows = new Map<string, BrowserWindow>();
  private readonly lifecycleOperations = new Map<string, Promise<void>>();
  private readonly closedTabIds = new Set<string>();
  private shuttingDown = false;

  constructor(private readonly artifactDirectory: string) {}

  async register(owner: WebContents, input: BrowserGuestRegistration): Promise<void> {
    await this.enqueueLifecycle(input.tabId, async () => {
      if (this.shuttingDown || this.closedTabIds.has(input.tabId)) throw new Error('Browser tab is closed.');
      if (!isAllowedBrowserPartition(input.partition)) throw new Error('Browser partition is not allowed.');
      const guest = webContents.fromId(input.webContentsId);
      if (!guest || guest.isDestroyed() || guest.getType() !== 'webview' || guest.hostWebContents !== owner) throw new Error('Browser guest is not owned by this window.');
      const current = this.guests.get(input.tabId);
      if (current?.owner === owner && current.guest === guest && current.partition === input.partition) return;
      if (current) this.disposeRegistration(input.tabId, current);
      const registered: RegisteredGuest = {
        owner,
        guest,
        partition: input.partition,
        colorScheme: input.colorScheme,
        debuggerOwned: false,
        debuggerDetached: () => undefined,
      };
      registered.debuggerDetached = () => {
        // Navigation and teardown can detach CDP before WebContents reports destruction.
        // The next explicit theme sync restores the session without creating a reattach loop.
        registered.debuggerOwned = false;
      };
      guest.debugger.on('detach', registered.debuggerDetached);
      this.guests.set(input.tabId, registered);
      guest.once('destroyed', () => {
        if (this.guests.get(input.tabId) !== registered) return;
        registered.debuggerOwned = false;
        this.guests.delete(input.tabId);
        this.closePreview(input.tabId);
      });
      try {
        guest.setZoomFactor(input.zoom);
        await this.applyColorScheme(registered);
        if (this.guests.get(input.tabId) !== registered || guest.isDestroyed()) throw new Error('Browser guest changed during registration.');
      } catch (error) {
        if (this.guests.get(input.tabId) === registered) this.disposeRegistration(input.tabId, registered);
        throw error;
      }
    });
  }

  /** Releases one tab-owned guest before the Renderer removes its Webview. */
  async closeTab(owner: WebContents, tabId: string): Promise<void> {
    this.closedTabIds.add(tabId);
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
        if (registered.guest.navigationHistory.canGoBack()) registered.guest.navigationHistory.goBack();
        return;
      case 'forward':
        if (registered.guest.navigationHistory.canGoForward()) registered.guest.navigationHistory.goForward();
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
        await session.fromPartition(registered.partition).clearStorageData({ storages: ['cookies'] });
        return;
      case 'clear-cache':
        await session.fromPartition(registered.partition).clearCache();
    }
  }

  async capture(owner: WebContents, tabId: string, persist = true): Promise<BrowserCaptureArtifact> {
    const { guest } = this.requireGuest(owner, tabId);
    const image = await guest.capturePage();
    const png = image.toPNG();
    const createdAt = new Date().toISOString();
    await mkdir(this.artifactDirectory, { recursive: true });
    const path = join(this.artifactDirectory, `${createdAt.replaceAll(/[:.]/gu, '-')}-${tabId.replaceAll(/[^A-Za-z0-9_-]/gu, '_')}.png`);
    if (persist) {
      await writeFile(path, png);
      await pruneArtifacts(this.artifactDirectory);
    }
    return { path, dataUrl: nativeImage.createFromBuffer(png).toDataURL(), createdAt };
  }

  /** Captures a lightweight in-memory frame for the visible floating preview. */
  async captureFrame(owner: WebContents, tabId: string): Promise<BrowserPreviewFrame> {
    const registered = this.requireGuest(owner, tabId);
    const image = await registered.guest.capturePage();
    if (this.guests.get(tabId) !== registered || registered.guest.isDestroyed()) throw new Error('Browser guest changed during capture.');
    const jpeg = image.toJPEG(80);
    return {
      dataUrl: `data:image/jpeg;base64,${jpeg.toString('base64')}`,
      createdAt: new Date().toISOString(),
    };
  }

  async pickElement(owner: WebContents, tabId: string): Promise<BrowserElementReference | null> {
    const { guest } = this.requireGuest(owner, tabId);
    return guest.executeJavaScript(ELEMENT_PICKER_SCRIPT, true) as Promise<BrowserElementReference | null>;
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
      if (guest.debugger.isAttached()) throw new Error('Browser appearance is unavailable while another debugger is attached.');
      guest.debugger.attach('1.3');
      registered.debuggerOwned = true;
    }
    try {
      await guest.debugger.sendCommand('Emulation.setEmulatedMedia', {
        features: [{ name: 'prefers-color-scheme', value: colorScheme === 'system' ? '' : colorScheme }],
      });
      await guest.executeJavaScript(`document.documentElement.style.colorScheme = ${JSON.stringify(colorScheme === 'system' ? '' : colorScheme)}`, true);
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
      if (!registered.guest.isDestroyed() && registered.guest.debugger.isAttached()) registered.guest.debugger.detach();
    } catch {
      // WebContents teardown may win the race after the liveness check.
    }
  }

  /** Removes registration-owned listeners and releases its CDP session. */
  private disposeRegistration(tabId: string, registered: RegisteredGuest): void {
    if (this.guests.get(tabId) === registered) this.guests.delete(tabId);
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
    if (!registered || registered.owner !== owner || registered.guest.isDestroyed()) throw new Error('Browser guest is not available.');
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
    const tail = result.then(() => undefined, () => undefined);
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
  const files = await Promise.all((await readdir(directory)).map(async (name) => {
    const path = join(directory, name);
    const metadata = await stat(path);
    return { path, size: metadata.size, modifiedAt: metadata.mtimeMs };
  }));
  files.sort((left, right) => right.modifiedAt - left.modifiedAt);
  let bytes = 0;
  await Promise.all(files.map(async (file, index) => {
    bytes += file.size;
    if (index >= MAX_SCREENSHOTS || bytes > MAX_SCREENSHOT_BYTES) await unlink(file.path);
  }));
}

const ELEMENT_PICKER_SCRIPT = `new Promise((resolve) => {
  const previousCursor = document.documentElement.style.cursor;
  document.documentElement.style.cursor = 'crosshair';
  const finish = (value) => {
    document.documentElement.style.cursor = previousCursor;
    document.removeEventListener('click', click, true);
    document.removeEventListener('keydown', keydown, true);
    resolve(value);
  };
  const selector = (element) => {
    if (element.id) return '#' + CSS.escape(element.id);
    const parts = [];
    let current = element;
    while (current && current.nodeType === 1 && parts.length < 8) {
      let part = current.tagName.toLowerCase();
      const parent = current.parentElement;
      if (parent) {
        const siblings = [...parent.children].filter((child) => child.tagName === current.tagName);
        if (siblings.length > 1) part += ':nth-of-type(' + (siblings.indexOf(current) + 1) + ')';
      }
      parts.unshift(part);
      current = parent;
    }
    return parts.join(' > ');
  };
  const click = (event) => {
    event.preventDefault();
    event.stopPropagation();
    const element = event.target;
    finish({ url: location.href, selector: selector(element), tagName: element.tagName.toLowerCase(), text: (element.innerText || element.textContent || '').trim().slice(0, 2000) });
  };
  const keydown = (event) => { if (event.key === 'Escape') finish(null); };
  document.addEventListener('click', click, true);
  document.addEventListener('keydown', keydown, true);
})`;
