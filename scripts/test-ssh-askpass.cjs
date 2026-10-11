const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const { constants } = require('node:fs');
const path = require('node:path');
const os = require('node:os');
const { execFile } = require('node:child_process');
const { promisify } = require('node:util');
const { createRequire } = require('node:module');
const run = promisify(execFile);
const root = path.resolve(__dirname, '..');
const desktopRequire = createRequire(path.join(root, 'apps/desktop/package.json'));
const { flipFuses, getCurrentFuseWire, FuseVersion, FuseV1Options } =
  desktopRequire('@electron/fuses');

async function verify() {
  const directory = await fs.mkdtemp(path.join(os.tmpdir(), 'hearth-fused-ssh-test-'));
  try {
    const runtime = path.join(directory, 'ssh-runtime.cjs');
    await run(
      'bun',
      [
        'build',
        'apps/desktop/test/ssh-askpass.runtime.ts',
        '--target=node',
        '--format=cjs',
        '--external',
        'cpu-features',
        '--outfile',
        runtime,
      ],
      { cwd: root },
    );
    const executable = desktopRequire('electron');
    const mac = process.platform === 'darwin';
    const source = mac ? path.resolve(executable, '../../..') : path.dirname(executable);
    const copy = path.join(directory, mac ? 'Electron.app' : 'electron');
    // Preserve relative symlinks: rewritten framework links could modify the original installation.
    await fs.cp(source, copy, {
      recursive: true,
      verbatimSymlinks: true,
      mode: constants.COPYFILE_FICLONE,
    });
    const binary = mac
      ? path.join(copy, 'Contents/MacOS/Electron')
      : path.join(copy, path.basename(executable));
    await flipFuses(mac ? copy : binary, {
      version: FuseVersion.V1,
      [FuseV1Options.RunAsNode]: false,
      resetAdHocDarwinSignature: mac,
    });
    const wire = await getCurrentFuseWire(mac ? copy : binary);
    assert.equal(wire[FuseV1Options.RunAsNode], 48, 'RunAsNode must be disabled.');
    const env = { ...process.env };
    delete env.ELECTRON_RUN_AS_NODE;
    const result = await run(
      binary,
      [path.join(root, 'apps/desktop/test/ssh-askpass.electron.cjs'), runtime],
      { env, timeout: 25000 },
    );
    process.stdout.write(result.stdout);
  } finally {
    await fs.rm(directory, { recursive: true, force: true });
  }
}
verify().catch((error) => {
  console.error(error.stderr || error);
  process.exitCode = 1;
});
