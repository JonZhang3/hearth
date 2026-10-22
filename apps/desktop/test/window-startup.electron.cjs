// Run with Electron on Windows; uses a separate temporary profile and no app Runtime.
const { app, BrowserWindow } = require('electron');
const { execFileSync } = require('node:child_process');
const { mkdtempSync } = require('node:fs');
const { tmpdir } = require('node:os');
const path = require('node:path');
const assert = require('node:assert/strict');
const profile = mkdtempSync(path.join(tmpdir(), 'hearth-window-startup-'));
app.setPath('userData', profile);
// Keep Electron alive between the normal and maximized startup cases.
app.on('window-all-closed', () => {});
const helper = path.join(profile, 'window-startup.cjs');
execFileSync(
  'bun',
  [
    'build',
    path.join(__dirname, '../src/main/window-startup.ts'),
    '--target=node',
    '--format=cjs',
    '--outfile',
    helper,
  ],
  { windowsHide: true },
);
const { showMainWindowWhenReady } = require(helper);
const delay = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const timer = setTimeout(() => {
  console.error('Window startup regression timed out');
  app.exit(1);
}, 20000);

app
  .whenReady()
  .then(async () => {
    if (process.platform !== 'win32') throw Error('This regression requires Windows.');
    for (const maximized of [false, true]) {
      const window = new BrowserWindow({
        width: 900,
        height: 650,
        show: false,
        title: 'Hearth startup lifecycle regression',
        titleBarStyle: 'hidden',
        titleBarOverlay: { color: '#00000000', symbolColor: '#eeeeee', height: 40 },
        webPreferences: { sandbox: true, contextIsolation: true },
      });
      let ready = false;
      const shows = [];
      window.prependOnceListener('ready-to-show', () => {
        ready = true;
      });
      window.on('show', () => shows.push({ ready, maximized: window.isMaximized() }));
      showMainWindowWhenReady(window, maximized);
      await delay(200);
      assert.equal(
        window.isVisible(),
        false,
        'must not show an unpainted native frame before navigation',
      );
      assert.deepEqual(shows, []);
      await window.loadURL(
        'data:text/html,<html><body style="margin:0;background:%23262624;color:white">Hearth startup surface</body></html>',
      );
      for (let i = 0; i < 100 && !shows.length; i++) await delay(20);
      assert.equal(shows.length, 1, 'a painted window must become visible exactly once');
      assert.ok(
        shows.every((show) => show.ready),
        'all show events must occur after ready-to-show',
      );
      assert.equal(window.isVisible(), true);
      assert.equal(window.isMaximized(), maximized);
      assert.equal(
        BrowserWindow.getAllWindows().length,
        1,
        'startup must own only one application window',
      );
      console.log('WINDOW_STARTUP passed ' + JSON.stringify({ maximized, shows }));
      window.destroy();
    }
    clearTimeout(timer);
    app.exit(0);
  })
  .catch((error) => {
    console.error(error);
    clearTimeout(timer);
    app.exit(1);
  });
