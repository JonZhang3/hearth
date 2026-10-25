require('../../../scripts/require-window-tests.cjs')();
// Uses the production Main/Preload/Runtime/Renderer with an isolated profile and tool environment.
const { app, BrowserWindow, ipcMain } = require('electron');
const { mkdtempSync, mkdirSync, writeFileSync, rmSync } = require('node:fs');
const { tmpdir } = require('node:os');
const { execFileSync } = require('node:child_process');
const path = require('node:path');
const assert = require('node:assert/strict');
const root = mkdtempSync(path.join(tmpdir(), 'hearth-cold-start-'));
const desktop = process.env.HEARTH_STARTUP_BUILD_ROOT || path.resolve(__dirname, '..');
app.setAppPath(desktop);
app.setPath('userData', path.join(root, 'profile'));
process.env.HEARTH_TERMINAL_TEST_ROOT = root;
process.env.HEARTH_STARTUP_TRACE = '1';
for (const key of [
  'CODEX_HOME',
  'CLAUDE_CONFIG_DIR',
  'OPENCODE_CONFIG_DIR',
  'PI_CODING_AGENT_DIR',
  'XDG_CONFIG_HOME',
  'XDG_STATE_HOME',
  'GH_CONFIG_DIR',
]) {
  process.env[key] = path.join(root, key);
  mkdirSync(process.env[key], { recursive: true });
}
const delay = Number(process.env.HEARTH_TEST_SHELL_DELAY_SECONDS || 0);
const shell = path.join(root, 'shell');
writeFileSync(
  shell,
  `#!/bin/sh
/bin/sleep ${delay}
case "$*" in
  *__HEARTH_LOGIN_SHELL_PATH__*) /usr/bin/printf '__HEARTH_LOGIN_SHELL_PATH__%s\\0' "$PATH" ;;
  *__HEARTH_AGENT_ENV__*) /usr/bin/printf '__HEARTH_AGENT_ENV__%s\\0%s\\0%s\\0%s\\0%s\\0\\0\\0\\0\\0' "$PATH" "$CODEX_HOME" "$CLAUDE_CONFIG_DIR" "$OPENCODE_CONFIG_DIR" "$PI_CODING_AGENT_DIR" ;;
  *) /usr/bin/printf '%s\\0%s\\0%s\\0%s\\0%s\\0\\0\\0\\0\\0' "$PATH" "$CODEX_HOME" "$CLAUDE_CONFIG_DIR" "$OPENCODE_CONFIG_DIR" "$PI_CODING_AGENT_DIR" ;;
esac
`,
  { mode: 0o700 },
);
process.env.SHELL = shell;
if (process.env.HEARTH_TEST_STARTUP_HISTORY === '1') {
  try {
    const seed = path.join(root, 'seed.mjs');
    execFileSync(
      'bun',
      ['build', path.join(__dirname, 'cold-start-seed.ts'), '--target=node', '--outfile', seed],
      { stdio: 'inherit' },
    );
    execFileSync('node', [seed, root], { stdio: 'inherit' });
  } catch (error) {
    console.error(error);
    rmSync(root, { recursive: true, force: true });
    app.exit(1);
  }
}
let frameMs;
let entryMs;
let finished = false;
const errors = [];
const start = performance.now();
app.on('browser-window-created', (_, window) => {
  window.once('ready-to-show', () => {
    frameMs ??= performance.now() - start;
  });
  window.webContents.on('render-process-gone', (_, details) => errors.push(details.reason));
  window.webContents.on('console-message', (event) => {
    if (event.level === 'error') errors.push(event.message);
  });
});
ipcMain.on('hearth:lifecycle:ready', () => {
  entryMs = performance.now() - start;
});
const timeout = setTimeout(() => finish(new Error('Cold startup timed out')), 30_000);
async function finish(error) {
  if (finished) return;
  finished = true;
  clearTimeout(timeout);
  clearInterval(poll);
  if (error) {
    console.error(error);
    app.exit(1);
    return;
  }
  console.log(
    'COLD_START',
    JSON.stringify({
      frameMs,
      entryMs,
      workspaceMs: performance.now() - start,
      shellDelaySeconds: delay,
      historyFixture: process.env.HEARTH_TEST_STARTUP_HISTORY === '1',
      errors,
    }),
  );
  if (process.env.HEARTH_TEST_STARTUP_INTERACTIONS === '1') {
    try {
      const window = BrowserWindow.getAllWindows()[0];
      const waitFor = async (expression) => {
        for (let index = 0; index < 120; index++) {
          if (await window.webContents.executeJavaScript(expression)) return;
          await new Promise((resolve) => setTimeout(resolve, 25));
        }
        throw new Error(`Lazy interface did not become ready: ${expression}`);
      };
      window.focus();
      const key = (keyCode, modifiers = []) => {
        window.webContents.sendInputEvent({ type: 'keyDown', keyCode, modifiers });
        window.webContents.sendInputEvent({ type: 'keyUp', keyCode, modifiers });
      };
      key('p', [process.platform === 'darwin' ? 'meta' : 'control']);
      await waitFor('!!document.querySelector("[cmdk-input]")');
      key('Escape');
      await waitFor('!document.querySelector("[cmdk-input]")');
      key(',', [process.platform === 'darwin' ? 'meta' : 'control']);
      await waitFor(`!!document.querySelector('[data-app-surface="settings"] main')`);
      assert.equal(errors.length, 0, errors.join('\n'));
      console.log('COLD_START_INTERACTIONS passed');
    } catch (error) {
      console.error(error);
      app.exit(1);
      return;
    }
  }
  if (process.env.HEARTH_TEST_STARTUP_MAINTENANCE === '1') {
    try {
      const window = BrowserWindow.getAllWindows()[0];
      const latencies = [];
      const deadline = performance.now() + 6_000;
      while (performance.now() < deadline) {
        const began = performance.now();
        await window.webContents.executeJavaScript('window.hearth.listProjects()');
        latencies.push(performance.now() - began);
        await new Promise((resolve) => setTimeout(resolve, 50));
      }
      latencies.sort((a, b) => a - b);
      console.log(
        'COLD_START_BACKGROUND_RPC',
        JSON.stringify({
          samples: latencies.length,
          p95Ms: latencies[Math.floor(latencies.length * 0.95)],
          maxMs: latencies.at(-1),
        }),
      );
      assert.equal(errors.length, 0, errors.join('\n'));
    } catch (error) {
      console.error(error);
      app.exit(1);
      return;
    }
  }
  // Let already-issued discovery RPCs settle before exercising the normal shutdown path.
  setTimeout(() => app.quit(), Math.min(delay * 1_000 + 100, 2_100));
}
app.on('will-quit', () => rmSync(root, { recursive: true, force: true }));
let checking = false;
const poll = setInterval(async () => {
  if (checking || finished) return;
  const window = BrowserWindow.getAllWindows()[0];
  if (!window || window.webContents.isLoadingMainFrame()) return;
  checking = true;
  try {
    const ready = await window.webContents.executeJavaScript(
      `!!document.querySelector('[data-app-surface="workbench"]') && !document.getElementById('startup-splash')`,
    );
    if (ready) {
      assert.equal(errors.length, 0, errors.join('\n'));
      finish();
    }
  } catch (error) {
    finish(error);
  } finally {
    checking = false;
  }
}, 25);
require(path.join(desktop, '.vite/build/main.js'));
