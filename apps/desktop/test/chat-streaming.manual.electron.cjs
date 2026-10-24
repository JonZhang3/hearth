require('../../../scripts/require-window-tests.cjs')();
// Manual demo only: inspect Replay/Burst/Stop visually; no automatic PASS/FAIL result.
// Start Vite on port 5174, then use bun run demo:chat-streaming.
const { app, BrowserWindow } = require('electron');
app.setName('Hearth Streaming Demo');
console.log('MANUAL DEMO: use Replay/Burst/Stop; close the window when finished.');
app.whenReady().then(() => {
  const window = new BrowserWindow({
    width: 1100,
    height: 800,
    webPreferences: { contextIsolation: true, nodeIntegration: false },
  });
  window.loadURL('http://127.0.0.1:5174/test/chat-streaming.html');
});
app.on('window-all-closed', () => app.quit());
