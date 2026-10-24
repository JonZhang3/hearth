require('../../../scripts/require-window-tests.cjs')();
// Uses real Renderer, Preload and FileManager transport with isolated fixture directories.
const { app, BrowserWindow, utilityProcess, MessageChannelMain, ipcMain } = require('electron');
const { mkdtempSync, writeFileSync, rmSync, realpathSync, renameSync } = require('node:fs');
const path = require('node:path');
const { RuntimeClient } = require('../.vite/resource-test/client.cjs');
const { inspectExternalPaths } = require('../.vite/resource-test/external-path-metadata.cjs');
const directory = realpathSync(mkdtempSync('/tmp/hearth-chat-links-'));
const outside = realpathSync(mkdtempSync('/tmp/hearth-chat-external-'));
app.setPath('userData', path.join(directory, 'electron'));
for (const name of ['system-prompt.ts', 'codex.ts', 'attachments.ts'])
  writeFileSync(path.join(directory, name), 'export const inside = true;\n'.repeat(12));
writeFileSync(path.join(outside, 'external.ts'), 'export const outside = true;\n'.repeat(15));
let worker,
  window,
  finished = false,
  session;
const resources = new Set();
const timeout = setTimeout(() => finish(new Error('Chat link fixture timed out')), 60000);
function finish(error) {
  if (finished) return;
  finished = true;
  clearTimeout(timeout);
  if (!error && resources.size) error = new Error('External access not released');
  console.log(error ? String(error) : 'CHAT_FILE_LINKS:ELECTRON_PASS');
  window?.destroy();
  worker?.kill();
  rmSync(directory, { recursive: true, force: true });
  rmSync(outside, { recursive: true, force: true });
  app.exit(error ? 1 : 0);
}
app
  .whenReady()
  .then(async () => {
    worker = utilityProcess.fork(
      path.resolve(__dirname, '../.vite/resource-test/file-preview-runtime.cjs'),
      [],
      { env: { ...process.env, HEARTH_PREVIEW_TEST_DIR: directory }, stdio: 'pipe' },
    );
    worker.stderr.on('data', (data) => process.stderr.write(data));
    await new Promise((resolve) => worker.once('message', resolve));
    const { port1, port2 } = new MessageChannelMain();
    const client = new RuntimeClient(port1);
    worker.postMessage({ type: 'runtime.connect' }, [port2]);
    ipcMain.handle('hearth:system:preferred-languages', () => ['en']);
    ipcMain.handle('hearth:system:set-application-icon-theme', () => null);
    ipcMain.handle('hearth:language:get', () => 'en');
    ipcMain.handle('hearth:language:set', () => null);
    ipcMain.handle('hearth:workspace-session:get', () => session);
    ipcMain.handle('hearth:workspace-session:update', (_event, next) => (session = next));
    ipcMain.handle('hearth:files:resolve-references', (_event, input) =>
      client.request('files.resolveReferences', input),
    );
    ipcMain.handle('hearth:files:external:inspect', (_event, input) =>
      inspectExternalPaths(input.paths),
    );
    ipcMain.handle('hearth:files:external:open', async (event, input) => {
      if (!input.absolutePath.startsWith(`${outside}/`))
        throw new Error('Fixture external path denied');
      const result = await client.request('files.external.open', {
        ...input,
        ownerId: String(event.sender.id),
      });
      resources.add(result.accessId);
      return result;
    });
    ipcMain.handle('hearth:files:external:close', async (event, input) => {
      await client.request('files.external.close', { ...input, ownerId: String(event.sender.id) });
      resources.delete(input.accessId);
      return null;
    });
    window = new BrowserWindow({
      width: 1120,
      height: 850,
      webPreferences: {
        preload: path.resolve(__dirname, '../.vite/resource-test/preload.cjs'),
        contextIsolation: true,
        nodeIntegration: false,
      },
    });
    window.webContents.on('console-message', async (event) => {
      if (!event.message.startsWith('CHAT_FILE_LINKS:')) {
        console.log('RENDERER', event.message);
        return;
      }
      console.log(event.message);
      if (event.message === 'CHAT_FILE_LINKS:REPLACE_EXTERNAL') {
        const replacement = path.join(outside, 'replacement.ts');
        writeFileSync(replacement, 'export const refreshed = true;\n'.repeat(15));
        renameSync(replacement, path.join(outside, 'external.ts'));
        await window.webContents.executeJavaScript(
          "window.dispatchEvent(new Event('fixture-external-replaced'))",
        );
        return;
      }
      if (event.message.includes('SCREENSHOT'))
        writeFileSync(
          `/tmp/hearth-${event.message.includes('MENU') ? 'link-menu' : 'external-editor'}.png`,
          (await window.capturePage()).toPNG(),
        );
      if (event.message.includes('PASS')) finish();
      if (event.message.includes('FAIL')) finish(new Error(event.message));
    });
    await window.loadURL(
      `http://127.0.0.1:5174/test/chat-file-links.html?root=${encodeURIComponent(directory)}&outside=${encodeURIComponent(outside)}`,
    );
  })
  .catch(finish);
