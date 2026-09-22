const { chmodSync, copyFileSync, cpSync, existsSync, mkdirSync, rmSync } = require('node:fs');
const { dirname, join } = require('node:path');

const packagePath = require.resolve('node-pty/package.json', {
  paths: [join(__dirname, '..', 'packages', 'runtime')],
});
const packageRoot = dirname(packagePath);

if (process.platform !== 'win32') {
  const helpers = [
    join(packageRoot, 'prebuilds', `${process.platform}-${process.arch}`, 'spawn-helper'),
    join(packageRoot, 'build', 'Release', 'spawn-helper'),
  ];
  for (const helper of helpers) {
    if (existsSync(helper)) chmodSync(helper, 0o755);
  }
}

const packagedRoot = join(__dirname, '..', 'apps', 'desktop', '.native', 'node-pty');
rmSync(packagedRoot, { recursive: true, force: true });
mkdirSync(packagedRoot, { recursive: true });
copyFileSync(join(packageRoot, 'package.json'), join(packagedRoot, 'package.json'));
cpSync(join(packageRoot, 'lib'), join(packagedRoot, 'lib'), {
  recursive: true,
  filter: (source) => !source.endsWith('.map') && !source.endsWith('.test.js'),
});
cpSync(
  join(packageRoot, 'prebuilds', `${process.platform}-${process.arch}`),
  join(packagedRoot, 'prebuilds', `${process.platform}-${process.arch}`),
  { recursive: true },
);
const packagedHelper = join(
  packagedRoot,
  'prebuilds',
  `${process.platform}-${process.arch}`,
  'spawn-helper',
);
if (existsSync(packagedHelper)) chmodSync(packagedHelper, 0o755);
