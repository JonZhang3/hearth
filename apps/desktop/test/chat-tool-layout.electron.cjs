// Run with the desktop Electron binary after starting Vite on port 5174.
const { app, BrowserWindow } = require('electron');
app.setName('Hearth Tool Layout Regression');
app.whenReady().then(() => {
  const window = new BrowserWindow({
    width: 1100,
    height: 800,
    webPreferences: { contextIsolation: true, nodeIntegration: false, backgroundThrottling: false },
  });
  const timeout = setTimeout(() => {
    console.error('Tool layout regression timed out');
    app.exit(1);
  }, 60000);
  window.webContents.on('console-message', async (event) => {
    if (!event.message.startsWith('TOOL_LAYOUT:')) return;
    console.log(event.message);
    if (process.env.HEARTH_TEST_SCREENSHOT) {
      const screenshot = await window.webContents.capturePage();
      require('node:fs').writeFileSync(process.env.HEARTH_TEST_SCREENSHOT, screenshot.toPNG());
    }
    clearTimeout(timeout);
    app.exit(event.message.includes('PASS') ? 0 : 1);
  });
  window.loadURL('http://127.0.0.1:5174/test/chat-tool-layout.html');
});
