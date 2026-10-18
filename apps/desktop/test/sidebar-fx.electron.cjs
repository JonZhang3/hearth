// Captures Sidebar departure effect frames from the isolated Vite fixture.
const { app, BrowserWindow } = require('electron');
const { mkdirSync, mkdtempSync, rmSync, writeFileSync } = require('node:fs');
const { tmpdir } = require('node:os');
const path = require('node:path');
const directory = mkdtempSync(path.join(tmpdir(), 'hearth-sidebar-fx-'));
const output = process.env.HEARTH_FX_OUTPUT ?? path.join(tmpdir(), 'hearth-sidebar-fx');
mkdirSync(output, { recursive: true });
app.setPath('userData', directory);
const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
app
  .whenReady()
  .then(async () => {
    const window = new BrowserWindow({
      width: 1000,
      height: 420,
      show: false,
      paintWhenInitiallyHidden: true,
      webPreferences: {
        contextIsolation: true,
        nodeIntegration: false,
        backgroundThrottling: false,
      },
    });
    window.webContents.on('console-message', (event) => console.log('[renderer]', event.message));
    await window.loadURL(process.env.HEARTH_FX_URL ?? 'http://127.0.0.1:5192/test/sidebar-fx.html');
    await wait(800);
    const run = async (name, script, times) => {
      await window.webContents.capturePage();
      await wait(200);
      const started = Date.now();
      const result = window.webContents.executeJavaScript(script);
      for (const time of times) {
        const delay = time - (Date.now() - started);
        if (delay > 0) await wait(delay);
        const image = await window.webContents.capturePage();
        writeFileSync(
          path.join(output, `${name}-${String(time).padStart(4, '0')}.png`),
          image.toPNG(),
        );
      }
      console.log(name, await result);
      await wait(1800);
    };
    const shot = async (name) =>
      writeFileSync(
        path.join(output, `${name}.png`),
        (await window.webContents.capturePage()).toPNG(),
      );
    for (const theme of ['light', 'dark']) {
      await window.webContents.executeJavaScript(`window.fxTheme('${theme}'); window.fxRaster()`);
      await wait(300);
      await shot(`raster-${theme}`);
    }
    await window.webContents.executeJavaScript(`window.fxTheme('light')`);
    const archiveTimes = [0, 120, 240, 360, 480, 600, 700, 760, 820, 880, 960, 1100, 1300, 1600];
    const removeTimes = [0, 80, 180, 300, 420, 560, 720, 900, 1100];
    await run('archive', `window.fx('archive', 'chat:3')`, archiveTimes);
    await run('remove', `window.fx('remove', 'chat:0')`, removeTimes);
    await run('archive-fail', `window.fx('archive', 'chat:2', { fail: true, latency: 900 })`, [
      ...archiveTimes,
      1900,
      2300,
    ]);
    await run('remove-fail', `window.fx('remove', 'chat:4', { fail: true, latency: 300 })`, [
      ...removeTimes,
      1400,
    ]);
    await run(
      'archive-burst',
      `Promise.all([window.fx('archive', 'chat:1'), new Promise(r => setTimeout(r, 250)).then(() => window.fx('archive', 'chat:5'))])`,
      archiveTimes,
    );
    await window.webContents.executeJavaScript(`window.fxTheme('dark')`);
    await wait(300);
    await run('dark-archive', `window.fx('archive', 'chat:2')`, archiveTimes);
    await run('dark-remove', `window.fx('remove', 'chat:4')`, removeTimes);
    await window.webContents.executeJavaScript(`window.fxTheme('light')`);
    await window.webContents.executeJavaScript(`location.reload()`).catch(() => undefined);
    await wait(1500);
    console.log(
      'track-normal',
      JSON.stringify(
        await window.webContents.executeJavaScript(
          `window.fxTrack('chat:5', () => window.fx('remove', 'chat:4'), 1400)`,
        ),
      ),
    );
    console.log(
      'solo-heights',
      JSON.stringify(
        await window.webContents.executeJavaScript(
          `window.fxTrackHeight('#solo-workspace', () => window.fx('remove', 'solo:0'), 1400)`,
        ),
      ),
    );
    window.webContents.debugger.attach();
    await window.webContents.debugger.sendCommand('Emulation.setEmulatedMedia', {
      features: [{ name: 'prefers-reduced-motion', value: 'reduce' }],
    });
    await window.webContents.executeJavaScript(`location.reload()`).catch(() => undefined);
    await wait(1500);
    console.log(
      'track-reduced',
      JSON.stringify(
        await window.webContents.executeJavaScript(
          `window.fxTrack('chat:5', () => window.fx('remove', 'chat:3'), 1400)`,
        ),
      ),
    );
    await wait(1500);
    await run('reduced-archive', `window.fx('archive', 'chat:0')`, [0, 100, 200, 400, 700, 1000]);
    await run('reduced-remove', `window.fx('remove', 'chat:1')`, [0, 100, 200, 400, 700]);
    app.exit(0);
  })
  .catch((error) => {
    console.error(error);
    app.exit(1);
  });
app.on('quit', () => rmSync(directory, { recursive: true, force: true }));
