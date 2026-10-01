// Run with the desktop Electron binary after starting Vite on port 5174.
const { app, BrowserWindow } = require('electron');

app.setName('Hearth Chat Workspace Retention Regression');
app.whenReady().then(() => {
  const window = new BrowserWindow({
    width: 1100,
    height: 800,
    webPreferences: { contextIsolation: true, nodeIntegration: false, backgroundThrottling: false },
  });
  const timeout = setTimeout(() => {
    console.error('Chat Workspace retention regression timed out');
    app.exit(1);
  }, 60_000);
  window.webContents.on('console-message', (event) => {
    if (!event.message.startsWith('CHAT_WORKSPACE_RETENTION:')) return;
    console.log(event.message);
    clearTimeout(timeout);
    app.exit(event.message.includes('PASS') ? 0 : 1);
  });
  window.loadURL('http://127.0.0.1:5174/test/chat-workspace-retention.html');
});
