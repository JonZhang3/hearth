const { execFileSync } = require('node:child_process');
const { resolve } = require('node:path');
const root = resolve(__dirname, '../../..');
for (const script of ['scripts/bundle-plugins.ts', 'scripts/build-remote-relay.ts']) {
  execFileSync('bun', [resolve(root, script)], { cwd: root, stdio: 'inherit' });
}
execFileSync(process.execPath, [resolve(__dirname, 'prepare-skills-cli.cjs')], {
  stdio: 'inherit',
});
