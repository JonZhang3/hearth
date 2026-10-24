require('../../../scripts/require-window-tests.cjs')();
const { app, BrowserWindow, ipcMain, webContents } = require('electron');
const assert = require('node:assert/strict');
const { mkdtempSync, rmSync } = require('node:fs');
const { join } = require('node:path');
const directory = mkdtempSync(join(require('node:os').tmpdir(), 'hearth-switcher-native-'));
require('node:child_process').execFileSync('bun', [
  'build',
  join(__dirname, '../src/main/browser-guest-manager.ts'),
  '--target=node',
  '--format=cjs',
  '--external=electron',
  '--outfile',
  join(directory, 'browser-manager.cjs'),
]);
const { BrowserGuestManager } = require(join(directory, 'browser-manager.cjs'));
const browserGuests = new BrowserGuestManager(directory);
app.setPath('userData', directory);
app.setName('Hearth Tab Switcher Test');
const delay = (ms = 100) => new Promise((resolve) => setTimeout(resolve, ms));
let main, child;
async function state() {
  return main.webContents.executeJavaScript('window.tabSwitcherFixture.state()');
}
async function press(window, keyCode, type = 'keyDown', modifiers = ['control']) {
  window.webContents.sendInputEvent({ type, keyCode, modifiers });
  await delay();
}
async function waitFor(check) {
  for (let i = 0; i < 100; i++) {
    if (await check()) return;
    await delay();
  }
  throw new Error('Native switcher condition timed out');
}
const timeout = setTimeout(() => {
  console.error('Native switcher timed out');
  app.exit(1);
}, 45_000);
app
  .whenReady()
  .then(async () => {
    main = new BrowserWindow({
      width: 1000,
      height: 750,
      show: true,
      webPreferences: {
        contextIsolation: true,
        nodeIntegration: false,
        webviewTag: true,
        preload: join(__dirname, 'tab-switcher.preload.cjs'),
      },
    });
    ipcMain.handle('switcher:policy', (event, value) =>
      browserGuests.setShortcutPolicy(event.sender, value),
    );
    ipcMain.handle('switcher:register', (event, webContentsId) =>
      browserGuests.register(event.sender, {
        tabId: 'browser-fixture',
        workspaceId: 'switcher-fixture',
        webContentsId,
        partition: 'hearth-browser-private-switcher-fixture',
        zoom: 1,
        colorScheme: 'light',
      }),
    );
    ipcMain.handle('switcher:focus', (event, target) => {
      if (event.sender !== main.webContents) throw new Error('Untrusted fixture sender');
      (target === 'main' ? main : child).focus();
    });
    main.webContents.setWindowOpenHandler(() => ({
      action: 'allow',
      overrideBrowserWindowOptions: { show: true },
    }));
    main.webContents.on('did-create-window', (window) => {
      child = window;
    });
    await main.loadURL('http://127.0.0.1:5174/test/tab-switcher.html?native');
    await waitFor(() =>
      main.webContents.executeJavaScript('Boolean(window.tabSwitcherFixture?.ready)'),
    );
    main.focus();
    await main.webContents.executeJavaScript('document.querySelector("textarea").focus()');
    await press(main, 'Tab');
    assert.equal((await state()).open, true);
    await press(main, 'Tab');
    assert.equal((await state()).selected, 2);
    await press(main, 'Control', 'keyUp', []);
    assert.equal((await state()).open, false);
    assert.equal((await state()).activated.length, 1);
    await press(main, 'Tab');
    await press(main, 'Escape', 'keyDown', []);
    assert.equal((await state()).open, false);
    assert.equal((await state()).activated.length, 1);
    await main.webContents.executeJavaScript('window.tabSwitcherFixture.openChild()');
    await waitFor(() => Boolean(child));
    child.focus();
    await waitFor(() => child.webContents.executeJavaScript('document.hasFocus()'));
    await delay();
    await press(child, 'Tab');
    assert.equal((await state()).open, true);
    assert.equal(
      await child.webContents.executeJavaScript(
        'Boolean(document.querySelector("[data-tab-switcher]"))',
      ),
      true,
    );
    await press(child, 'Control', 'keyUp', []);
    await waitFor(() => main.isFocused());
    assert.equal((await state()).open, false);
    await main.webContents.executeJavaScript('window.tabSwitcherFixture.preferDetached()');
    await press(main, 'Tab');
    await press(main, 'Control', 'keyUp', []);
    await waitFor(() => child.isFocused());
    await press(child, 'Tab');
    assert.equal((await state()).open, true);
    main.focus();
    await waitFor(async () => !(await state()).open);
    await main.webContents.executeJavaScript('window.tabSwitcherFixture.openBrowser()');
    const guestId = await main.webContents.executeJavaScript(
      'document.querySelector("webview").getWebContentsId()',
    );
    const guest = webContents.fromId(guestId);
    main.focus();
    await main.webContents.executeJavaScript('document.querySelector("webview").focus()');
    await delay();
    guest.sendInputEvent({ type: 'keyDown', keyCode: 'Tab', modifiers: ['control'] });
    await waitFor(async () => (await state()).open);
    // The production overlay takes DOM focus from the guest; release belongs to its owner.
    await press(main, 'Control', 'keyUp', []);
    await waitFor(async () => !(await state()).open);
    main.focus();
    await main.webContents.executeJavaScript('document.querySelector("webview").focus()');
    guest.sendInputEvent({ type: 'keyDown', keyCode: 'Tab', modifiers: ['control'] });
    await waitFor(async () => (await state()).open);
    guest.sendInputEvent({
      type: 'keyDown',
      keyCode: 'Tab',
      modifiers: ['control'],
      isAutoRepeat: true,
    });
    await waitFor(async () => (await state()).selected === 2);
    await press(main, 'Control', 'keyUp', []);
    await waitFor(async () => !(await state()).open);
    console.log(
      'TAB_SWITCHER_NATIVE:PASS native input, release, Escape, cross-window focus, blur and Browser guest release/repeat',
    );
  })
  .then(
    () => finish(0),
    (error) => {
      console.error(error);
      finish(1);
    },
  );
function finish(code) {
  clearTimeout(timeout);
  child?.destroy();
  main?.destroy();
  app.exit(code);
}
app.on('quit', () => rmSync(directory, { recursive: true, force: true }));
