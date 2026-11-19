// Opt-in source-component reference; never included in ordinary test commands.
require('../../../scripts/require-window-tests.cjs')();
const { app, BrowserWindow, Menu } = require('electron');
const path = require('node:path');
const { pathToFileURL } = require('node:url');
const { createRequire } = require('node:module');
const root = path.resolve(__dirname, '../../..');
const localRequire = createRequire(path.join(root, 'apps/desktop/package.json'));
app.setPath('userData', path.join(require('node:os').tmpdir(), 'hearth-public-ui-reference'));
app
  .whenReady()
  .then(async () => {
    const { createServer, loadConfigFromFile } = await import(
      pathToFileURL(
        path.join(path.dirname(localRequire.resolve('vite/package.json')), 'dist/node/index.js'),
      ).href
    );
    const loaded = await loadConfigFromFile(
      { command: 'serve', mode: 'development' },
      path.join(root, 'apps/desktop/vite.renderer.config.mts'),
    );
    const server = await createServer({
      ...loaded.config,
      root: path.join(root, 'apps/desktop'),
      server: { host: '127.0.0.1', port: 5181, strictPort: true },
    });
    await server.listen();
    const window = new BrowserWindow({
      width: 1100,
      height: 780,
      title: 'Hearth source component reference',
      webPreferences: { contextIsolation: true, sandbox: true },
    });
    window.webContents.on('console-message', (event) => {
      if (event.level === 'error' || event.level === 'warning') console.error(event.message);
    });
    const menu = Menu.getApplicationMenu() ?? Menu.buildFromTemplate([]);
    menu.append(
      new (require('electron').MenuItem)({
        label: 'Validate viewport',
        submenu: [
          [560, 620],
          [639, 700],
          [640, 700],
          [767, 700],
          [768, 700],
          [840, 620],
          [1100, 780],
          [1440, 900],
        ].map(([width, height]) => ({
          label: `${width} × ${height}`,
          click: () => window.setContentSize(width, height),
        })),
      }),
    );
    Menu.setApplicationMenu(menu);
    window.on('closed', () => {
      void server.close().then(() => app.quit());
    });
    await window.loadURL('http://127.0.0.1:5181/test/public-ui-reference.html');
  })
  .catch((error) => {
    console.error(error);
    app.exit(1);
  });
