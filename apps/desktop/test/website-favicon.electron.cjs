// Start Renderer Vite on port 5174, then run this file with the desktop Electron binary.
const { app, BrowserWindow } = require('electron');
let window;
const timeout = setTimeout(() => finish('Website favicon fixture timeout'), 30000);
function finish(error) {
  clearTimeout(timeout);
  if (error) console.error(error);
  window?.destroy();
  app.exit(error ? 1 : 0);
}
app
  .whenReady()
  .then(async () => {
    window = new BrowserWindow({
      show: false,
      webPreferences: { contextIsolation: true, nodeIntegration: false },
    });
    window.webContents.on('console-message', (event) => {
      if (!event.message.startsWith('WEBSITE_FAVICON:')) return;
      console.log(event.message);
      finish(event.message.startsWith('WEBSITE_FAVICON:PASS') ? undefined : event.message);
    });
    await window.loadURL('http://127.0.0.1:5174/test/website-favicon.html');
  })
  .catch(finish);
