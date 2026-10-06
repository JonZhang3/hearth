// From the repo root with Renderer Vite serving apps/desktop on port 5187:
// apps/desktop/node_modules/.bin/electron apps/desktop/test/provider-updates.electron.cjs
const { app, BrowserWindow } = require('electron');
const { mkdtempSync, mkdirSync, rmSync, writeFileSync } = require('node:fs');
const { tmpdir } = require('node:os');
const path = require('node:path');
const directory = mkdtempSync(path.join(tmpdir(), 'hearth-provider-updates-'));
app.setPath('userData', directory);
let window;
const timer = setTimeout(() => {
  console.error('PROVIDER_UPDATES_UI: timed out');
  finish(1);
}, 60000);
function finish(code) {
  clearTimeout(timer);
  window?.destroy();
  rmSync(directory, { recursive: true, force: true });
  app.exit(code);
}
app
  .whenReady()
  .then(async () => {
    window = new BrowserWindow({
      width: 900,
      height: 700,
      webPreferences: { contextIsolation: true, nodeIntegration: false },
    });
    window.webContents.on('console-message', async (event) => {
      if (event.level === 'error') console.error(event.message);
      if (event.message.startsWith('PROVIDER_UPDATES_UI: FAIL')) {
        console.error(event.message);
        finish(1);
      }
      if (event.message !== 'PROVIDER_UPDATES_UI: READY') return;
      try {
        const output = path.resolve('output/playwright/provider-updates');
        mkdirSync(output, { recursive: true });
        const paint = () =>
          window.webContents.executeJavaScript(
            'new Promise(resolve => requestAnimationFrame(() => setTimeout(resolve, 250)))',
          );
        await window.webContents.executeJavaScript('document.activeElement?.blur()');
        await paint();
        writeFileSync(path.join(output, 'dark.png'), (await window.capturePage()).toPNG());
        await window.webContents.executeJavaScript(
          'document.documentElement.classList.remove("dark")',
        );
        await paint();
        writeFileSync(path.join(output, 'light.png'), (await window.capturePage()).toPNG());
        await window.webContents.executeJavaScript(
          'document.querySelector("[data-provider-updates] [data-slot=collapsible-trigger]").click()',
        );
        await paint();
        writeFileSync(
          path.join(output, 'light-collapsed.png'),
          (await window.capturePage()).toPNG(),
        );
        await window.webContents.executeJavaScript(
          'document.documentElement.classList.add("dark")',
        );
        await paint();
        writeFileSync(
          path.join(output, 'dark-collapsed.png'),
          (await window.capturePage()).toPNG(),
        );
        console.log('PROVIDER_UPDATES_UI: PASS');
        finish(0);
      } catch (error) {
        console.error(error);
        finish(1);
      }
    });
    await window.loadURL('http://127.0.0.1:5187/test/provider-updates.html');
  })
  .catch((error) => {
    console.error(error);
    finish(1);
  });
