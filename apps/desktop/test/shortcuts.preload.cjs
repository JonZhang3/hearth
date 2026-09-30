const { contextBridge, ipcRenderer } = require('electron');
contextBridge.exposeInMainWorld('hearth', {
  getPlatform: () => process.platform,
  browser: {
    setShortcutPolicy: (policy) => ipcRenderer.invoke('test:shortcut-policy', policy),
    onShortcut: (listener) => {
      const handler = (_event, event) => listener(event);
      ipcRenderer.on('hearth:browser:shortcut', handler);
      return () => ipcRenderer.removeListener('hearth:browser:shortcut', handler);
    },
  },
});
contextBridge.exposeInMainWorld('shortcutTest', {
  storeInOtherWindow: (key, value) => ipcRenderer.invoke('test:storage-window', key, value),
  register: (input) => ipcRenderer.invoke('test:register', input),
  input: (input, guest) => ipcRenderer.invoke('test:input', input, guest),
  finish: (result) => ipcRenderer.send('test:finished', result),
});
