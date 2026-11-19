// Opt-in preload hook for the actual Electron application, not a component demo.
// NODE_OPTIONS loads this into CLI children too; only Electron Main installs UI.
require('../../../scripts/require-window-tests.cjs')();
if (process.versions.electron && process.type === 'browser') {
  process.nextTick(() => {
  const { app, Menu, MenuItem } = require('electron');
  app.on('browser-window-created', (_event, window) => {
    setImmediate(() => {
      const menu = Menu.getApplicationMenu();
      if (!menu || menu.items.some((item) => item.label === 'Validate viewport')) return;
      menu.append(new MenuItem({
        label: 'Validate viewport',
        submenu: [[840, 620], [864, 1003], [1100, 780], [1440, 900]].map(([width, height]) => ({
          label: `${width} × ${height}`,
          click: () => {
            if (window.isDestroyed()) return;
            if (window.isMaximized()) window.unmaximize();
            window.setContentSize(width, height);
          },
        })),
      }));
      Menu.setApplicationMenu(menu);
    });
  });
  });
}
