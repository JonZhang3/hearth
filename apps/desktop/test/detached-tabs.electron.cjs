// Visible window automation is opt-in; use test:tabs for routine headless regression.
if (process.env.HEARTH_RUN_WINDOW_TESTS !== '1') {
  console.log(
    'Skipped visible window tests. Use bun run test:tabs:native, test:tabs:spaces or test:tabs:ui.',
  );
  process.exit(0);
}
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
if (process.platform === 'darwin') {
  execFileSync('node', [path.join(__dirname, '../scripts/build-window-header-macos.cjs')], {
    stdio: 'inherit',
  });
  app.setAppPath(path.join(__dirname, '..'));
}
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
      check(
        child.isFullScreenable() === (process.platform === 'darwin'),
        'native full-screen capability',
      );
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
      // Opt in because this switches real macOS Spaces and requires the Xcode CLI tools.
      if (process.platform === 'darwin' && process.env.HEARTH_TEST_FULLSCREEN === '1') {
        const source = path.join(dir, 'onscreen.swift');
        const observer = path.join(dir, 'onscreen');
        fs.writeFileSync(
          source,
          `import CoreGraphics
import Foundation
let windows = CGWindowListCopyWindowInfo(.optionOnScreenOnly, kCGNullWindowID) as? [[String: Any]] ?? []
let ids = windows.compactMap { $0[kCGWindowNumber as String] as? UInt32 }
print(String(data: try JSONSerialization.data(withJSONObject: ids), encoding: .utf8)!)
`,
        );
        execFileSync('xcrun', ['swiftc', source, '-o', observer]);
        const onScreen = (window) => {
          const id = Number(window.getMediaSourceId().split(':')[1]);
          return JSON.parse(execFileSync(observer, { encoding: 'utf8' })).includes(id);
        };
        const until = async (predicate, label) => {
          for (let attempt = 0; attempt < 100; attempt++) {
            if (predicate()) return;
            await new Promise((resolve) => setTimeout(resolve, 100));
          }
          assert.fail(
            `${label}: ${JSON.stringify(
              BrowserWindow.getAllWindows().map((window) => ({
                id: window.getMediaSourceId(),
                bounds: window.getBounds(),
                onScreen: onScreen(window),
                focused: window.isFocused(),
                fullscreen: window.isFullScreen(),
              })),
            )}`,
          );
        };
        main.show();
        await new Promise((resolve, reject) => {
          const timeout = setTimeout(() => reject(new Error('Full screen timed out')), 10_000);
          main.once('enter-full-screen', () => {
            clearTimeout(timeout);
            resolve();
          });
          main.setFullScreen(true);
        });
        for (const kind of ['chat', 'terminal']) {
          await until(() => onScreen(main), 'Main must start on its full-screen Space');
          // On-screen membership changes before the Space transition animation finishes.
          await new Promise((resolve) => setTimeout(resolve, 1000));
          session = {
            ...session,
            tabs: [{ id: 'chat', kind, status: 'ready', threadId: 'thread', title: kind }],
          };
          const fullscreenTicket = await manager.open(target);
          await main.webContents.executeJavaScript(
            `void window.open('about:blank',${JSON.stringify(fullscreenTicket)})`,
          );
          const detached = BrowserWindow.getAllWindows().find((window) => window !== main);
          manager.ready(target, fullscreenTicket);
          await until(
            () => onScreen(detached) && !onScreen(main),
            `${kind} must appear on a desktop outside Main's full-screen Space`,
          );
          check(main.isFullScreen(), `${kind} leaves Main full screen`);
          check(detached.isFullScreenable(), `${kind} supports native full screen`);
          check(detached.isMaximizable(), `${kind} enables the green button`);
          check(!detached.isVisibleOnAllWorkspaces(), `${kind} belongs to one desktop`);
          check(detached.isFocused(), `${kind} receives focus on the desktop`);
          const returning = manager.restore(target, true);
          check(manager.list()[0].phase === 'returning', `${kind} requests DOM return`);
          manager.returned(target);
          await returning;
          await until(() => onScreen(main), `${kind} close returns to Main's full-screen Space`);
          check(main.isFullScreen(), `${kind} returns without leaving full screen`);
        }
      }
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
