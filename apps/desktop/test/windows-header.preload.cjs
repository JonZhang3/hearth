const { contextBridge, ipcRenderer } = require('electron');
contextBridge.exposeInMainWorld('hearth', {
  getPlatform: () => process.platform,
  system: {
    setWindowsHeaderAppearance: (value) => ipcRenderer.invoke('fixture:appearance', value),
    openWindowsMenu: (menu, x, y) => ipcRenderer.invoke('fixture:menu', { menu, x, y }),
    getWindowsDetachedMaximized: () => ipcRenderer.invoke('fixture:maximized'),
  },
  detachedTabs: {
    control: (_target, action) => ipcRenderer.invoke('fixture:control', action),
    restore: () => ipcRenderer.invoke('fixture:restore'),
  },
});
