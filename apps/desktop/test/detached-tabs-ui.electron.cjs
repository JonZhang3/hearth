require('../../../scripts/require-window-tests.cjs')();
// Requires the desktop Vite server at http://127.0.0.1:5197.
// Run without concurrent builds or source edits: Fast Refresh intentionally recreates effects.
const stress = process.argv.includes('--stress');
const terminalTui = process.argv.includes('--terminal-tui');
const { app, BrowserWindow, ipcMain } = require('electron');
const { execFileSync } = require('node:child_process');
const fs = require('node:fs');
const path = require('node:path');
const assert = require('node:assert/strict');
const dir = fs.mkdtempSync(path.join(require('node:os').tmpdir(), 'hearth-detached-ui-'));
for (const [name, source] of [
  ['manager', '../src/main/detached-tab-manager.ts'],
  ['preload', '../src/preload/index.ts'],
  ['contracts', '../../../packages/contracts/src/index.ts'],
]) {
  execFileSync('bun', [
    'build',
    path.join(__dirname, source),
    '--target=node',
    '--format=cjs',
    '--external=electron',
    '--outfile',
    path.join(dir, `${name}.cjs`),
  ]);
}
process.on('uncaughtException', (error) => {
  console.error(error);
  app.exit(1);
});
if (process.platform === 'darwin') {
  execFileSync('node', [path.join(__dirname, '../scripts/build-window-header-macos.cjs')], {
    stdio: 'inherit',
  });
  app.setAppPath(path.join(__dirname, '..'));
}
const { DetachedTabManager } = require(path.join(dir, 'manager.cjs'));
const contracts = require(path.join(dir, 'contracts.cjs'));
const now = new Date().toISOString();
const workspaceId = 'fixture-workspace';
const pane = { id: 'pane', target: { kind: 'local' }, cwd: { kind: 'workspace' }, createdAt: now };
const terminal = contracts.TerminalTabSchema.parse({
  id: 'terminal',
  kind: 'terminal',
  title: 'Native Terminal',
  activePaneId: 'pane',
  layout: {
    kind: 'split',
    direction: 'horizontal',
    ratio: 0.5,
    first: { kind: 'leaf', paneId: 'pane' },
    second: { kind: 'leaf', paneId: 'pane-second' },
  },
  panes: [pane, { ...pane, id: 'pane-second' }],
  createdAt: now,
});
if (terminalTui) {
  terminal.layout = { kind: 'leaf', paneId: pane.id };
  terminal.panes = [pane];
}
const chat = contracts.ChatTabSchema.parse({
  id: 'chat',
  kind: 'chat',
  status: 'ready',
  title: 'Native Chat',
  threadId: 'thread',
  workspaceId,
  createdAt: now,
});
const thread = contracts.ChatThreadSchema.parse({
  id: 'thread',
  workspaceId,
  title: 'Native Chat',
  providerInstanceId: 'codex',
  modelId: 'model',
  runtimeMode: 'provider-default',
  interactionMode: 'default',
  messageCount: 2,
  configurationLocked: false,
  status: 'idle',
  activeTurnId: null,
  draft: 'Native draft',
  createdAt: now,
  updatedAt: now,
});
const messages = [
  contracts.ChatMessageSchema.parse({
    id: 'user-message',
    threadId: 'thread',
    turnId: 'turn',
    role: 'user',
    ordinal: 0,
    content: 'Update the file',
    status: 'done',
    nativeRefs: { provider: 'codex', sessionId: 'provider-session' },
    editBoundary: {
      provider: 'codex',
      sourceThreadId: 'source-version',
      sessionId: 'provider-session',
      kind: 'before-turn',
    },
    createdAt: now,
    updatedAt: now,
  }),
  contracts.ChatMessageSchema.parse({
    id: 'assistant-message',
    threadId: 'thread',
    turnId: 'turn',
    role: 'assistant',
    ordinal: 1,
    content: 'Updated the file. [Outside file](/tmp/outside-source.ts:7)',
    status: 'done',
    nativeRefs: { provider: 'codex', sessionId: 'provider-session' },
    createdAt: now,
    updatedAt: now,
  }),
];
let session = contracts.WorkspaceSessionSchema.parse({
  schemaVersion: 1,
  workspaceId,
  tabs: [terminal, chat],
  activeTabId: 'terminal',
  tabGroups: [{ id: 'group', tabIds: ['terminal', 'chat'], activeTabId: 'terminal' }],
  mainLayout: { kind: 'leaf', groupId: 'group' },
  focusedGroupId: 'group',
  sidebar: {
    width: 300,
    visible: false,
    activeTabId: null,
    activeTool: 'file-explorer',
    tabIds: [],
  },
  updatedAt: now,
});
let otherSession = {
  ...session,
  workspaceId: 'fixture-other',
  tabs: [],
  activeTabId: null,
  tabGroups: session.tabGroups.map((group) => ({ ...group, tabIds: [], activeTabId: null })),
};
const pty = contracts.TerminalSessionSchema.parse({
  id: 'pty',
  runtimeInstanceId: 'runtime',
  workspaceId,
  tabId: 'terminal',
  paneId: 'pane',
  target: { kind: 'local' },
  state: 'running',
  cols: 80,
  rows: 24,
  cwd: '/tmp',
  createdAt: now,
});
const ptySecond = { ...pty, id: 'pty-second', paneId: 'pane-second' };
const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
app.setName('Hearth independent Tab UI regression');
app.setPath('userData', path.join(dir, 'profile'));
app.on('window-all-closed', () => {});
app
  .whenReady()
  .then(async () => {
    let threadReads = 0;
    const errors = [],
      ipcErrors = [],
      writes = [],
      hostReads = [],
      externalOpens = [],
      readySessions = new Set();
    let snapshotSequence = 0,
      delayNextDraft = false,
      finishContextSave,
      created = 0,
      checks = 0,
      windowCycles = 0;
    const timeout = setTimeout(
      () => {
        console.error('Timed out', errors);
        app.exit(1);
      },
      stress ? 180000 : 120000,
    );
    const main = new BrowserWindow({
      show: false,
      width: 1000,
      height: 800,
      webPreferences: {
        preload: path.join(dir, 'preload.cjs'),
        sandbox: true,
        contextIsolation: true,
        nodeIntegration: false,
        backgroundThrottling: false,
      },
    });
    const tuiFixture = terminalTui
      ? await require('./terminal-tui-fixture.cjs').createTerminalTuiFixture({
          root: path.resolve(__dirname, '../../..'),
          directory: dir,
          window: main,
          session: pty,
        })
      : undefined;
    const manager = new DetachedTabManager({
      main: () => main,
      showMain: () => main,
      session: async (id) => (id === 'fixture-other' ? otherSession : session),
      geometryFile: () => path.join(dir, 'geometry.json'),
    });
    main.webContents.setWindowOpenHandler((details) => manager.windowOpen(details));
    main.webContents.on('did-create-window', (child, details) =>
      manager.created(child, details.frameName),
    );
    main.webContents.on('console-message', (event) => {
      if (event.level === 'error') errors.push(event.message);
    });
    const handle = (channel, listener) =>
      ipcMain.handle(channel, async (event, ...args) => {
        if (event.sender !== main.webContents) {
          ipcErrors.push(channel);
          throw new Error('Untrusted desktop sender.');
        }
        return listener(event, ...args);
      });
    for (const name of [
      'open',
      'ready',
      'returned',
      'cancel',
      'focus',
      'restore',
      'control',
      'relocate',
    ])
      handle(`hearth:detached-tabs:${name}`, (_event, ...args) => manager[name](...args));
    handle('hearth:detached-tabs:closing', (_event, target, closing) =>
      manager.setClosing(target, closing),
    );
    handle('hearth:detached-tabs:header-regions', (_event, target, regions) =>
      manager.setHeaderRegions(target, contracts.DetachedHeaderRegionsSchema.parse(regions)),
    );
    handle('hearth:detached-tabs:focus-main', () => manager.focusMain());
    handle('hearth:detached-tabs:list', () => manager.list());
    handle('hearth:detached-tabs:flushed', (event, id, success) => manager.flushed(id, success));
    handle('hearth:ssh-connection:prompts', () => []);
    handle('hearth:ssh-connection:answer', (_event, input) => {
      main.webContents.send('hearth:ssh-connection:event', {
        type: 'ssh.prompt.closed',
        id: input.id,
      });
      return null;
    });
    handle('hearth:system:preferred-languages', () => ['en']);
    handle('hearth:system:set-application-icon-theme', () => null);
    handle('hearth:system:windows-header-appearance', (_event, appearance) => {
      for (const window of BrowserWindow.getAllWindows()) {
        if (window !== main)
          window.setTitleBarOverlay({
            ...appearance,
            height: Math.round(40 * window.webContents.getZoomFactor()),
          });
      }
      return null;
    });
    handle('hearth:system:windows-detached-maximized', (_event, target) =>
      manager.isMaximized(target),
    );
    handle('hearth:system:font-families', () => []);
    handle('hearth:project:list', () => [
      contracts.ProjectWithWorkspacesSchema.parse({
        project: {
          id: 'header-project',
          name: 'Hearth',
          rootPath: '/tmp',
          vcs: 'git',
          createdAt: now,
          updatedAt: now,
        },
        hostBindings: [
          {
            id: 'fixture-binding',
            projectId: 'header-project',
            host: { kind: 'ssh', connectionProfileId: 'fixture-host' },
            rootPath: '/tmp',
            workRootPath: null,
            vcs: 'git',
            state: 'ready',
            pathFlavor: 'posix',
            createdAt: now,
            updatedAt: now,
          },
        ],
        workspaces: [
          {
            id: workspaceId,
            projectId: 'header-project',
            bindingId: 'fixture-binding',
            path: '/tmp/header-workspace',
            branch: 'feature/header',
            head: null,
            isMainWorktree: false,
            availability: 'available',
            displayName: 'Header workspace',
          },
        ],
      }),
    ]);
    handle('hearth:application-session:get', () => ({
      schemaVersion: 1,
      currentProjectId: null,
      currentWorkspaceId: workspaceId,
      currentView: 'workspace',
      standaloneChatStatus: 'placeholder',
      updatedAt: now,
    }));
    handle('hearth:workspace-session:update', (_event, value) => {
      if (value.workspaceId === 'fixture-other') otherSession = value;
      else session = value;
      manager.observeSession(value);
      return value;
    });
    const provider = contracts.ProviderSettingsEntrySchema.parse({
      config: {
        instanceId: 'codex',
        kind: 'codex',
        displayName: 'Codex',
        enabled: true,
        binaryPath: 'codex',
        environmentBindings: [],
      },
      snapshot: {
        instanceId: 'codex',
        kind: 'codex',
        displayName: 'Codex',
        status: 'ready',
        installed: true,
        auth: { status: 'authenticated' },
        version: '1',
        models: [
          {
            id: 'model',
            name: 'Model',
            reasoning: false,
            isDefault: true,
            reasoningEfforts: [],
            serviceTiers: [],
            availability: 'available',
          },
        ],
        capabilities: { provider: 'codex', resume: true, features: [] },
        checkedAt: now,
      },
      terminalLaunchable: true,
      isDefault: true,
      maintenance: { methods: [], latestVersion: null, updateAvailable: false, checking: false },
    });
    handle('hearth:provider:host-request', (_event, input) => {
      hostReads.push(input);
      return input.method === 'provider.list'
        ? [{ ...provider, config: { ...provider.config, displayName: 'Remote Codex' } }]
        : [];
    });
    handle('hearth:provider:list', () => [provider]);
    handle('hearth:provider:application-settings:get', () => ({}));
    handle('hearth:provider:accounts:list', () => []);
    handle('hearth:provider:accounts:usage:list', () => []);
    handle('hearth:provider:skills:list', () => []);
    handle('hearth:provider:mcp:list', () => []);
    handle('hearth:terminal:create', (_event, input) => {
      created++;
      return {
        session: input.paneId === 'pane-second' ? ptySecond : pty,
        shellName: 'zsh',
        disposition: 'existing',
        agentRecovery: { status: 'none' },
      };
    });
    handle('hearth:terminal:get-snapshot', (_event, input) =>
      tuiFixture && input.sessionId === pty.id
        ? tuiFixture.snapshot()
        : {
            sessionId: input.sessionId,
            ansi: 'restored terminal output\r\n',
            cols: 80,
            rows: 24,
            throughSequence: 0,
            screen: 'normal',
            createdAt: now,
          },
    );
    handle('hearth:terminal:write', (_event, input) => {
      writes.push(input.sessionId);
      if (input.sessionId === pty.id) tuiFixture?.write(input.data);
      return null;
    });
    handle('hearth:terminal:ready', (_event, input) => {
      readySessions.add(input.sessionId);
      if (input.sessionId === pty.id) tuiFixture?.ready();
      return null;
    });
    handle('hearth:files:external:inspect', (_event, input) =>
      input.paths.map((absolutePath) => ({ path: absolutePath, pathKind: 'file' })),
    );
    handle('hearth:files:external:open', (_event, input) => {
      externalOpens.push(input);
      return null;
    });
    for (const [name, method] of [
      ['resize', 'resize'],
      ['set-visibility', 'visibility'],
      ['ack-data', 'acknowledge'],
    ])
      handle(`hearth:terminal:${name}`, (_event, input) => {
        if (input.sessionId === pty.id && tuiFixture) return tuiFixture[method](input) ?? null;
        return null;
      });
    if (tuiFixture)
      handle('hearth:clipboard:write-text', (_event, text) => {
        tuiFixture.copies.push(text);
        return null;
      });
    handle('hearth:chat:thread-states', () => []);
    handle('hearth:chat:thread-get', (_event, input) => {
      threadReads++;
      return {
        thread: { ...thread, id: input.threadId },
        messages: messages.map((message) => ({ ...message, threadId: input.threadId })),
        activities: [],
        snapshotSequence,
      };
    });
    handle('hearth:git:turn-changes', (_event, input) =>
      input.turnIds.map((turnId) => ({ turnId, state: 'ready', files: [] })),
    );
    handle('hearth:chat:session-access-inspect', () => ({ status: 'available' }));
    handle('hearth:chat:version-select', (_event, input) => {
      thread.id = input.variantThreadId;
      for (const message of messages) message.threadId = input.variantThreadId;
      session = {
        ...session,
        tabs: session.tabs.map((tab) =>
          tab.id === 'chat' ? { ...tab, threadId: input.variantThreadId } : tab,
        ),
      };
      return {
        workspaceSession: session,
        snapshot: { thread, messages, activities: [], snapshotSequence: ++snapshotSequence },
      };
    });
    handle('hearth:chat:draft-update', (_event, input) => {
      const save = () => {
        thread.draft = input.draft;
        thread.draftDocument = input.document;
        return { thread, messages, activities: [], snapshotSequence: ++snapshotSequence };
      };
      if (delayNextDraft) {
        delayNextDraft = false;
        return new Promise((resolve) => {
          finishContextSave = () => resolve(save());
        });
      }
      return save();
    });

    handle('hearth:workspace-session:get', (_event, id) =>
      id === 'fixture-other' ? otherSession : session,
    );
    handle('hearth:application-session:update', (_event, value) => value);
    handle('hearth:browser:shortcut-policy', () => null);
    handle('hearth:plugins:list', () => []);
    try {
      if (process.env.HEARTH_TAB_FIXTURE_FILE)
        await main.loadFile(process.env.HEARTH_TAB_FIXTURE_FILE);
      else await main.loadURL('http://127.0.0.1:5197/test/fixtures/shared-tab-host.html');
      for (
        let attempt = 0;
        attempt < 300 && !(await main.webContents.executeJavaScript('!!window.fixture'));
        attempt++
      )
        await wait(50);
      const projects = await main.webContents.executeJavaScript('window.hearth.listProjects()');
      const application = await main.webContents.executeJavaScript(
        'window.hearth.getApplicationSession()',
      );
      provider.snapshot.runtimeModes = ['codex-default', 'codex-full-access'];
      const data = {
        projects,
        application,
        workspaceSession: session,
        providerEntries: [provider],
        activeView: 'workbench',
      };
      main.show();
      main.focus();
      await main.webContents.executeJavaScript(`window.fixture.boot(${JSON.stringify(data)})`);
      // Start migration assertions after initial PTY hydration, so startup recovery is separate.
      const expectedReady = terminalTui ? 1 : 2;
      for (let attempt = 0; readySessions.size < expectedReady && attempt < 500; attempt++)
        await wait(20);
      assert.equal(readySessions.size, expectedReady, 'all panes finish initial hydration');
      if (tuiFixture) {
        await tuiFixture.verify();
        return;
      }
      const initialAttachments = created;
      const run = (code) => main.webContents.executeJavaScript(code);
      const checkDialogFocus = async (host) => {
        assert.ok(
          await host.webContents.executeJavaScript(
            `document.activeElement === document.querySelector('[role=dialog] input')`,
          ),
          'dialog autofocus reaches its own input',
        );
        await host.webContents.executeJavaScript(`(() => {
          const dialog=document.querySelector('[role=dialog]');
          const controls=[...dialog.querySelectorAll('input,button,[tabindex]')].filter(node=>node.tabIndex>=0&&!node.disabled&&node.getClientRects().length);
          window.__dialogControls=controls;
          controls.at(-1).focus();
        })()`);
        host.focus();
        host.webContents.sendInputEvent({ type: 'keyDown', keyCode: 'Tab' });
        await wait(30);
        assert.ok(
          await host.webContents.executeJavaScript(
            'document.activeElement===window.__dialogControls[0]',
          ),
          'Tab wraps to the first dialog control',
        );
        host.webContents.sendInputEvent({ type: 'keyDown', keyCode: 'Tab', modifiers: ['shift'] });
        await wait(30);
        assert.ok(
          await host.webContents.executeJavaScript(
            'document.activeElement===window.__dialogControls.at(-1)',
          ),
          'Shift+Tab wraps to the last dialog control',
        );
        await host.webContents.executeJavaScript(
          `document.querySelector('.xterm-helper-textarea').focus()`,
        );
        assert.ok(
          await host.webContents.executeJavaScript(
            `!!document.activeElement.closest('[role=dialog]')`,
          ),
          'focus remains trapped in the same document',
        );
        checks += 4;
      };

      const openTerminalMenu = async (host) => {
        await host.webContents.executeJavaScript(
          `document.querySelector('.terminal-host').dispatchEvent(new MouseEvent('contextmenu',{bubbles:true,clientX:120,clientY:160,button:2}))`,
        );
        await wait(80);
      };
      const openTerminalTitle = async (host) => {
        await openTerminalMenu(host);
        await host.webContents.executeJavaScript(
          `Array.from(document.querySelectorAll('[role=menuitem]')).find(item=>item.textContent.includes('Set Title')).click()`,
        );
        await wait(80);
      };
      const dismissWithEscape = async (host) => {
        host.focus();
        host.webContents.sendInputEvent({ type: 'keyDown', keyCode: 'Escape' });
        await wait(250);
      };
      const checkModalState = async (host, open, restoredPointerEvents = '') => {
        assert.deepEqual(
          await host.webContents.executeJavaScript(
            `({open:!!document.querySelector('[role=dialog]'),body:document.body.style.pointerEvents})`,
          ),
          { open, body: open ? 'none' : restoredPointerEvents },
        );
        checks++;
      };
      const openMainContext = async () => {
        await run(
          `window.fixture.requestChatContext(${JSON.stringify(workspaceId)},{kind:'terminal',label:'Native context',text:'Selected terminal text'})`,
        );
        await wait(100);
      };
      const checkMenuKeyboardNavigation = async (host) => {
        await openTerminalMenu(host);
        const count = await host.webContents.executeJavaScript(`(() => {
          window.__menuItems = [...document.querySelectorAll('[role=menuitem]')].filter(node => !node.hasAttribute('data-disabled'));
          window.__menuItems[0].focus();
          return window.__menuItems.length;
        })()`);
        assert.ok(count >= 4, 'menu includes multiple enabled navigation targets');
        checks++;
        host.focus();
        const press = async (keyCode, expectedIndex) => {
          host.webContents.sendInputEvent({ type: 'keyDown', keyCode });
          host.webContents.sendInputEvent({ type: 'keyUp', keyCode });
          await wait(50);
          assert.equal(
            await host.webContents.executeJavaScript(
              'window.__menuItems.indexOf(document.activeElement)',
            ),
            expectedIndex,
            `${keyCode} focuses the intended item in the presenting window`,
          );
          checks++;
        };
        await press('Down', 1);
        await press('Down', 2);
        await press('Up', 1);
        await press('End', count - 1);
        await press('Home', 0);
        // Menu-content navigation uses a separate focus helper from item roving focus.
        await host.webContents.executeJavaScript(`document.querySelector('[role=menu]').focus()`);
        await press('Home', 0);
        await host.webContents.executeJavaScript(`document.querySelector('[role=menu]').focus()`);
        await press('End', count - 1);
        // Repeated prefixes must cycle from the focused item in this document.
        await press('Home', 0);
        await press('S', 1);
        await press('S', 2);
        await dismissWithEscape(host);
      };
      const checkOutsideMenuClick = async (host) => {
        await openTerminalMenu(host);
        assert.ok(
          await host.webContents.executeJavaScript(`!!document.querySelector('[role=menu]')`),
        );
        host.focus();
        const [width, height] = host.getContentSize();
        host.webContents.sendInputEvent({
          type: 'mouseDown',
          x: width - 24,
          y: height - 24,
          button: 'left',
          clickCount: 1,
        });
        host.webContents.sendInputEvent({
          type: 'mouseUp',
          x: width - 24,
          y: height - 24,
          button: 'left',
          clickCount: 1,
        });
        await wait(200);
        assert.ok(
          await host.webContents.executeJavaScript(`!document.querySelector('[role=menu]')`),
          'native outside clicks dismiss the menu in its own document',
        );
        await openTerminalMenu(host);
        await host.webContents.executeJavaScript(
          `document.querySelector('.terminal-host').dispatchEvent(new PointerEvent('pointerdown',{bubbles:true,pointerType:'mouse',button:0}))`,
        );
        await wait(200);
        assert.ok(
          await host.webContents.executeJavaScript(`!document.querySelector('[role=menu]')`),
          'adopted nodes remain valid outside-click targets',
        );
        checks += 3;
      };

      for (const tabId of ['chat', 'terminal']) {
        console.log('Checking shared', tabId);
        const target = { workspaceId, tabId };
        // Named scenarios preserve ordering dependencies without tying behavior to stress counts.
        const scenarios =
          tabId === 'chat'
            ? ['editor', 'undo', 'workspace']
            : ['baseline', 'menus', 'workspace', 'dialog-return'];
        const runCycle = async (scenario) => {
          console.log('Scenario:', tabId, scenario);
          windowCycles++;
          await run(`window.fixture.open(${JSON.stringify(target)})`);
          await wait(30);
          const child = BrowserWindow.getAllWindows().find((window) => window !== main);
          assert.ok(child?.isVisible(), errors.join('\n'));
          checks++;
          assert.equal(child.getParentWindow(), null);
          checks++;
          const result = await run(`(() => {
          const child=Array.from(document.querySelectorAll('[data-tab-surface]')).find(node=>node.dataset.tabSurface===${JSON.stringify(tabId)});
          const old=window.__surface;
          const host=window.fixtureHost=window.fixtureHost || {};
          return true;
        })()`);
          // The test reads the adopted node from the opener's retained instance registry, through the real same-origin WindowProxy.
          const inspect = await run(`window.fixture.inspect(${JSON.stringify(target)})`);
          assert.ok(
            inspect.same &&
              inspect.sameEditor &&
              inspect.adopted &&
              inspect.opener &&
              inspect.header &&
              inspect.storeShared,
            JSON.stringify(inspect),
          );
          checks += 6;
          assert.equal(inspect.drag, 'drag');
          checks++;
          assert.equal(inspect.title, 'Hearth · Header workspace');
          checks++;
          assert.ok(
            tabId === 'chat' ? inspect.editor : inspect.terminal === 2,
            JSON.stringify(inspect),
          );
          checks++;
          if (scenario === 'editor') {
            if (process.platform === 'win32') {
              child.maximize();
              await wait(250);
              assert.equal(
                await child.webContents.executeJavaScript(
                  'document.querySelector("[data-detached-toggle-width]").disabled',
                ),
                true,
              );
              child.unmaximize();
              await wait(250);
              assert.equal(
                await child.webContents.executeJavaScript(
                  'document.querySelector("[data-detached-toggle-width]").disabled',
                ),
                false,
              );
              checks += 2;
            }
            const scrollBefore = await run(
              'window.fixture.store.getState().chatScrollByThread.thread',
            );
            assert.ok(
              await child.webContents.executeJavaScript(`(() => {
              const viewport=document.querySelector('[data-chat-viewport]');
              const nested=document.createElement('div');
              nested.style.cssText='height:30px;overflow:auto';
              const content=document.createElement('div');content.style.height='300px';nested.append(content);viewport.append(nested);nested.scrollTop=100;
              const scrollable=nested.scrollHeight>nested.clientHeight&&nested.scrollTop>0;
              nested.dispatchEvent(new WheelEvent('wheel',{bubbles:true,deltaY:-10}));
              nested.remove();
              const editor=document.createElement('div');editor.contentEditable='true';viewport.append(editor);
              editor.dispatchEvent(new KeyboardEvent('keydown',{bubbles:true,key:'ArrowUp'}));editor.remove();
              return scrollable;
            })()`),
              'fresh child nodes have a nested scroll range',
            );
            assert.deepEqual(
              await run('window.fixture.store.getState().chatScrollByThread.thread'),
              scrollBefore,
              'nested scroll and editor keys preserve Timeline following',
            );
            checks += 2;
            child.focus();
            await child.webContents.executeJavaScript(
              `document.querySelector('button[aria-label="Agent and model"]').click()`,
            );
            await wait(150);
            assert.ok(
              await child.webContents.executeJavaScript(
                "!!document.querySelector('[data-morph-popover-portal]')",
              ),
              'model picker stays in its host',
            );
            assert.ok(await run("!document.querySelector('[data-morph-popover-portal]')"));
            assert.ok(
              await child.webContents.executeJavaScript(`(() => {
              const bounds = document.querySelector('[data-morph-popover-portal]').getBoundingClientRect();
              return bounds.width > 0 && bounds.height > 0 && bounds.left >= 0 && bounds.top >= 0 && bounds.right <= innerWidth + 2 && bounds.bottom <= innerHeight + 2;
            })()`),
              'model panel fits the host viewport',
            );
            checks += 3;
            child.webContents.sendInputEvent({ type: 'keyDown', keyCode: 'Escape' });
            await wait(300);
            assert.ok(
              await child.webContents.executeJavaScript(
                "!document.querySelector('[data-morph-popover-portal]')",
              ),
            );
            checks++;
            const [initialWidth, initialHeight] = child.getContentSize();
            child.setContentSize(1100, 850);
            await wait(150);
            await child.webContents.executeJavaScript(
              `document.querySelector('button[aria-label="Access mode"]').click()`,
            );
            await wait(150);
            const initialOption = await child.webContents.executeJavaScript(
              'document.activeElement?.textContent',
            );
            child.focus();
            child.webContents.sendInputEvent({ type: 'keyDown', keyCode: 'Down' });
            await wait(30);
            assert.notEqual(
              await child.webContents.executeJavaScript('document.activeElement?.textContent'),
              initialOption,
              'list navigation reads host focus',
            );
            checks++;
            child.webContents.sendInputEvent({
              type: 'mouseDown',
              x: 950,
              y: 100,
              button: 'left',
              clickCount: 1,
            });
            child.webContents.sendInputEvent({
              type: 'mouseUp',
              x: 950,
              y: 100,
              button: 'left',
              clickCount: 1,
            });
            await wait(150);
            assert.equal(
              await child.webContents.executeJavaScript(
                `document.querySelector('button[aria-label="Access mode"]')?.getAttribute('aria-expanded')`,
              ),
              'false',
              'outside clicks close the host list',
            );
            checks++;
            child.setContentSize(initialWidth, initialHeight);
            await wait(100);

            await child.webContents.executeJavaScript(
              "window.__stylesheetBefore = document.querySelector('[data-opener-style]')",
            );
            await run("document.documentElement.setAttribute('data-host-style-probe', 'shared')");
            await wait(20);
            assert.ok(
              await child.webContents.executeJavaScript(
                "document.documentElement.getAttribute('data-host-style-probe') === 'shared' && window.__stylesheetBefore === document.querySelector('[data-opener-style]')",
              ),
              'root attributes sync without replacing stylesheets',
            );
            checks++;
            await run(`{
              const style = document.createElement('style');
              style.id = 'host-style-probe';
              style.textContent = ':root { --host-style-probe: 7; }';
              document.head.append(style);
            }`);
            await wait(20);
            assert.ok(
              await child.webContents.executeJavaScript(
                "getComputedStyle(document.documentElement).getPropertyValue('--host-style-probe').trim() === '7'",
              ),
              'head changes still synchronize stylesheets',
            );
            checks++;
            await run(`{
              document.getElementById('host-style-probe').remove();
              document.documentElement.removeAttribute('data-host-style-probe');
            }`);
            await run('window.fixture.editor().focus()');
            await child.webContents
              .executeJavaScript(`window.hearth.chat.getThread('thread')`)
              .then(
                () => assert.fail('child business IPC must be rejected'),
                () => {},
              );
            checks++;
          }
          if (scenario === 'workspace') {
            await run(`window.fixture.store.setState(state=>{
            const old=state.workspaceSession, id='fixture-other';
            return { projects:state.projects.map(project=>({...project,workspaces:[...project.workspaces,{...project.workspaces[0],id,bindingId:undefined,displayName:'Other workspace'}]})),
              application:{...state.application,currentWorkspaceId:id},workspaceSession:{...old,workspaceId:id,tabs:[],activeTabId:null,tabGroups:old.tabGroups.map(group=>({...group,tabIds:[],activeTabId:null}))} };
          })`);
            if (tabId === 'chat') {
              await run(
                `window.fixture.attachChatContext('thread',{id:'shared-context',kind:'terminal',label:'Output',text:'Retained output'})`,
              );
              assert.ok(
                await run(
                  `window.fixture.store.getState().chatThreads.thread.draftDocument.contexts.some(context=>context.id==='shared-context')`,
                ),
              );
              checks++;
              const prompt = {
                id: require('node:crypto').randomUUID(),
                generation: require('node:crypto').randomUUID(),
                connectionProfileId: 'fixture-host',
                kind: 'password',
                message: 'Fixture SSH password',
              };
              main.webContents.send('hearth:ssh-connection:event', { type: 'ssh.prompt', prompt });
              await wait(80);
              assert.ok(
                await child.webContents.executeJavaScript(
                  "document.querySelector('[role=dialog]')?.textContent.includes('Fixture SSH password')",
                ),
              );
              checks++;
              assert.ok(await run("!document.querySelector('[role=dialog]')"));
              checks++;
              child.webContents.sendInputEvent({ type: 'keyDown', keyCode: 'Escape' });
              await wait(250);
              assert.ok(
                await child.webContents.executeJavaScript(
                  "!document.querySelector('[role=dialog]')",
                ),
              );
              checks++;
            } else {
              child.focus();
              await child.webContents.executeJavaScript(
                "document.querySelector('.xterm-helper-textarea').focus()",
              );
              child.webContents.sendInputEvent({ type: 'char', keyCode: 'x' });
              await wait(50);
              assert.ok(writes.includes('pty'));
              checks++;
            }
            assert.equal(
              await run('window.fixture.store.getState().workspaceSession.workspaceId'),
              'fixture-other',
            );
            checks++;
            if (tabId === 'chat') {
              await child.webContents.executeJavaScript(
                `document.querySelector('.markdown-file-link').click()`,
              );
              for (let attempt = 0; !externalOpens.length && attempt < 100; attempt++)
                await wait(20);
              assert.deepEqual(externalOpens, [
                { workspaceId, absolutePath: '/tmp/outside-source.ts' },
              ]);
              assert.equal(
                await run('window.fixture.store.getState().workspaceSession.workspaceId'),
                workspaceId,
              );
              checks += 2;
              const browser = contracts.BrowserTabSchema.parse({
                id: 'annotation-browser',
                kind: 'browser',
                title: 'Annotation page',
                status: 'ready',
                workspaceId,
                url: 'https://example.com/page',
                profileId: 'default',
                viewport: { mode: 'fill' },
                zoom: 1,
                colorScheme: 'system',
                createdAt: now,
              });
              session = {
                ...session,
                tabs: [...session.tabs, browser],
                tabGroups: session.tabGroups.map((group) => ({
                  ...group,
                  tabIds: [...group.tabIds, browser.id],
                })),
              };
              await run(
                `window.fixture.store.setState(state=>({workspaceSessions:{...state.workspaceSessions,[${JSON.stringify(workspaceId)}]:${JSON.stringify(session)}}}))`,
              );
              await run(
                `window.fixture.attachChatContext('thread',window.fixture.annotationContext({id:'edit-annotation',sourceTabId:'annotation-browser',pageUrl:'https://example.com/page',pageTitle:'Example',comment:'Adjust spacing',elements:[{id:'element',selector:'div.card',domSelector:'#card',tagName:'div',htmlPreview:'<div id=card></div>',text:'',componentName:null,source:null,styles:'',rect:{x:1,y:2,width:20,height:10}}],regions:[],strokes:[],styleChanges:[],screenshot:null,createdAt:${JSON.stringify(now)}}))`,
              );
              await run(
                `window.fixture.store.setState({workspaceSession:${JSON.stringify(otherSession)}})`,
              );
              await wait(50);
              await child.webContents.executeJavaScript(
                `Array.from(document.querySelectorAll('button')).find(node=>node.textContent.includes('annotation')).click()`,
              );
              await wait(80);
              await child.webContents.executeJavaScript(
                `document.querySelector('button[aria-label="Edit annotation"]').click()`,
              );
              for (
                let attempt = 0;
                attempt < 100 &&
                (await run('window.fixture.store.getState().workspaceSession.activeTabId')) !==
                  'annotation-browser';
                attempt++
              )
                await wait(20);
              assert.equal(
                await run('window.fixture.store.getState().workspaceSession.workspaceId'),
                workspaceId,
              );
              assert.equal(
                await run('window.fixture.store.getState().workspaceSession.activeTabId'),
                'annotation-browser',
              );
              assert.equal(
                await run(
                  `window.fixture.browserState.getState().annotationEditByWorkspace[${JSON.stringify(workspaceId)}]?.tabId`,
                ),
                'annotation-browser',
              );
              checks += 3;
            }
          }
          if (scenario === 'editor') {
            await run("window.fixture.edit('First draft')");
            await wait(50);
            await run("window.fixture.edit('Second draft')");
            await wait(50);
            assert.equal(await run('window.fixture.editorText()'), 'Second draft');
            checks++;
          }
          if (scenario === 'undo') {
            assert.equal(await run('window.fixture.editorText()'), 'Second draft');
            checks++;
            await run('window.fixture.undo()');
            await wait(50);
            assert.equal(await run('window.fixture.editorText()'), 'First draft');
            checks++;
          }
          if (scenario === 'menus') {
            await checkMenuKeyboardNavigation(child);
            await checkOutsideMenuClick(child);
            await child.webContents.executeJavaScript(
              `document.querySelector('.terminal-host').dispatchEvent(new MouseEvent('contextmenu',{bubbles:true,clientX:120,clientY:160,button:2}))`,
            );
            await wait(80);
            assert.ok(
              await child.webContents.executeJavaScript("!!document.querySelector('[role=menu]')"),
            );
            checks++;
            assert.ok(await run("!document.querySelector('[role=menu]')"));
            checks++;
            await child.webContents.executeJavaScript(
              `Array.from(document.querySelectorAll('[role=menuitem]')).find(item=>item.textContent.includes('Set Title')).click()`,
            );
            await wait(80);
            assert.ok(
              await child.webContents.executeJavaScript(
                "!!document.querySelector('[role=dialog]')",
              ),
            );
            checks++;
            assert.ok(await run("!document.querySelector('[role=dialog]')"));
            checks++;
            await checkDialogFocus(child);
            // Dialogs in different native documents must keep independent stacks and body locks.
            await run(`document.body.style.pointerEvents='auto'`);
            await openMainContext();
            await checkModalState(main, true);
            await checkModalState(child, true);
            await dismissWithEscape(child);
            await checkModalState(child, false);
            await checkModalState(main, true);
            await dismissWithEscape(main);
            await checkModalState(main, false, 'auto');
            await checkModalState(child, false);
            await run(`document.body.style.pointerEvents=''`);
            // Closing the second window's dialog first must leave the first window's modal usable.
            await openTerminalTitle(child);
            await openMainContext();
            await dismissWithEscape(main);
            await checkModalState(main, false);
            await checkModalState(child, true);
            await dismissWithEscape(child);
            await checkModalState(child, false);
            // Preserve nesting within one document, including a prompt that follows native focus.
            await openTerminalTitle(child);
            await run(
              `window.fixture.store.getState().selectWorkspace(window.fixture.store.getState().projects.flatMap(project=>project.workspaces).find(workspace=>workspace.id===${JSON.stringify(workspaceId)}))`,
            );
            main.focus();
            await wait(50);
            const promptId = require('node:crypto').randomUUID();
            main.webContents.send('hearth:ssh-connection:event', {
              type: 'ssh.prompt',
              prompt: {
                id: promptId,
                generation: require('node:crypto').randomUUID(),
                connectionProfileId: 'fixture-host',
                kind: 'password',
                message: 'Concurrent authentication',
              },
            });
            await wait(100);
            await checkModalState(main, true);
            await checkModalState(child, true);
            child.focus();
            await wait(100);
            assert.equal(
              await child.webContents.executeJavaScript(
                `document.querySelectorAll('[role=dialog]').length`,
              ),
              2,
              'moving the authentication prompt preserves its underlying dialog',
            );
            checks++;
            main.webContents.send('hearth:ssh-connection:event', {
              type: 'ssh.prompt.closed',
              id: promptId,
            });
            await wait(250);
            await checkModalState(main, false);
            await checkModalState(child, true);
            await dismissWithEscape(child);
            await checkModalState(child, false);

            assert.ok(
              await child.webContents.executeJavaScript("!document.querySelector('[role=dialog]')"),
            );
            checks++;
            child.focus();
            await run("window.fixture.toast.error('Fixture feedback')");
            await wait(50);
            assert.ok(
              await child.webContents.executeJavaScript(
                "!!document.querySelector('[data-hearth-toaster]')",
              ),
            );
            checks++;
            assert.ok(await run("!document.querySelector('[data-hearth-toaster]')"));
            checks++;
          }
          if (scenario === 'undo' || scenario === 'baseline')
            fs.writeFileSync(
              path.join(require('node:os').tmpdir(), `hearth-shared-${tabId}.png`),
              (await child.webContents.capturePage()).toPNG(),
            );
          if (scenario === 'dialog-return') await openTerminalTitle(child);
          await manager.restore(target, true);
          assert.equal(manager.size, 0);
          checks++;
          if (scenario === 'dialog-return') {
            await checkModalState(main, true);
            await checkDialogFocus(main);
            await dismissWithEscape(main);
            await checkModalState(main, false);
          }
          if (scenario === 'menus') {
            await checkMenuKeyboardNavigation(main);
            await checkOutsideMenuClick(main);
            main.focus();
            await run(
              `document.querySelector('.terminal-host').dispatchEvent(new MouseEvent('contextmenu',{bubbles:true,clientX:120,clientY:160,button:2}))`,
            );
            await wait(80);
            await run(
              `Array.from(document.querySelectorAll('[role=menuitem]')).find(item=>item.textContent.includes('Set Title')).click()`,
            );
            await wait(80);
            await checkDialogFocus(main);
            main.webContents.sendInputEvent({ type: 'keyDown', keyCode: 'Escape' });
            await wait(250);
          }

          if (scenario === 'editor') {
            await run(`document.querySelector('button[aria-label="Agent and model"]').click()`);
            await wait(150);
            assert.ok(
              await run("!!document.querySelector('[data-morph-popover-portal]')"),
              'docked model picker still opens in Main',
            );
            checks++;
            main.focus();
            main.webContents.sendInputEvent({ type: 'keyDown', keyCode: 'Escape' });
            await wait(300);
            assert.ok(await run("!document.querySelector('[data-morph-popover-portal]')"));
            checks++;
          }
          assert.ok(
            await run(
              `window.__identity[${JSON.stringify(tabId)}].node.ownerDocument===document && window.__identity[${JSON.stringify(tabId)}].node.isConnected`,
            ),
          );
          checks++;
        };
        for (const scenario of scenarios) await runCycle(scenario);
        // Repetition checks adoption and restoration only; interactions already ran above.
        if (stress) {
          for (let iteration = 0; iteration < 20; iteration++) await runCycle('retention');
        }
      }
      thread.messageCount = 0;
      thread.draft = '';
      delete thread.draftDocument;
      messages.length = 0;
      await run(`window.fixture.store.setState(state => {
        const source = state.projects[0];
        const destination = source.workspaces.find(workspace => workspace.id === 'fixture-other');
        return {projects: [
          ...state.projects.map(project => ({
            ...project, workspaces: project.workspaces.filter(workspace => workspace.id !== 'fixture-other')
          })),
          {...source, id: 'other-project', name: 'Other project',
            workspaces: [{...destination, projectId: 'other-project'}]}
        ]};
      })`);
      await run(
        `window.fixture.store.setState(state=>({chatThreads:{...state.chatThreads,thread:{...state.chatThreads.thread,draft:'',draftDocument:undefined,snapshot:{...state.chatThreads.thread.snapshot,thread:${JSON.stringify(thread)},messages:[],activities:[]}}}}))`,
      );
      handle('hearth:chat:tab-move-empty', (_event, input) => {
        const tab = session.tabs.find((tab) => tab.id === input.tabId);
        session = {
          ...session,
          tabs: session.tabs.filter((tab) => tab.id !== input.tabId),
          tabGroups: session.tabGroups.map((group) => ({
            ...group,
            tabIds: group.tabIds.filter((id) => id !== input.tabId),
            activeTabId: 'terminal',
          })),
          activeTabId: 'terminal',
        };
        otherSession = {
          ...otherSession,
          tabs: [{ ...tab, workspaceId: 'fixture-other' }],
          tabGroups: otherSession.tabGroups.map((group) => ({
            ...group,
            tabIds: [input.tabId],
            activeTabId: input.tabId,
          })),
          activeTabId: input.tabId,
        };
        thread.workspaceId = 'fixture-other';
        return {
          sourceWorkspaceSession: session,
          targetWorkspaceSession: otherSession,
          snapshot: { thread, messages: [], activities: [], snapshotSequence: ++snapshotSequence },
        };
      });
      await run(`window.fixture.open({workspaceId:${JSON.stringify(workspaceId)},tabId:'chat'})`);
      const selected = await run('window.fixture.store.getState().workspaceSession.workspaceId');
      await run("window.fixture.store.getState().moveEmptyChatThread('thread','fixture-other')");
      assert.equal(manager.list()[0].workspaceId, 'fixture-other');
      checks++;
      const moved = await run("window.fixture.inspect({workspaceId:'fixture-other',tabId:'chat'})");
      assert.ok(moved.same && moved.sameEditor && moved.adopted, JSON.stringify(moved));
      checks += 3;
      assert.equal(
        await run('window.fixture.store.getState().workspaceSession.workspaceId'),
        selected,
      );
      checks++;
      await manager.restore({ workspaceId: 'fixture-other', tabId: 'chat' }, true);
      for (let attempt = 0; manager.size && attempt < 100; attempt++) await wait(10);
      assert.equal(manager.size, 0, 'return action restores the relocated Chat');
      assert.equal(
        await run('window.fixture.store.getState().workspaceSession.workspaceId'),
        'fixture-other',
        'return action selects the destination Workspace',
      );
      assert.equal(
        await run('window.fixture.store.getState().workspaceSession.activeTabId'),
        'chat',
      );
      assert.equal(
        await run('window.fixture.store.getState().application.currentProjectId'),
        'other-project',
      );
      assert.ok(
        await run(`{
          const surface = document.querySelector('[data-workspace-retained-surface="chat"]');
          surface && !surface.inert && getComputedStyle(surface).visibility === 'visible';
        }`),
        'relocated Chat stays ready and visible after returning to Main',
      );
      checks += 5;
      await run("window.fixture.open({workspaceId:'fixture-other',tabId:'chat'})");
      BrowserWindow.getAllWindows()
        .find((window) => window !== main)
        .close();
      for (let attempt = 0; manager.size && attempt < 100; attempt++) await wait(10);
      assert.equal(
        await run(
          "window.fixture.store.getState().workspaceSessions['fixture-other'].tabs.some(tab => tab.id === 'chat')",
        ),
        false,
      );
      assert.equal(
        manager.size,
        0,
        'closing a floating resource cannot leave an empty native window',
      );
      checks++;
      assert.equal(threadReads, 1, 'window moves must not reload the Chat snapshot');
      checks++;
      assert.equal(created, initialAttachments, 'window moves must not reattach a PTY');
      checks++;
      assert.equal(
        await run('window.fixture.instances.size'),
        2,
        'docking preserves each Terminal instance',
      );
      checks++;
      assert.ok(
        // Chromium defers undelivered resize observations to the next paint during adoption.
        // Report these diagnostics below; DOM, editor and PTY assertions remain strict.
        errors.filter(
          (error) =>
            !error.includes('flushSync') &&
            error !== 'ResizeObserver loop completed with undelivered notifications.',
        ).length === 0,
        errors.join('\n'),
      );
      checks++;
      console.log(
        `Shared Tab UI regression: ${checks} checks passed (${created - initialAttachments} PTY reattaches during ${windowCycles} scenario/stress window cycles).`,
      );
      if (errors.length) console.log('Renderer warnings:', errors);
    } finally {
      tuiFixture?.dispose();
      clearTimeout(timeout);
      manager.shutdown();
      main.destroy();
    }
  })
  .then(() => app.quit())
  .catch((error) => {
    console.error(error);
    app.exit(1);
  });
