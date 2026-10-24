require('../../../scripts/require-window-tests.cjs')();
// Run with the development Electron binary and Renderer Vite on port 5174.
const { app, BrowserWindow } = require('electron');
app.setName('Hearth Performance Verification');
app.whenReady().then(() => {
  const window = new BrowserWindow({
    width: 1100,
    height: 800,
    webPreferences: { contextIsolation: true, nodeIntegration: false, backgroundThrottling: false },
  });
  const timeout = setTimeout(() => app.exit(1), 60000);
  window.webContents.on('console-message', (event) => {
    if (!event.message.startsWith('PERFORMANCE_FIXTURE:')) return;
    console.log(event.message);
    clearTimeout(timeout);
    console.log(
      JSON.stringify({
        processes: app.getAppMetrics().map(({ type, memory }) => ({ type, memory })),
      }),
    );
    app.exit(event.message.includes('PASS') ? 0 : 1);
  });
  window.loadURL('http://127.0.0.1:5174/test/performance.html');
});
