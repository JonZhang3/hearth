// Native capabilities are issued to the trusted opener; children never receive business state.
const { app, BrowserWindow } = require('electron');
const { execFileSync } = require('node:child_process');
const fs = require('node:fs'),
  path = require('node:path'),
  assert = require('node:assert/strict');
const dir = fs.mkdtempSync(path.join(require('node:os').tmpdir(), 'hearth-native-host-'));
execFileSync('bun', [
  'build',
  path.join(__dirname, '../src/main/detached-tab-manager.ts'),
  '--target=node',
  '--format=cjs',
  '--external=electron',
  '--outfile',
  path.join(dir, 'manager.cjs'),
]);
const { DetachedTabManager } = require(path.join(dir, 'manager.cjs'));
app.on('window-all-closed', () => {});
app
  .whenReady()
  .then(async () => {
    const main = new BrowserWindow({
      show: false,
      webPreferences: { sandbox: true, contextIsolation: true, nodeIntegration: false },
    });
    const target = { workspaceId: 'workspace', tabId: 'chat' };
    let session = {
      workspaceId: 'workspace',
      tabs: [{ id: 'chat', kind: 'chat', status: 'ready', threadId: 'thread', title: 'Chat' }],
    };
    const manager = new DetachedTabManager({
      main: () => main,
      showMain: () => main,
      session: async () => session,
      geometryFile: () => path.join(dir, 'geometry.json'),
    });
    main.webContents.setWindowOpenHandler((details) => manager.windowOpen(details));
    main.webContents.on('did-create-window', (child, details) =>
      manager.created(child, details.frameName),
    );
    const messages = [];
    const send = main.webContents.send.bind(main.webContents);
    main.webContents.send = (...args) => {
      messages.push(args);
      send(...args);
    };
    let checks = 0;
    const check = (value, label) => {
      assert.ok(value, label);
      checks++;
    };
    try {
      await main.loadURL('data:text/html,<body>Shared opener</body>');
      check(
        await main.webContents.executeJavaScript(
          "window.open('https://example.com','unissued')===null",
        ),
        'unissued child denied',
      );
      const ticket = await manager.open(target);
      check(typeof ticket === 'string', 'native window ticket');
      check(
        await main.webContents.executeJavaScript(
          `(()=>{const child=window.open('about:blank',${JSON.stringify(ticket)});window.child=child;return child.document.body!==null && child.opener===window})()`,
        ),
        'same-origin shared host',
      );
      const child = BrowserWindow.getAllWindows().find((window) => window !== main);
      check(child.getParentWindow() === null, 'independent native window');
      check(!child.isFullScreenable(), 'full screen disabled');
      check(!child.isVisible(), 'hidden until presentation ready');
      check(
        manager.windowOpen({ url: 'about:blank', frameName: ticket }).action === 'deny',
        'single-use ticket',
      );
      manager.ready(target, 'obsolete-ticket');
      check(!child.isVisible(), 'stale readiness cannot present another opening');
      manager.cancel(target, 'obsolete-ticket');
      check(manager.size === 1, 'stale cancellation cannot remove another opening');
      manager.ready(target);
      check(
        manager.windowForThread('thread') === child,
        'native pickers follow their resource window',
      );
      check(child.isVisible(), 'ready shows window');
      const rejected = manager.restore(target, true);
      manager.returned(target, false);
      await assert.rejects(rejected);
      checks++;
      check(
        !child.isDestroyed() && manager.list()[0].phase === 'detached',
        'failed docking preserves native host',
      );
      const returning = manager.restore(target, true);
      check(!child.isDestroyed(), 'native close waits for DOM return');
      check(
        messages.some(([channel]) => channel === 'hearth:detached-tabs:return'),
        'return requested only in opener',
      );
      manager.returned(target);
      await returning;
      check(child.isDestroyed(), 'destroy after returned acknowledgment');
      check(manager.size === 0, 'no stale native registration');
      await manager.open(target);
      manager.cancel(target);
      check(manager.size === 0, 'cancel preparing host');
      const freeze = manager.prepareShutdown(true);
      const id = messages.findLast(([channel]) => channel === 'hearth:detached-tabs:flush')[1];
      manager.flushed(id, false);
      await assert.rejects(freeze);
      checks++;
      check(
        messages.some(
          ([channel, value]) => channel === 'hearth:detached-tabs:freeze' && value === false,
        ),
        'failed save unfreezes editing',
      );
      check(typeof (await manager.open(target)) === 'string', 'failed save permits future windows');
      manager.cancel(target);
      console.log(`Native shared Tab lifecycle: ${checks} checks passed.`);
    } finally {
      manager.shutdown();
      main.destroy();
    }
    app.quit();
  })
  .catch((error) => {
    console.error(error);
    app.exit(1);
  });
