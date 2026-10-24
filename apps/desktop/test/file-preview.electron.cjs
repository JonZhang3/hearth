require('../../../scripts/require-window-tests.cjs')();
// Build file-preview.runtime.ts, runtime-client.ts, and preload/index.ts into .vite/resource-test first.
const { app, BrowserWindow, utilityProcess, MessageChannelMain, ipcMain } = require('electron');
const { mkdtempSync, writeFileSync, rmSync } = require('node:fs');
const path = require('node:path');
const { RuntimeClient } = require('../.vite/resource-test/client.cjs');
const directory = mkdtempSync('/tmp/hearth-preview-');
app.setPath('userData', path.join(directory, 'electron'));
app.setName('Hearth Binary Preview Verification');
// Independent page objects span a large file, so random page loading must use ranges.
let pdf = '%PDF-1.4\n';
const offsets = [0];
const object = (id, body) => {
  offsets[id] = Buffer.byteLength(pdf);
  pdf += `${id} 0 obj\n${body}\nendobj\n`;
};
object(1, '<< /Type /Catalog /Pages 2 0 R >>');
object(
  2,
  '<< /Type /Pages /Count 10 /Kids [' +
    Array.from({ length: 10 }, (_, i) => `${4 + i * 2} 0 R`).join(' ') +
    '] >>',
);
object(3, '<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>');
for (let i = 0; i < 10; i++) {
  pdf += ('%' + 'padding'.repeat(140) + '\n').repeat(5300);
  object(
    4 + i * 2,
    `<< /Type /Page /Parent 2 0 R /MediaBox [0 0 600 800] /Resources << /Font << /F1 3 0 R >> >> /Contents ${5 + i * 2} 0 R >>`,
  );
  const stream = `BT /F1 24 Tf 50 700 Td (Page ${i + 1}) Tj ET`;
  object(5 + i * 2, `<< /Length ${stream.length} >>\nstream\n${stream}\nendstream`);
}
const xref = Buffer.byteLength(pdf);
pdf += `xref\n0 24\n0000000000 65535 f \n${offsets
  .slice(1)
  .map((offset) => `${String(offset).padStart(10, '0')} 00000 n \n`)
  .join('')}trailer\n<< /Size 24 /Root 1 0 R >>\nstartxref\n${xref}\n%%EOF`;
writeFileSync(path.join(directory, 'fixture.pdf'), pdf);
writeFileSync(path.join(directory, 'invalid.pdf'), 'This is not a PDF document.');
writeFileSync(
  path.join(directory, 'image.png'),
  Buffer.from(
    'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAusB9Y9Zl1sAAAAASUVORK5CYII=',
    'base64',
  ),
);
let worker,
  window,
  finished = false,
  bytes = 0;
const resources = new Set();
const timeout = setTimeout(() => finish(new Error('Preview fixture timeout')), 60000);
async function finish(error) {
  if (finished) return;
  finished = true;
  clearTimeout(timeout);
  if (error) console.error(error);
  window?.destroy();
  if (worker) {
    const exit = new Promise((resolve) => worker.once('exit', resolve));
    worker.postMessage({ type: 'shutdown' });
    await Promise.race([exit, new Promise((resolve) => setTimeout(resolve, 3000))]);
    if (worker.pid) worker.kill();
  }
  console.log(JSON.stringify({ fileBytes: Buffer.byteLength(pdf), transferredBytes: bytes }));
  rmSync(directory, { recursive: true, force: true });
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
    for (const method of ['open', 'read', 'close'])
      ipcMain.handle(`hearth:files:preview:${method}`, async (event, input) => {
        const result = await client.request(`files.preview.${method}`, {
          ...input,
          ownerId: String(event.sender.id),
        });
        if (method === 'read') bytes += result.byteLength;
        if (method === 'open') resources.add(result.resourceId);
        if (method === 'close') resources.delete(input.resourceId);
        return result;
      });
    window = new BrowserWindow({
      width: 1100,
      height: 800,
      webPreferences: {
        preload: path.resolve(__dirname, '../.vite/resource-test/preload.cjs'),
        contextIsolation: true,
        nodeIntegration: false,
      },
    });
    window.webContents.on('console-message', (event) => {
      if (!event.message.startsWith('FILE_PREVIEW:')) return;
      if (event.message === 'FILE_PREVIEW:CHECK_PARSE_CLEANUP') {
        if (resources.size) void finish(new Error('Invalid PDF retained an open resource'));
        return;
      }
      console.log(event.message);
      void finish(event.message.includes('PASS') ? undefined : new Error(event.message));
    });
    await window.loadURL('http://127.0.0.1:5174/test/file-preview.html');
  })
  .catch(finish);
