const { execFileSync } = require('node:child_process');
const { resolve } = require('node:path');
const root = resolve(__dirname, '../../..');
execFileSync('bun', [resolve(root, 'scripts/build-remote-relay.ts')], {
  cwd: root,
  stdio: 'inherit',
});
execFileSync(process.execPath, [resolve(__dirname, 'prepare-skills-cli.cjs')], {
  stdio: 'inherit',
});
