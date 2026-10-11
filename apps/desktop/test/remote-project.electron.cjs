const { app, BrowserWindow } = require('electron');
const { mkdtempSync, rmSync, mkdirSync, writeFileSync } = require('node:fs');
const { tmpdir } = require('node:os');
const { join } = require('node:path');
const directory = mkdtempSync(join(tmpdir(), 'hearth-remote-project-ui-'));
app.setPath('userData', directory);
let window;
const timeout = setTimeout(() => finish('Remote project UI timeout'), 30000);
function finish(error) {
  clearTimeout(timeout);
  window?.destroy();
  rmSync(directory, { recursive: true, force: true });
  if (error) console.error(error);
  app.exit(error ? 1 : 0);
}
app
  .whenReady()
  .then(async () => {
    window = new BrowserWindow({
      show: false,
      width: 1000,
      height: 800,
      webPreferences: { contextIsolation: true, nodeIntegration: false },
    });
    window.webContents.on('console-message', async (event) => {
      if (event.message === 'REMOTE_PROJECT_UI: PREVIEW') {
        const output = join(process.cwd(), 'output/playwright/remote-project');
        mkdirSync(output, { recursive: true });
        writeFileSync(join(output, 'ssh-sources.png'), (await window.capturePage()).toPNG());
        await window.webContents.executeJavaScript('window.resumeRemoteProjectVerification()');
      }
      if (event.message.startsWith('REMOTE_PROJECT_UI: FAIL')) finish(event.message);
      if (event.message === 'REMOTE_PROJECT_UI: PASS') {
        console.log(event.message);
        finish();
      }
    });
    await window.loadURL('http://127.0.0.1:5187/test/remote-project.html');
  })
  .catch(finish);
