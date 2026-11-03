const { contextBridge, ipcRenderer } = require('electron');
contextBridge.exposeInMainWorld('hearth', {
  getPlatform: () => process.platform,
  system: {
    setWindowsHeaderAppearance: (value) => ipcRenderer.invoke('fixture:appearance', value),
    getWindowsMenuState: (guestId) => ipcRenderer.invoke('fixture:menu-state', guestId),
    executeWindowsMenuCommand: (id, command) =>
      ipcRenderer.invoke('fixture:menu-command', id, command),
    getWindowsDetachedMaximized: () => ipcRenderer.invoke('fixture:maximized'),
  },
  detachedTabs: {
    control: (_target, action) => ipcRenderer.invoke('fixture:control', action),
    restore: () => ipcRenderer.invoke('fixture:restore'),
  },
});
