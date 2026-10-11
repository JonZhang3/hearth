// Run with the development Electron binary to verify actual V8 string allocation sharing.
const { app, BrowserWindow } = require('electron');
const { execFileSync } = require('node:child_process');
const { mkdtempSync, readFileSync } = require('node:fs');
const { tmpdir } = require('node:os');
const path = require('node:path');
const assert = require('node:assert/strict');

const directory = mkdtempSync(path.join(tmpdir(), 'hearth-chat-text-sharing-'));
app.setName('Hearth Chat Text Sharing Verification');
app.setPath('userData', path.join(directory, 'profile'));

app.whenReady().then(async () => {
  try {
    const bundle = path.join(directory, 'sharing.js');
    execFileSync('bun', [
      'build',
      path.resolve(__dirname, '../src/renderer/features/chat/chat-text-sharing.ts'),
      '--target',
      'browser',
      '--format',
      'esm',
      '--outfile',
      bundle,
    ]);
    const window = new BrowserWindow({ show: false, webPreferences: { sandbox: true } });
    await window.loadURL('data:text/html,<main>Text sharing verification</main>');
    const source = readFileSync(bundle, 'utf8').replace(/export\s*\{[^}]*\};?/g, '');
    await window.webContents.executeJavaScript(
      `(() => { ${source}\nglobalThis.chatTextSharing = { shareChatText }; })()`,
    );
    await window.webContents.executeJavaScript(`
      globalThis.transcript = JSON.parse(JSON.stringify({
        activities: Array.from({ length: 160 }, () => ({
          detail: '完整输出'.repeat(12000),
          payload: { detail: '完整输出'.repeat(12000), data: { diff: '完整输出'.repeat(12000) } }
        }))
      }));
    `);
    window.webContents.debugger.attach('1.3');
    await window.webContents.debugger.sendCommand('HeapProfiler.collectGarbage');
    const before = await window.webContents.debugger.sendCommand('Runtime.getHeapUsage');
    const valid = await window.webContents.executeJavaScript(`
      globalThis.transcript = chatTextSharing.shareChatText(globalThis.transcript);
      globalThis.transcript.activities.every(activity =>
        activity.detail === '完整输出'.repeat(12000) &&
        activity.payload.detail === activity.detail && activity.payload.data.diff === activity.detail);
    `);
    assert.equal(valid, true, 'Every output must remain complete');
    await window.webContents.debugger.sendCommand('HeapProfiler.collectGarbage');
    const after = await window.webContents.debugger.sendCommand('Runtime.getHeapUsage');
    assert.ok(
      before.usedSize - after.usedSize > 30 * 1024 * 1024,
      `Repeated strings must release at least 30 MiB: ${JSON.stringify({ before, after })}`,
    );
    console.log(JSON.stringify({ result: 'CHAT_TEXT_SHARING:PASS', before, after }));
    app.exit(0);
  } catch (error) {
    console.error(error);
    app.exit(1);
  }
});
