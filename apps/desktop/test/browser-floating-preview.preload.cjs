const { contextBridge, ipcRenderer } = require('electron');
contextBridge.exposeInMainWorld('hearth', {
  browser: {
    waitForFrame: (input) => ipcRenderer.invoke('fixture:browser-frame', input),
  },
});
