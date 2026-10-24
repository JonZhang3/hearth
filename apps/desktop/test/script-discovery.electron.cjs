require('../../../scripts/require-window-tests.cjs')();
const { app, BrowserWindow } = require('electron');
const { mkdtempSync, rmSync, writeFileSync } = require('node:fs');
const { tmpdir } = require('node:os');
const { join } = require('node:path');
const directory = mkdtempSync(join(tmpdir(), 'hearth-discovery-ui-'));
app.setPath('userData', directory);
let window;
const timer = setTimeout(() => finish(1, 'Timed out'), 60000);
function finish(code, message) {
  clearTimeout(timer);
  if (message) console.log(message);
  window?.destroy();
  rmSync(directory, { recursive: true, force: true });
  app.exit(code);
}
app
  .whenReady()
  .then(async () => {
    window = new BrowserWindow({
      width: 980,
      height: 800,
      webPreferences: {
        contextIsolation: true,
        nodeIntegration: false,
        backgroundThrottling: false,
      },
    });
    await window.loadURL('about:blank');
    window.webContents.debugger.attach('1.3');
    await window.webContents.debugger.sendCommand('Emulation.setFocusEmulationEnabled', {
      enabled: true,
    });
    window.webContents.on('console-message', async (event) => {
      if (event.message.startsWith('SCRIPT_DISCOVERY_UI: FAIL')) finish(1, event.message);
      if (event.message === 'SCRIPT_DISCOVERY_UI: PASS') {
        try {
          await window.webContents.executeJavaScript(
            'window.discoveryFixture.prepareStickyProbe()',
          );
          for (const dark of [false, true]) {
            for (const zoom of [0.9, 1, 1.1]) {
              window.webContents.setZoomFactor(zoom);
              await window.webContents.executeJavaScript(
                `document.documentElement.classList.toggle('dark', ${dark})`,
              );
              await new Promise((resolve) => setTimeout(resolve, 250));
              let baseline;
              for (const top of [0, 20.5, 40.5, 60.5, 80.5, 100.5, 120.5]) {
                const rect = await window.webContents.executeJavaScript(`(async () => {
                  const scroller = document.querySelector('[data-discovery-scroll]');
                  scroller.scrollTop = ${top};
                  await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
                  const bounds = scroller.getBoundingClientRect();
                  return {
                    x: Math.ceil((bounds.left + 40) * ${zoom}),
                    y: Math.floor(bounds.top * ${zoom}),
                    width: Math.floor((bounds.width - 80) * ${zoom}),
                    height: 2
                  };
                })()`);
                const edge = (await window.webContents.capturePage(rect)).toBitmap();
                if (baseline && !edge.equals(baseline))
                  throw new Error(
                    `Scrolling content leaked through the viewport top edge (dark=${dark}, zoom=${zoom}, scroll=${top})`,
                  );
                baseline ??= edge;
              }
            }
          }
          window.webContents.setZoomFactor(1);
        } catch (error) {
          finish(1, error.stack);
          return;
        }
        if (process.env.HEARTH_DISCOVERY_SCREENSHOT)
          writeFileSync(
            process.env.HEARTH_DISCOVERY_SCREENSHOT,
            (await window.webContents.capturePage()).toPNG(),
          );
        finish(0, event.message);
      }
    });
    await window.loadURL(
      process.env.HEARTH_DISCOVERY_TEST_URL || 'http://127.0.0.1:5199/test/script-discovery.html',
    );
  })
  .catch((error) => finish(1, error.stack));
