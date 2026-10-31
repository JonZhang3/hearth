const hidden = process.argv.includes('--hidden');
if (!hidden) require('./require-window-tests.cjs')();
// Exercises terminal mouse, keyboard and clipboard protocols in an isolated Electron window.
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const cp = require('node:child_process');
const root = path.resolve(__dirname, '..');
if (!process.versions.electron) {
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), 'hearth-terminal-interaction-'));
  cp.execFileSync('bun', [
    'build',
    path.join(root, 'scripts/fixtures/terminal-interaction.ts'),
    '--target=browser',
    '--format=esm',
    '--outfile',
    path.join(directory, 'test.mjs'),
  ]);
  const env = { ...process.env, HEARTH_TEST_OUTPUT: directory };
  delete env.ELECTRON_RUN_AS_NODE;
  const result = cp.spawnSync(
    require(path.join(root, 'apps/desktop/node_modules/electron')),
    [__filename, ...(hidden ? ['--hidden'] : [])],
    { cwd: root, env, stdio: 'inherit' },
  );
  console.log('Artifacts:', directory);
  process.exit(result.status ?? 1);
}
const { app, BrowserWindow } = require('electron');
const directory = process.env.HEARTH_TEST_OUTPUT;
app.setPath('userData', path.join(directory, 'profile'));
const timeout = setTimeout(() => app.exit(1), 30000);
app
  .whenReady()
  .then(async () => {
    const window = new BrowserWindow({
      show: !hidden,
      width: 1000,
      height: 700,
      webPreferences: {
        nodeIntegration: true,
        contextIsolation: false,
        backgroundThrottling: false,
      },
    });
    await window.loadURL('about:blank');
    const result = await window.webContents.executeJavaScript(`(async () => {
    const style = document.createElement('style');
    style.textContent = ${JSON.stringify(fs.readFileSync(path.join(root, 'apps/desktop/node_modules/@xterm/xterm/css/xterm.css'), 'utf8'))};
    document.head.append(style);
    const test = await import(URL.createObjectURL(new Blob([${JSON.stringify(fs.readFileSync(path.join(directory, 'test.mjs'), 'utf8'))}], { type: 'text/javascript' })));
    return test.run();
  })()`);
    fs.writeFileSync(path.join(directory, 'results.json'), JSON.stringify(result, null, 2));
    console.log(JSON.stringify(result));
    clearTimeout(timeout);
    app.exit(0);
  })
  .catch((error) => {
    console.error(error);
    app.exit(1);
  });
