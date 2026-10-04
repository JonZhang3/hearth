// From the repo root, with Renderer Vite running on 5174:
// bun build apps/desktop/test/resource-monitor.runtime.ts --target=node --format=cjs --external node-pty --external @parcel/watcher --outfile apps/desktop/.vite/resource-test/runtime.cjs
// bun build apps/desktop/src/main/runtime-client.ts --target=node --format=cjs --outfile apps/desktop/.vite/resource-test/client.cjs
// bun build apps/desktop/src/preload/index.ts --target=node --format=cjs --external electron --outfile apps/desktop/.vite/resource-test/preload.cjs
// bun build apps/desktop/src/main/application-resource-sampler.ts --target=node --format=cjs --outfile apps/desktop/.vite/resource-test/application-sampler.cjs
// Run this file with the desktop development Electron binary.
const { app, BrowserWindow, ipcMain, utilityProcess, MessageChannelMain } = require('electron');
const { mkdtempSync, writeFileSync, readFileSync, rmSync } = require('node:fs');
const { tmpdir, homedir } = require('node:os');
const { createHash } = require('node:crypto');
const path = require('node:path');
const assert = require('node:assert/strict');
const { RuntimeClient } = require('../.vite/resource-test/client.cjs');
const {
  createApplicationResourceSampler,
} = require('../.vite/resource-test/application-sampler.cjs');
const sampleApplicationResources = createApplicationResourceSampler(() => app.getAppMetrics());
const directory = mkdtempSync(path.join(tmpdir(), 'hearth-resource-ui-'));
app.setPath('userData', path.join(directory, 'electron'));
app.setName('Hearth Resource Monitor Verification');
let worker;
let window;
let snapshotCalls = 0;
let failSnapshots = false;
let multipleProjects = false;
let finishing = false;
const protectedFiles = [
  '.claude/settings.json',
  '.codex/hooks.json',
  '.codex/config.toml',
  '.config/opencode/plugins/hearth-agent-session.js',
  '.pi/agent/extensions/hearth-agent-session.ts',
].map((file) => path.join(homedir(), file));
const fingerprint = (file) => {
  try {
    return createHash('sha256').update(readFileSync(file)).digest('hex');
  } catch (error) {
    if (error.code === 'ENOENT') return null;
    throw error;
  }
};
const protectedFingerprints = protectedFiles.map(fingerprint);
const delay = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const timeout = setTimeout(() => finish(new Error('Resource fixture timeout')), 60000);

async function finish(error) {
  if (finishing) return;
  finishing = true;
  clearTimeout(timeout);
  if (error) console.error(error);
  if (worker) {
    const exit = new Promise((resolve) => worker.once('exit', resolve));
    worker.postMessage({ type: 'shutdown' });
    await Promise.race([exit, delay(8000)]);
    if (worker.pid) worker.kill();
  }
  window?.destroy();
  rmSync(directory, { recursive: true, force: true });
  try {
    assert.deepEqual(
      protectedFiles.map(fingerprint),
      protectedFingerprints,
      'Test changed user Provider configuration',
    );
  } catch (failure) {
    error = failure;
    console.error(failure);
  }
  app.exit(error ? 1 : 0);
}

app
  .whenReady()
  .then(async () => {
    worker = utilityProcess.fork(
      path.resolve(__dirname, '../.vite/resource-test/runtime.cjs'),
      [],
      {
        env: { ...process.env, HEARTH_RESOURCE_TEST_DIR: directory },
        stdio: 'pipe',
      },
    );
    worker.stderr.on('data', (data) => process.stderr.write(data));
    worker.once('exit', (code) => {
      if (!finishing) void finish(new Error(`Runtime exited early: ${code}`));
    });
    await new Promise((resolve) => worker.once('message', resolve));
    const { port1, port2 } = new MessageChannelMain();
    const client = new RuntimeClient(port1);
    worker.postMessage({ type: 'runtime.connect' }, [port2]);
    ipcMain.handle('hearth:resources:snapshot', async () => {
      snapshotCalls++;
      if (failSnapshots) throw new Error('Injected sampling failure');
      const snapshot = await client.request('resources.getSnapshot', {
        applicationProcesses: sampleApplicationResources(),
      });
      return multipleProjects
        ? {
            ...snapshot,
            workspaces: snapshot.workspaces.map((workspace) =>
              workspace.workspaceId === 'resource-b'
                ? { ...workspace, projectId: 'second-project', projectName: 'Second project' }
                : workspace,
            ),
          }
        : snapshot;
    });
    window = new BrowserWindow({
      width: 1000,
      height: 780,
      webPreferences: {
        preload: path.resolve(__dirname, '../.vite/resource-test/preload.cjs'),
        contextIsolation: true,
        nodeIntegration: false,
      },
    });
    window.webContents.on('console-message', async (event) => {
      if (event.message === 'RESOURCE_UI: MULTI_PROJECT') multipleProjects = true;
      if (event.message === 'RESOURCE_UI: SINGLE_PROJECT') multipleProjects = false;
      if (event.level >= 2) console.error(event.message);
      if (event.message.startsWith('RESOURCE_UI: FAIL'))
        return void finish(new Error(event.message));
      if (event.message !== 'RESOURCE_UI: READY') return;
      try {
        window.webContents.debugger.attach('1.3');
        await window.webContents.debugger.sendCommand('Emulation.setEmulatedMedia', {
          features: [{ name: 'prefers-reduced-motion', value: 'reduce' }],
        });
        assert.ok(
          await window.webContents.executeJavaScript(`
          (async () => {
            const group = document.querySelector('[data-resource-application]');
            const button = group.querySelector('button');
            const content = group.querySelector('.resource-disclosure-content');
            button.click();
            await new Promise(resolve => setTimeout(resolve, 50));
            const closed = content.getBoundingClientRect().height === 0;
            const noMotion = getComputedStyle(content).animationName === 'none'
              && getComputedStyle(group.querySelector('.resource-disclosure-chevron')).transitionDuration === '0s';
            button.click();
            await new Promise(resolve => setTimeout(resolve, 50));
            return closed && noMotion && content.getBoundingClientRect().height > 0;
          })()
        `),
          'Reduced motion must expand and collapse without animation',
        );
        await window.webContents.debugger.sendCommand('Emulation.setEmulatedMedia', {
          features: [],
        });
        window.webContents.debugger.detach();
        const screenshot = await window.webContents.capturePage();
        writeFileSync(path.join(tmpdir(), 'hearth-resource-monitor.png'), screenshot.toPNG());
        failSnapshots = true;
        window.webContents.send('hearth:system:resume');
        await delay(500);
        assert.ok(
          await window.webContents.executeJavaScript(
            "document.querySelector('[data-resource-monitor]').textContent.includes('上次成功采样')",
          ),
          'Failure must mark retained samples stale',
        );
        assert.ok(
          await window.webContents.executeJavaScript(
            "document.querySelector('[data-resource-monitor-trigger]').textContent.includes('MiB')",
          ),
          'Failure must not replace memory with zero',
        );
        failSnapshots = false;
        window.webContents.send('hearth:system:resume');
        await delay(500);
        window.webContents.sendInputEvent({ type: 'keyDown', keyCode: 'Escape' });
        window.webContents.sendInputEvent({ type: 'keyUp', keyCode: 'Escape' });
        await delay(250);
        assert.equal(
          await window.webContents.executeJavaScript(
            "Boolean(document.querySelector('[data-resource-monitor]'))",
          ),
          false,
          'Escape must close popover',
        );
        window.hide();
        await delay(500);
        const hiddenCalls = snapshotCalls;
        await delay(5500);
        assert.equal(snapshotCalls, hiddenCalls, 'Hidden window continued polling');
        window.show();
        await delay(500);
        assert.ok(snapshotCalls > hiddenCalls, 'Showing window did not resume polling');
        const beforeRestart = snapshotCalls;
        window.webContents.send('hearth:lifecycle:runtime-restart');
        await delay(500);
        assert.ok(
          snapshotCalls > beforeRestart,
          'Runtime restart did not request a fresh snapshot',
        );
        console.log(
          'RESOURCE_UI: PASS (real PTYs, UtilityProcess RPC, production Preload, grouping, workspace switch, typography, themes, locales, Escape, hidden polling, restart, failure recovery)',
        );
        await finish();
      } catch (error) {
        await finish(error);
      }
    });
    await window.loadURL('http://127.0.0.1:5174/test/resource-monitor.html');
  })
  .catch(finish);
