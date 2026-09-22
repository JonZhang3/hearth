// Run with the desktop Electron binary after starting Vite on port 5174.
const { app, BrowserWindow } = require('electron');
app.setName('Hearth Streaming Fixture');
app.whenReady().then(() => {
  const window = new BrowserWindow({
    width: 1100,
    height: 800,
    webPreferences: { contextIsolation: true, nodeIntegration: false },
  });
  window.loadURL('http://127.0.0.1:5174/test/chat-streaming.html');
});
app.on('window-all-closed', () => app.quit());
