const { app, utilityProcess } = require('electron');
const { mkdtempSync, rmSync, existsSync } = require('node:fs');
const { tmpdir } = require('node:os');
const { join, resolve } = require('node:path');
const { spawnSync } = require('node:child_process');
const directory = mkdtempSync(join(tmpdir(), 'hearth-pi-sdk-'));
app.setPath('userData', join(directory, 'electron'));
const root = process.env.HEARTH_PI_TEST_ROOT || resolve('apps/desktop/.pi-sdk');
let worker;
const timer = setTimeout(() => finish(1), 30000);
function finish(code) {
  clearTimeout(timer);
  worker?.kill();
  rmSync(directory, { recursive: true, force: true });
  app.exit(code);
}
app
  .whenReady()
  .then(() => {
    if (!existsSync(join(root, 'node_modules/@earendil-works/pi-coding-agent/package.json')))
      throw new Error('Pi SDK resources missing');
    const env = {
      PATH: '/usr/bin:/bin',
      HOME: directory,
      USERPROFILE: directory,
      HEARTH_PI_SDK_ROOT: root,
    };
    for (const binary of ['node', 'npm', 'npx'])
      if (spawnSync(binary, ['--version'], { env }).error?.code !== 'ENOENT')
        throw new Error(`Unexpected system ${binary}`);
    worker = utilityProcess.fork(resolve('apps/desktop/test/pi-sdk-worker.mjs'), [], {
      stdio: 'pipe',
      env,
    });
    worker.stderr.on('data', (data) => process.stderr.write(data));
    worker.on('message', (result) => {
      if (!result.ok) {
        console.error(result.error);
        finish(1);
      } else {
        console.log(`PI_SDK_ELECTRON: PASS ${result.version}, MCP and codemode without Node/npm`);
        finish(0);
      }
    });
    worker.on('exit', (code) => {
      if (code) finish(code);
    });
  })
  .catch((error) => {
    console.error(error);
    finish(1);
  });
