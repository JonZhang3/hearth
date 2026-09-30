import { Dialog, DialogContent, DialogTitle } from '@hearth/ui/components/dialog';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { FileMonacoEditor } from '../src/renderer/features/files/monaco-editor';
import { monaco } from '../src/renderer/features/files/monaco-setup';
import { CreateResourceControl } from '../src/renderer/features/shell/workspace-shell';
import '../src/renderer/index.css';
import { createRoot } from 'react-dom/client';
import { useEffect, useState } from 'react';
import { WorkspaceIdSchema } from '@hearth/contracts';
import { createWorkspaceSession } from '@hearth/core';
import { useAppStore } from '../src/renderer/store/app-store';
import { initializeI18n } from '../src/renderer/i18n';
import { ApplicationShortcuts } from '../src/renderer/features/shortcuts/application-shortcuts';
import { getShortcutChord } from '../src/renderer/features/shortcuts/shortcut-registry';
import { ShortcutSettings } from '../src/renderer/features/shortcuts/shortcut-settings';
import { ShortcutKbd } from '../src/renderer/features/shortcuts/shortcut-kbd';
import { useShortcutHandler } from '../src/renderer/features/shortcuts/shortcut-dispatch';
import {
  writeShortcutPreferences,
  initializeShortcutPreferences,
  SHORTCUT_STORAGE_KEY,
} from '../src/renderer/features/shortcuts/shortcut-preferences';
type BrowserWebviewElement = HTMLElement & { getWebContentsId(): number };

interface TestBridge {
  input(input: { keyCode: string; modifiers?: string[] }, guest?: boolean): Promise<void>;
  storeInOtherWindow(key: string, value: string): Promise<void>;
  register(input: unknown): Promise<void>;
  finish(result: unknown): void;
}
const bridge = (window as unknown as { shortcutTest: TestBridge }).shortcutTest;
await initializeI18n(['zh-CN']);
const actions: string[] = [];
const workspaceId = WorkspaceIdSchema.parse('keyboard-fixture');
const session = createWorkspaceSession(workspaceId);
session.tabs = [
  {
    id: 'chat-one',
    kind: 'chat',
    title: 'Chat',
    status: 'placeholder',
    createdAt: new Date().toISOString(),
  },
  {
    id: 'browser-one',
    kind: 'browser',
    title: 'Browser',
    status: 'placeholder',
    createdAt: new Date().toISOString(),
  },
];
session.tabs.push({
  id: 'file-one',
  kind: 'file',
  title: 'File',
  status: 'placeholder',
  createdAt: new Date().toISOString(),
});
session.tabGroups[0]!.tabIds = ['chat-one', 'browser-one', 'file-one'];
session.tabGroups[0]!.activeTabId = 'chat-one';
session.activeTabId = 'chat-one';
useAppStore.setState({
  workspaceSession: session,
  workspaceLoading: false,
  activeView: 'workbench',
  closeTab: async (id) => {
    actions.push('close:' + id);
  },
  createTab: async (kind) => {
    actions.push('new:' + kind);
  },
  activateTab: async (id) => {
    actions.push('activate:' + id);
  },
});
function Fixture() {
  const [searchOpen, setSearchOpen] = useState(false);
  useShortcutHandler('navigation.quickOpen', () => {
    setSearchOpen((open) => !open);
    return true;
  });
  useShortcutHandler('browser.find', () => {
    actions.push('browser-find');
    return true;
  });
  useShortcutHandler('browser.reload', () => {
    actions.push('browser-reload');
    return true;
  });
  useEffect(() => {
    void run();
  }, []);
  return (
    <div className="settings-ui-font-size flex flex-col gap-4 bg-background p-6 text-foreground">
      <ApplicationShortcuts />
      <Dialog open={searchOpen} onOpenChange={setSearchOpen}>
        <DialogContent>
          <DialogTitle>Search fixture</DialogTitle>
          <div data-shortcut-search>
            <input aria-label="Search fixture input" />
          </div>
        </DialogContent>
      </Dialog>
      <div data-workspace-tab-group={session.focusedGroupId}>
        <CreateResourceControl
          groupId={session.focusedGroupId}
          onCreate={(kind) => {
            actions.push('new:' + kind);
          }}
          onCreateProviderTerminal={() => {}}
          onOpenProviderHistory={() => {}}
          providers={[]}
        />
      </div>
      <div data-workspace-tab-anchor="chat-one">
        <textarea id="composer" defaultValue="draft" />
      </div>
      <div data-workspace-tab-anchor="browser-one" data-browser-shortcut-surface>
        <webview
          id="guest"
          src="about:blank"
          partition="hearth-browser-default"
          style={{ width: 500, height: 60 }}
        />
      </div>
      <div
        id="editor"
        data-workspace-tab-anchor="file-one"
        data-editor-shortcut-surface
        style={{ height: 160 }}
      >
        <FileMonacoEditor
          modelPath="inmemory://shortcut-fixture.ts"
          language="typescript"
          content="let count = 1;"
          onChange={() => {}}
        />
      </div>
      <span id="new-binding">
        <ShortcutKbd commandId="tab.new" />
      </span>
      <ShortcutSettings />
    </div>
  );
}
const delay = (ms = 100) => new Promise((resolve) => setTimeout(resolve, ms));
function assert(value: unknown, message: string) {
  if (!value) throw new Error(message);
}
async function run() {
  try {
    await delay(1000);
    const composer = document.querySelector<HTMLTextAreaElement>('#composer')!;
    const guest = document.querySelector('#guest') as BrowserWebviewElement;
    await bridge.register({
      tabId: 'browser-one',
      workspaceId,
      webContentsId: guest.getWebContentsId(),
      partition: 'hearth-browser-default',
      colorScheme: 'light',
      zoom: 1,
    });
    composer.focus();
    await bridge.input({ keyCode: 't', modifiers: ['meta'] });
    await delay();
    assert(document.querySelector('[role="menu"]'), 'native new-tab menu opens');
    await bridge.input({ keyCode: 'Down' });
    await bridge.input({ keyCode: 'Return' });
    await delay(400);
    assert(
      actions.some((action) => action.startsWith('new:')),
      'new menu keyboard selection',
    );
    await bridge.input({ keyCode: 'w', modifiers: ['meta'] });
    await delay();
    assert(actions.includes('close:chat-one'), 'active tab close');
    const before = actions.length;
    writeShortcutPreferences({
      'tab.new': [{ type: 'keyboard', key: 'k', modifiers: ['meta'] }],
    });
    await delay();
    assert(document.querySelector('#new-binding')?.textContent === '⌘K', 'reactive binding hint');
    await bridge.input({ keyCode: 't', modifiers: ['meta'] });
    await delay();
    assert(actions.length === before, 'old binding disabled');
    await bridge.input({ keyCode: 'k', modifiers: ['meta'] });
    await delay();
    assert(document.querySelector('[role="menu"]'), 'native custom binding opens new menu');
    await bridge.input({ keyCode: 'Escape' });
    await delay(400);
    writeShortcutPreferences({ 'tab.close': null });
    await delay();
    const count = actions.length;
    await bridge.input({ keyCode: 'w', modifiers: ['meta'] });
    await delay();
    assert(actions.length === count, 'unassigned close');
    writeShortcutPreferences({});
    await delay();
    await bridge.input({ keyCode: 'f', modifiers: ['meta'] }, true);
    await delay();
    assert(actions.includes('browser-find'), 'guest native find forwarded');
    await bridge.input({ keyCode: 'r', modifiers: ['meta'] }, true);
    await delay();
    assert(actions.includes('browser-reload'), 'guest reload forwarded without reloading host');
    await bridge.input({ keyCode: 'w', modifiers: ['meta'] }, true);
    await delay();
    assert(actions.includes('close:browser-one'), 'guest closes its own tab');
    composer.focus();
    writeShortcutPreferences({
      'navigation.quickOpen': [{ type: 'keyboard', key: 'k', modifiers: ['meta'] }],
    });
    await delay();
    await bridge.input({ keyCode: 'k', modifiers: ['meta'] });
    await delay();
    assert(
      document.querySelector('[role="dialog"][data-state="open"] [data-shortcut-search]'),
      'search binding opens dialog',
    );
    const beforeSearch = actions.length;
    await bridge.input({ keyCode: 'w', modifiers: ['meta'] });
    await delay();
    assert(actions.length === beforeSearch, 'search dialog blocks other app commands');
    await bridge.input({ keyCode: 'k', modifiers: ['meta'] });
    await delay(600);
    assert(
      !document.querySelector('[role="dialog"][data-state="open"] [data-shortcut-search]'),
      'search binding closes dialog',
    );
    writeShortcutPreferences({});
    await delay();
    const model = monaco.editor
      .getModels()
      .find((model) => model.uri.toString().includes('shortcut-fixture'))!;
    assert(model, 'real Monaco model mounted');
    model.pushStackElement();
    model.pushEditOperations(
      [],
      [{ range: new monaco.Range(1, 1, 1, 1), text: '// draft\n' }],
      () => null,
    );
    model.pushStackElement();
    const modelVersion = model.getVersionId();
    writeShortcutPreferences({
      'editor.find': [{ type: 'keyboard', key: 'k', modifiers: ['meta'] }],
    });
    await delay();
    monaco.editor
      .getEditors()
      .find((editor) => editor.getModel() === model)!
      .focus();
    await bridge.input({ keyCode: 'f', modifiers: ['meta'] });
    await delay();
    assert(
      !document.querySelector('#editor input[placeholder="查找"]'),
      'Monaco old find binding disabled',
    );
    await bridge.input({ keyCode: 'k', modifiers: ['meta'] });
    await delay();
    assert(
      document.querySelector('#editor input[placeholder="查找"]'),
      'Monaco custom binding opens actual find',
    );
    assert(
      monaco.editor.getModels().includes(model) && model.getVersionId() === modelVersion,
      'rebinding preserves Monaco model',
    );
    await bridge.input({ keyCode: 'Escape' });
    await delay();
    await model.undo();
    assert(model.getValue() === 'let count = 1;', 'rebinding preserves Monaco undo');
    writeShortcutPreferences({});
    await delay();
    const serialized = JSON.stringify({ version: 1, platforms: { darwin: { 'tab.new': null } } });
    await bridge.storeInOtherWindow(SHORTCUT_STORAGE_KEY, serialized);
    await delay();
    assert(!document.querySelector('#new-binding')?.textContent, 'cross-window storage event');
    const detach = initializeShortcutPreferences();
    detach();
    assert(!document.querySelector('#new-binding')?.textContent, 'persisted reload');
    writeShortcutPreferences({});
    await delay();
    const edit = Array.from(document.querySelectorAll<HTMLButtonElement>('button')).find(
      (button) => button.getAttribute('aria-label') === '修改',
    )!;
    edit.click();
    await delay();
    assert(
      !document.querySelector('[role="dialog"] [data-slot="toggle-group"]'),
      'recording only accepts a single combination',
    );
    await bridge.input({ keyCode: 'w', modifiers: ['meta'] });
    await delay();
    assert(
      document
        .querySelector('[role="dialog"] [role="alert"]')
        ?.textContent?.includes('关闭当前 Tab'),
      'recording conflict surfaced',
    );
    assert(
      Array.from(document.querySelectorAll<HTMLButtonElement>('[role="dialog"] button')).find(
        (button) => button.textContent === '保存',
      )?.disabled,
      'conflicting record cannot save',
    );
    const cancel = Array.from(
      document.querySelectorAll<HTMLButtonElement>('[role="dialog"] button'),
    ).find((button) => button.textContent === '取消')!;
    cancel.click();
    await delay(400);
    assert(!document.querySelector('[role="dialog"][data-state="open"]'), 'cancel recording');
    const indexEdit = document.querySelector<HTMLButtonElement>(
      '#shortcut-tab-index button[aria-label="修改"]',
    )!;
    indexEdit.click();
    await delay();
    await bridge.input({ keyCode: 'j', modifiers: ['meta', 'alt'] });
    await delay();
    const saveRecorded = () =>
      Array.from(document.querySelectorAll<HTMLButtonElement>('[role="dialog"] button')).find(
        (button) => button.textContent === '保存',
      )!;
    assert(
      saveRecorded().disabled &&
        document.querySelector('[role="dialog"] [role="alert"]')?.textContent?.includes('1–9'),
      'non-numeric index recording rejected',
    );
    await bridge.input({ keyCode: '3', modifiers: ['meta', 'alt'] });
    await delay();
    assert(!saveRecorded().disabled, 'numeric index recording accepted');
    saveRecorded().click();
    await delay(600);
    assert(
      getShortcutChord('tab.index', 'darwin')?.[0]?.key === 'Digit',
      'recorded index saves full digit family',
    );
    composer.focus();
    await bridge.input({ keyCode: '2', modifiers: ['meta', 'alt'] });
    await delay();
    assert(
      actions.includes('activate:browser-one'),
      'custom index accepts another digit and navigates',
    );
    writeShortcutPreferences({});
    bridge.finish({ passed: 27, actions });
  } catch (error) {
    bridge.finish({ error: String(error), actions });
  }
}
if (!window.location.search.includes('storage-window'))
  createRoot(document.querySelector('#root')!).render(
    <TooltipProvider>
      <Fixture />
    </TooltipProvider>,
  );
