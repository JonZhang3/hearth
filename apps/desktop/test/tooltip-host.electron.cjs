// Hidden-window DOM regression. Does not show or focus any native window.
const { app, BrowserWindow } = require('electron');
const { execFileSync } = require('node:child_process');
const { mkdtempSync, writeFileSync, rmSync } = require('node:fs');
const { join } = require('node:path');
const { tmpdir } = require('node:os');
app.whenReady().then(async () => {
  app.dock?.hide();
  const dir = mkdtempSync(join(tmpdir(), 'hearth-tooltip-'));
  const window = new BrowserWindow({
    show: false,
    webPreferences: { backgroundThrottling: false },
  });
  window.webContents.on('console-message', (event) => {
    if (event.level === 'error') console.error(event.message);
  });
  try {
    execFileSync('bun', [
      'build',
      join(__dirname, 'fixtures/tooltip-host.tsx'),
      '--target=browser',
      '--format=iife',
      '--outfile',
      join(dir, 'fixture.js'),
    ]);
    writeFileSync(
      join(dir, 'index.html'),
      '<html><body><script src="fixture.js"></script></body></html>',
    );
    await window.loadFile(join(dir, 'index.html'));
    const checks = await window.webContents.executeJavaScript(
      'window.verifyTooltipHosts().catch(error => { console.error(error.stack); throw error; })',
    );
    console.log(`Tooltip host regression: ${checks} checks passed (no visible windows).`);
  } catch (error) {
    console.error(error);
    process.exitCode = 1;
  } finally {
    window.destroy();
    rmSync(dir, { recursive: true, force: true });
    app.exit(process.exitCode || 0);
  }
});
