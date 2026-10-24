// Start Renderer Vite on port 5187, then run this file with the desktop Electron binary.
const { app, BrowserWindow } = require('electron');
const { mkdtempSync, rmSync } = require('node:fs');
const { tmpdir } = require('node:os');
const path = require('node:path');
const directory = mkdtempSync(path.join(tmpdir(), 'hearth-picker-keyboard-'));
app.setPath('userData', directory);
let window;
const timer = setTimeout(() => {
  console.error('PICKER_KEYBOARD: timed out');
  finish(1);
}, 60000);
function finish(code) {
  clearTimeout(timer);
  window?.destroy();
  rmSync(directory, { recursive: true, force: true });
  app.exit(code);
}
app
  .whenReady()
  .then(async () => {
    window = new BrowserWindow({
      show: false,
      webPreferences: { contextIsolation: true, nodeIntegration: false },
    });
    window.webContents.on('console-message', async (event) => {
      if (!event.message.startsWith('PICKER_KEYBOARD:')) return;
      if (event.message !== 'PICKER_KEYBOARD: POINTER_READY') {
        console.error(event.message);
        finish(1);
        return;
      }
      try {
        const paint = () =>
          window.webContents.executeJavaScript(
            'new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))',
          );
        await paint();
        for (const index of [0, 1]) {
          const point = await window.webContents.executeJavaScript(`(() => {
            document.getElementById('focus-origin').focus();
            const thumb = document.querySelectorAll('[role="slider"]')[${index}];
            const rect = thumb.getBoundingClientRect();
            return { x: Math.round(rect.x + rect.width / 2), y: Math.round(rect.y + rect.height / 2) };
          })()`);
          window.webContents.sendInputEvent({
            type: 'mouseDown',
            button: 'left',
            clickCount: 1,
            ...point,
          });
          window.webContents.sendInputEvent({
            type: 'mouseUp',
            button: 'left',
            clickCount: 1,
            ...point,
          });
          await paint();
          const focused = await window.webContents.executeJavaScript(`(() => {
            const thumb = document.querySelectorAll('[role="slider"]')[${index}];
            return document.activeElement === thumb && thumb.getAttribute('aria-valuenow') === '1';
          })()`);
          if (!focused)
            throw new Error(`Slider ${index}: clicking the unchanged knob must focus it`);
          window.webContents.sendInputEvent({ type: 'keyDown', keyCode: 'Right' });
          window.webContents.sendInputEvent({ type: 'keyUp', keyCode: 'Right' });
          await paint();
          const value = await window.webContents.executeJavaScript(
            `document.querySelectorAll('[role="slider"]')[${index}].getAttribute('aria-valuenow')`,
          );
          if (value !== '2')
            throw new Error(`Slider ${index}: ArrowRight must change the focused value`);
        }
        console.log('PICKER_KEYBOARD: PASS');
        finish(0);
      } catch (error) {
        console.error(error);
        finish(1);
      }
    });
    await window.loadURL('http://localhost:5187/test/provider-picker-keyboard.html');
  })
  .catch((error) => {
    console.error(error);
    finish(1);
  });
