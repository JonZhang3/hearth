// Run against the isolated Vite fixture without the application profile or a debug port.
const { app, BrowserWindow } = require('electron');
const { mkdtempSync, rmSync, writeFileSync } = require('node:fs');
const { tmpdir } = require('node:os');
const path = require('node:path');
const directory = mkdtempSync(path.join(tmpdir(), 'hearth-branch-ui-'));
app.setName('Hearth Branch Regression');
app.setPath('userData', directory);
app
  .whenReady()
  .then(async () => {
    const window = new BrowserWindow({
      width: 1100,
      height: 850,
      show: false,
      webPreferences: { contextIsolation: true, nodeIntegration: false },
    });
    const timer = setTimeout(() => {
      console.error('Chat branching fixture timed out');
      app.exit(1);
    }, 60000);
    window.webContents.on('console-message', async (event) => {
      if (event.message === 'CHAT_BRANCHING:EDIT_READY') {
        const capture = await window.webContents.capturePage();
        writeFileSync(path.join(tmpdir(), 'hearth-chat-branching-edit.png'), capture.toPNG());
        const wasDark = await window.webContents.executeJavaScript(
          'document.documentElement.classList.contains("dark")',
        );
        await window.webContents.executeJavaScript(
          'window.branchCaptureTheme("dark"); new Promise(resolve => setTimeout(resolve, 250))',
        );
        const darkCapture = await window.webContents.capturePage();
        writeFileSync(
          path.join(tmpdir(), 'hearth-chat-branching-edit-dark.png'),
          darkCapture.toPNG(),
        );
        if (!wasDark)
          await window.webContents.executeJavaScript('window.branchCaptureTheme("light")');
        await window.webContents.executeJavaScript('window.branchCaptureDone = true');
        return;
      }
      if (!/^CHAT_BRANCHING:(PASS|FAIL)/.test(event.message)) return;
      console.log(event.message);
      clearTimeout(timer);
      app.exit(event.message.includes(':PASS') ? 0 : 1);
    });
    await window.loadURL(
      process.env.HEARTH_BRANCH_FIXTURE_URL ?? 'http://127.0.0.1:5191/test/chat-branching.html',
    );
  })
  .catch((error) => {
    console.error(error);
    app.exit(1);
  });
app.on('quit', () => rmSync(directory, { recursive: true, force: true }));
