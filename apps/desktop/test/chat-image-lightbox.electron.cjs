require('../../../scripts/require-window-tests.cjs')();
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
      if (event.message === 'CHAT_IMAGE:PINCH_SCREENSHOT') {
        const bounds = await window.webContents.executeJavaScript(`(() => {
          const r = document.querySelector('[data-chat-image-lightbox] img').getBoundingClientRect();
          return { left: r.left, right: r.right, width: r.width, y: r.top + r.height / 2, viewport: innerWidth };
        })()`);
        const screenshot = await window.webContents.capturePage();
        const target = path.join(directory, 'portrait-pinch.png');
        fs.writeFileSync(target, screenshot.toPNG());
        console.log(`CHAT_IMAGE:pinch screenshot ${target}`);
        // The fixture has a flat backdrop here. Old right edges must match the clear left side.
        const size = screenshot.getSize();
        const scale = size.width / bounds.viewport;
        const pixels = screenshot.toBitmap();
        const row = Math.floor(bounds.y * scale);
        const reference = (row * size.width + Math.floor((bounds.left - 10) * scale)) * 4;
        const oldRight = (bounds.left + bounds.right) / 2 + bounds.width / 0.43 / 2;
        for (let x = Math.ceil((bounds.right + 2) * scale); x <= Math.ceil(oldRight * scale); x++) {
          const offset = (row * size.width + x) * 4;
          for (let channel = 0; channel < 3; channel++) {
            if (Math.abs(pixels[offset + channel] - pixels[reference + channel]) > 2)
              throw new Error(`Pinch left stale image pixels at x=${x}`);
          }
        }
        console.log('CHAT_IMAGE:pinch backdrop pixels verified');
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
