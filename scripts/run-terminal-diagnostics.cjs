// Launch a separate development instance without reusing existing Runtime or Chromium state.
const fs = require('node:fs');
const path = require('node:path');
const os = require('node:os');
const cp = require('node:child_process');
const root = path.resolve(__dirname, '..');
const directory = fs.mkdtempSync(path.join(os.tmpdir(), 'hearth-terminal-test-'));
const log = fs.openSync(path.join(directory, 'diagnostics.log'), 'a');
const hash = require('node:crypto').createHash('sha256');
for (const file of [
  'terminal-wheel.ts',
  'terminal-wheel-throttle.ts',
  'terminal-input.ts',
  'terminal-output-scheduler.ts',
  'terminal-tab-view.tsx',
])
  hash.update(
    fs.readFileSync(path.join(root, 'apps/desktop/src/renderer/features/terminal', file)),
  );
fs.writeFileSync(
  path.join(directory, 'build.json'),
  JSON.stringify(
    {
      startedAt: new Date().toISOString(),
      revision: cp
        .execFileSync('git', ['rev-parse', 'HEAD'], { cwd: root, encoding: 'utf8' })
        .trim(),
      terminalSourceHash: hash.digest('hex'),
    },
    null,
    2,
  ),
);
console.log(
  `Terminal test instance: ${directory}\nDiagnostics: ${path.join(directory, 'diagnostics.log')}`,
);
const child = cp.spawn('bun', ['run', 'desktop:dev'], {
  cwd: root,
  env: {
    ...process.env,
    HEARTH_TERMINAL_TEST_ROOT: directory,
    HEARTH_TERMINAL_TRACE: '1',
    VITE_HEARTH_TERMINAL_TRACE: '1',
  },
  stdio: ['inherit', 'pipe', 'pipe'],
});
for (const stream of [child.stdout, child.stderr])
  stream.on('data', (chunk) => {
    fs.writeSync(log, chunk);
    process.stdout.write(chunk);
  });
child.on('error', (error) => {
  console.error(error);
  fs.closeSync(log);
  process.exit(1);
});
child.on('exit', (code) => {
  fs.closeSync(log);
  process.exit(code ?? 1);
});
