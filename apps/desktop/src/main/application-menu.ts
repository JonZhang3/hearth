import type { MenuItemConstructorOptions } from 'electron';

/** App-owned bindings must never fall through to native window close or host reload/zoom. */
export function createApplicationMenuTemplate(
  isPackaged: boolean,
  platform: NodeJS.Platform,
): MenuItemConstructorOptions[] | undefined {
  return [
    platform === 'darwin' ? { role: 'appMenu' } : { role: 'fileMenu', submenu: [{ role: 'quit' }] },
    { role: 'editMenu' },
    {
      label: 'View',
      submenu: [
        ...(isPackaged
          ? []
          : [
              { role: 'reload' as const, accelerator: '', registerAccelerator: false },
              { role: 'forceReload' as const, accelerator: '', registerAccelerator: false },
              { role: 'toggleDevTools' as const },
            ]),
        { role: 'resetZoom', accelerator: '', registerAccelerator: false },
        { role: 'zoomIn', accelerator: '', registerAccelerator: false },
        { role: 'zoomOut', accelerator: '', registerAccelerator: false },
        { type: 'separator' },
        { role: 'togglefullscreen' },
      ],
    },
    {
      role: 'windowMenu',
      submenu: [
        { role: 'minimize' },
        { role: 'zoom' },
        { role: 'close', accelerator: '', registerAccelerator: false },
        ...(platform === 'darwin' ? [{ role: 'front' as const }] : []),
      ],
    },
  ];
}
