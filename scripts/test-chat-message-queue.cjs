const { execFileSync } = require('node:child_process');
const { mkdtempSync, rmSync } = require('node:fs');
const { tmpdir } = require('node:os');
const path = require('node:path');

// Bundle TypeScript syntax and workspace imports, but execute SQLite and node:test in Node.
const directory = mkdtempSync(path.join(tmpdir(), 'hearth-queue-tests-'));
const bundle = path.join(directory, 'queue.test.mjs');
try {
  execFileSync(
    'bun',
    [
      'build',
      'packages/runtime/src/chat-message-queue.node-test.ts',
      '--target=node',
      `--outfile=${bundle}`,
    ],
    {
      cwd: path.resolve(__dirname, '..'),
      stdio: 'inherit',
    },
  );
  execFileSync(process.execPath, ['--test', bundle], { stdio: 'inherit' });
} catch (error) {
  process.exitCode = error.status ?? 1;
} finally {
  rmSync(directory, { recursive: true, force: true });
}
