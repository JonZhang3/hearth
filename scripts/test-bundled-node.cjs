const { execFileSync } = require('node:child_process');
const { mkdtempSync, rmSync } = require('node:fs');
const { tmpdir } = require('node:os');
const path = require('node:path');

const suites = {
  'chat-queue': 'chat-message-queue',
  'chat-branching': 'chat-branching',
};
const name = process.argv[2];
if (!Object.hasOwn(suites, name)) {
  console.error(`Select one suite: ${Object.keys(suites).join(', ')}`);
  process.exit(1);
}

// Bundle workspace imports but keep SQLite and node:test on the Node runtime.
const root = path.resolve(__dirname, '..');
const directory = mkdtempSync(path.join(tmpdir(), 'hearth-node-tests-'));
const bundle = path.join(directory, 'suite.test.mjs');
try {
  execFileSync(
    'bun',
    [
      'build',
      `packages/runtime/src/${suites[name]}.node-test.ts`,
      '--target=node',
      `--outfile=${bundle}`,
    ],
    { cwd: root, stdio: 'inherit' },
  );
  execFileSync(process.execPath, ['--test', bundle], { cwd: root, stdio: 'inherit' });
} catch (error) {
  process.exitCode = error.status ?? 1;
} finally {
  rmSync(directory, { recursive: true, force: true });
}
