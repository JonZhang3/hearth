// Run with the desktop Electron binary after starting Vite on port 5174.
const { app, BrowserWindow } = require('electron');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
app.setName('Hearth Chat Image Regression');
app.whenReady().then(() => {
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), 'hearth-chat-image-'));
  const window = new BrowserWindow({
    width: 1100,
    height: 800,
    webPreferences: { contextIsolation: true, nodeIntegration: false },
  });
  let download;
  window.webContents.session.on('will-download', (_event, item) => {
    item.setSavePath(path.join(directory, item.getFilename()));
    download = new Promise((resolve, reject) =>
      item.once('done', (_event, state) => {
        if (state !== 'completed') return reject(new Error(`Download ${state}`));
        const bytes = fs.readFileSync(item.getSavePath());
        if (item.getFilename() !== 'landscape.png' || bytes.subarray(1, 4).toString() !== 'PNG')
          return reject(new Error('Downloaded image mismatch'));
        console.log(`CHAT_IMAGE:download verified (${bytes.length} bytes)`);
        resolve();
      }),
    );
  });
  const timeout = setTimeout(() => {
    console.error('Image regression timed out');
    app.exit(1);
  }, 60000);
  window.webContents.on('console-message', async (event) => {
    if (!event.message.startsWith('CHAT_IMAGE:')) return;
    try {
      if (event.message === 'CHAT_IMAGE:DRAG') {
        const point = await window.webContents.executeJavaScript(
          `(() => { const r = document.querySelector('[data-chat-image-lightbox] img').getBoundingClientRect(); return { x: Math.round(Math.max(100, r.left + r.width / 2)), y: Math.round(Math.max(150, r.top + r.height / 2)) }; })()`,
        );
        window.webContents.sendInputEvent({ type: 'mouseMove', ...point });
        window.webContents.sendInputEvent({
          type: 'mouseDown',
          button: 'left',
          clickCount: 1,
          ...point,
        });
        window.webContents.sendInputEvent({
          type: 'mouseMove',
          x: point.x + 120,
          y: point.y + 80,
          button: 'left',
        });
        window.webContents.sendInputEvent({
          type: 'mouseUp',
          x: point.x + 120,
          y: point.y + 80,
          button: 'left',
          clickCount: 1,
        });
        return;
      }
      if (event.message === 'CHAT_IMAGE:RESIZE') {
        window.setSize(900, 700);
        return;
      }
      console.log(event.message);
      if (!event.message.includes('PASS') && !event.message.includes('FAIL')) return;
      if (event.message.includes('PASS')) {
        if (!download) throw new Error('No download event');
        await download;
        const screenshot = await window.webContents.capturePage();
        fs.writeFileSync(path.join(directory, 'preview.png'), screenshot.toPNG());
        console.log(`CHAT_IMAGE:screenshot ${path.join(directory, 'preview.png')}`);
        const zoom = window.webContents.getZoomFactor();
        if (zoom !== 1) throw new Error(`Page zoom changed to ${zoom}`);
      }
      clearTimeout(timeout);
      app.exit(event.message.includes('PASS') ? 0 : 1);
    } catch (error) {
      console.error(error);
      app.exit(1);
    }
  });
  window.loadURL('http://127.0.0.1:5174/test/chat-image-lightbox.html');
});
