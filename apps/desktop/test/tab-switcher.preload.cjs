const { contextBridge, ipcRenderer } = require('electron');
contextBridge.exposeInMainWorld('nativeSwitcher', {
  policy: (value) => ipcRenderer.invoke('switcher:policy', value),
  register: (webContentsId) => ipcRenderer.invoke('switcher:register', webContentsId),
  onShortcut: (listener) => {
    const handler = (_event, value) => listener(value);
    ipcRenderer.on('hearth:browser:shortcut', handler);
    return () => ipcRenderer.removeListener('hearth:browser:shortcut', handler);
  },
  focus: (target) => ipcRenderer.invoke('switcher:focus', target),
});
