import '../src/renderer/index.css';
import { createPortal } from 'react-dom';
import { createRoot } from 'react-dom/client';
import { I18nextProvider } from 'react-i18next';
import { desktopI18n, initializeI18n } from '../src/renderer/i18n';
import { createTerminalTab, createWorkspaceSession, insertWorkspaceTab } from '@hearth/core';
import {
  WorkspaceIdSchema,
  BrowserTabSchema,
  type ProjectWithWorkspaces,
  type BrowserShortcutEvent,
} from '@hearth/contracts';
import { useAppStore } from '../src/renderer/store/app-store';
import { useDetachedTabs } from '../src/renderer/features/detached-tabs/detached-tab-state';
import { ApplicationShortcuts } from '../src/renderer/features/shortcuts/application-shortcuts';
import {
  recordSwitcherVisit,
  useTabSwitcher,
} from '../src/renderer/features/shortcuts/tab-switcher-state';

const workspaceId = WorkspaceIdSchema.parse('switcher-fixture');
let session = createWorkspaceSession(workspaceId);
for (let i = 0; i < 18; i++)
  session = insertWorkspaceTab(
    session,
    createTerminalTab({ id: `terminal-${i}`, paneId: `pane-${i}` }),
  );
const activated: string[] = [];
let childWindow: Window | null = null;
const native = (
  window as Window & {
    nativeSwitcher?: {
      focus(target: string): Promise<void>;
      policy(value: unknown): Promise<void>;
      register(id: number): Promise<void>;
      onShortcut(listener: (event: BrowserShortcutEvent) => void): () => void;
    };
  }
).nativeSwitcher;
Object.assign(window, {
  hearth: {
    getPlatform: () => 'darwin',
    getWorkspaceSession: async () => session,
    browser: {
      setShortcutPolicy: async (value: unknown) => native?.policy(value),
      onShortcut: (listener: (event: BrowserShortcutEvent) => void) =>
        native?.onShortcut(listener) ?? (() => {}),
    },
    detachedTabs: {
      focusMain: async () => {
        if (native) await native.focus('main');
        else window.focus();
      },
      focus: async () => {
        if (native) await native.focus('child');
        else childWindow?.focus();
      },
    },
  },
});
useAppStore.setState({
  activeView: 'workbench',
  workspaceSession: session,
  workspaceSessions: { [workspaceId]: session },
  projects: [
    {
      project: { id: 'fixture', name: 'Hearth' },
      workspaces: [{ id: workspaceId, path: '/fixture/main', availability: 'available' }],
    },
  ] as ProjectWithWorkspaces[],
  activateTab: async (id) => {
    activated.push(id);
    useAppStore.setState({ workspaceSession: { ...session, activeTabId: id } });
  },
});
const tick = () => new Promise((resolve) => setTimeout(resolve, 35));
const key = (name: string, type = 'keydown', extra = {}) =>
  window.dispatchEvent(
    new KeyboardEvent(type, {
      key: name,
      ctrlKey: true,
      bubbles: true,
      cancelable: true,
      ...extra,
    }),
  );
function check(value: unknown, message: string) {
  if (!value) throw new Error(message);
}

async function run() {
  await initializeI18n(['en']);
  const root = createRoot(document.getElementById('root')!);
  const render = () =>
    root.render(
      <I18nextProvider i18n={desktopI18n}>
        <ApplicationShortcuts />
        {childWindow
          ? createPortal(
              <>
                <ApplicationShortcuts
                  hostWindow={childWindow}
                  detachedTab={{ workspaceId, tabId: 'terminal-0', kind: 'terminal' }}
                />
                <textarea id="child-editor" />
              </>,
              childWindow.document.body,
            )
          : null}
        <main className="h-screen bg-canvas p-8 text-foreground">
          <h1>Tab switcher regression</h1>
          <textarea id="editor" aria-label="Editor" />
        </main>
      </I18nextProvider>,
    );
  render();
  await tick();
  if (new URLSearchParams(location.search).has('native')) {
    Object.assign(window, {
      tabSwitcherFixture: {
        ready: true,
        state: () => ({
          open: Boolean(useTabSwitcher.getState().session),
          selected: useTabSwitcher.getState().session?.selected,
          activated,
        }),
        openBrowser: async () => {
          const tab = BrowserTabSchema.parse({
            id: 'browser-fixture',
            kind: 'browser',
            title: 'Browser fixture',
            status: 'ready',
            workspaceId,
            url: 'about:blank',
            profileId: 'default',
            viewport: { mode: 'fill' },
            zoom: 1,
            colorScheme: 'light',
            createdAt: new Date().toISOString(),
          });
          session = insertWorkspaceTab(session, tab);
          useAppStore.setState({ workspaceSession: session });
          const anchor = document.createElement('div');
          anchor.dataset.workspaceTabAnchor = tab.id;
          anchor.dataset.browserShortcutSurface = '';
          const guest = document.createElement('webview') as Electron.WebviewTag;
          guest.setAttribute('partition', 'hearth-browser-private-switcher-fixture');
          guest.style.cssText = 'width:600px;height:200px';
          const loaded = new Promise<void>((resolve) =>
            guest.addEventListener('dom-ready', () => resolve(), { once: true }),
          );
          guest.src = 'about:blank';
          anchor.append(guest);
          document.body.append(anchor);
          await loaded;
          await native!.register(guest.getWebContentsId());
        },
        openChild: async () => {
          childWindow = window.open('about:blank', 'switcher-native-child', 'width=700,height=500');
          if (!childWindow) throw new Error('Child window unavailable');
          for (const source of document.head.querySelectorAll('style,link[rel="stylesheet"]'))
            childWindow.document.head.append(source.cloneNode(true));
          useDetachedTabs.setState({
            states: [
              {
                workspaceId,
                tabId: 'terminal-0',
                kind: 'terminal',
                generation: 1,
                phase: 'detached',
              },
            ],
          });
          render();
          await tick();
          childWindow.document.querySelector<HTMLTextAreaElement>('textarea')!.focus();
        },
        preferDetached: () => {
          recordSwitcherVisit(workspaceId, 'terminal-0');
        },
      },
    });
    return;
  }
  const editor = document.querySelector<HTMLTextAreaElement>('#editor')!;
  editor.focus();
  recordSwitcherVisit(workspaceId, 'terminal-0');
  key('Tab');
  await tick();
  check(
    document.querySelectorAll('[data-tab-switcher] [role="option"]').length === 18,
    'all cards render',
  );
  check(activated.length === 0, 'preview does not activate');
  check(document.activeElement?.getAttribute('role') === 'listbox', 'menu owns keyboard focus');
  key('ArrowDown');
  await tick();
  check(useTabSwitcher.getState().session?.selected === 2, 'arrows navigate');
  key('Escape');
  await tick();
  check(!document.querySelector('[data-tab-switcher]'), 'escape closes');
  check(document.activeElement === editor, 'escape restores focus');
  check(activated.length === 0, 'escape does not commit');
  key('Tab');
  await tick();
  const expected = useTabSwitcher.getState().session!.entries[1]!.tab.id;
  key('Control', 'keyup', { ctrlKey: false });
  await tick();
  check(activated.length === 1 && activated[0] === expected, 'release commits once');
  check(
    document.activeElement === editor,
    'confirmation preserves source input after menu unmount',
  );
  key('Control', 'keyup', { ctrlKey: false });
  await tick();
  check(activated.length === 1, 'duplicate release is ignored');
  key('Tab');
  await tick();
  for (let i = 0; i < 14; i++) key('Tab');
  await tick();
  const selected = document.querySelector('[aria-selected="true"]')!.getBoundingClientRect();
  const panel = document.querySelector('[role="listbox"]')!.getBoundingClientRect();
  check(
    selected.top >= panel.top && selected.bottom <= panel.bottom,
    'selected card scrolls into view',
  );
  console.log('TAB_SWITCHER:PASS focus, cancellation, release, navigation and scrolling');
}
void run().catch((error) => console.log(`TAB_SWITCHER:FAIL ${error.stack ?? error}`));
