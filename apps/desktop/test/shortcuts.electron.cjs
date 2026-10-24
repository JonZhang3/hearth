require('../../../scripts/require-window-tests.cjs')();
// Start Renderer Vite on 5174. Bundle BrowserGuestManager and application-menu with Bun,
// then provide their paths in HEARTH_SHORTCUT_TEST_MANAGER and HEARTH_SHORTCUT_TEST_MENU.
const { app, BrowserWindow, ipcMain, Menu } = require('electron');
const path = require('node:path');
const fs = require('node:fs');
const os = require('node:os');
const { BrowserGuestManager } = require(process.env.HEARTH_SHORTCUT_TEST_MANAGER);
const directory = fs.mkdtempSync(path.join(os.tmpdir(), 'hearth-shortcuts-'));
app.setPath('userData', directory);
app.setName('Hearth Keyboard Regression');
const guests = new BrowserGuestManager(path.join(directory, 'artifacts'));
let window;
let guest;
const timer = setTimeout(() => {
  console.error('SHORTCUTS: timeout');
  app.exit(1);
}, 60000);
app.whenReady().then(async () => {
  const { createApplicationMenuTemplate } = require(process.env.HEARTH_SHORTCUT_TEST_MENU);
  Menu.setApplicationMenu(
    Menu.buildFromTemplate(createApplicationMenuTemplate(true, process.platform)),
  );
  window = new BrowserWindow({
    width: 1200,
    height: 850,
    webPreferences: {
      contextIsolation: true,
      nodeIntegration: false,
      webviewTag: true,
      preload: path.join(__dirname, 'shortcuts.preload.cjs'),
    },
  });
  window.webContents.on('console-message', (event) => {
    if (event.level >= 2) console.error(event.message);
  });
  window.webContents.on('before-input-event', (_event, input) =>
    window.webContents.setIgnoreMenuShortcuts(
      guests.suppressHostMenuShortcut(window.webContents, input),
    ),
  );
  ipcMain.handle('test:shortcut-policy', (event, policy) => {
    guests.setShortcutPolicy(event.sender, policy);
    return null;
  });
  ipcMain.handle('test:storage-window', async (_event, key, value) => {
    const other = new BrowserWindow({
      show: false,
      webPreferences: {
        contextIsolation: true,
        preload: path.join(__dirname, 'shortcuts.preload.cjs'),
      },
    });
    await other.loadURL('http://127.0.0.1:5174/test/shortcuts.html?storage-window');
    await other.webContents.executeJavaScript(
      `localStorage.setItem(${JSON.stringify(key)}, ${JSON.stringify(value)})`,
    );
    other.destroy();
  });
  ipcMain.handle('test:register', async (event, input) => {
    guest = require('electron').webContents.fromId(input.webContentsId);
    await guests.register(event.sender, input);
  });
  ipcMain.handle('test:input', async (_event, input, guestInput) => {
    const contents = guestInput ? guest : window.webContents;
    if (guestInput) contents.focus();
    else {
      window.focus();
      contents.focus();
    }
    contents.sendInputEvent({ ...input, type: 'keyDown' });
    contents.sendInputEvent({ ...input, type: 'keyUp' });
  });
  ipcMain.on('test:finished', async (_event, result) => {
    clearTimeout(timer);
    console.log('SHORTCUTS:' + JSON.stringify(result));
    const screenshot = await window.webContents.capturePage();
    fs.writeFileSync(path.join(directory, 'settings.png'), screenshot.toPNG());
    console.log('SHORTCUTS:screenshot ' + path.join(directory, 'settings.png'));
    app.exit(result.error ? 1 : 0);
  });
  await window.loadURL('http://127.0.0.1:5174/test/shortcuts.html');
});
