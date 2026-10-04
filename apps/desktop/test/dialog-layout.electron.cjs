// Run with the desktop Electron binary after starting Vite on port 5174.
const { app, BrowserWindow } = require('electron');
app.setName('Hearth Dialog Layout Regression');
app.whenReady().then(async () => {
  const window = new BrowserWindow({
    width: 1100,
    height: 800,
    show: false,
    webPreferences: { contextIsolation: true, nodeIntegration: false, backgroundThrottling: false },
  });
  for (const width of [1100, 360]) {
    window.setContentSize(width, 800);
    const result = new Promise((resolve) => {
      const timeout = setTimeout(() => {
        console.error('Dialog layout regression timed out');
        app.exit(1);
      }, 30000);
      const listener = (event) => {
        if (!event.message.startsWith('DIALOG_LAYOUT:')) return;
        console.log(event.message);
        clearTimeout(timeout);
        window.webContents.removeListener('console-message', listener);
        resolve(event.message.includes(':PASS'));
      };
      window.webContents.on('console-message', listener);
    });
    await window.loadURL('http://127.0.0.1:5174/test/dialog-layout.html');
    if (!(await result)) return app.exit(1);
  }
  app.exit(0);
});
