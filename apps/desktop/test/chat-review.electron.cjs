// Run with the desktop Electron binary after starting Vite on port 5174.
const { app, BrowserWindow } = require('electron');
app.setName('Hearth Chat Review Regression');
app.whenReady().then(() => {
  const window = new BrowserWindow({
    width: 1100,
    height: 800,
    webPreferences: { contextIsolation: true, nodeIntegration: false, backgroundThrottling: false },
  });
  const timeout = setTimeout(() => {
    console.error('Chat review regression timed out');
    app.exit(1);
  }, 60000);
  window.webContents.on('console-message', async (event) => {
    if (!event.message.startsWith('CHAT_REVIEW:')) return;
    if (event.message === 'CHAT_REVIEW:SCREENSHOT') {
      if (process.env.HEARTH_TEST_SCREENSHOT) {
        const screenshot = await window.webContents.capturePage();
        require('node:fs').writeFileSync(process.env.HEARTH_TEST_SCREENSHOT, screenshot.toPNG());
      }
      return;
    }
    console.log(event.message);
    clearTimeout(timeout);
    app.exit(event.message.includes('PASS') ? 0 : 1);
  });
  window.loadURL('http://127.0.0.1:5174/test/chat-review.html');
});
