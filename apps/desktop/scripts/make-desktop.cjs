const { execFileSync } = require('node:child_process');
const { resolve } = require('node:path');
const root = resolve(__dirname, '..');
// Preserve the desktop:make platform/arch arguments used by release scripts.
const args = process.argv.slice(2).flatMap((value) => {
  if (value.startsWith('--platform=')) {
    const platform = value.slice('--platform='.length);
    const flag = { darwin: '--mac', win32: '--win', linux: '--linux' }[platform];
    if (!flag) throw new Error(`Unsupported platform: ${platform}`);
    return [flag];
  }
  if (value.startsWith('--arch=')) return [`--${value.slice('--arch='.length)}`];
  return [value];
});
execFileSync('bun', ['run', 'build'], { cwd: root, stdio: 'inherit' });
execFileSync(
  process.execPath,
  [
    require.resolve('electron-builder/cli.js'),
    '--config',
    'electron-builder.config.cjs',
    '--publish',
    'never',
    ...args,
  ],
  { cwd: root, stdio: 'inherit' },
);
