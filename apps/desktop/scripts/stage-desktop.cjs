const { cpSync, mkdirSync, readFileSync, rmSync, symlinkSync, writeFileSync } = require('node:fs');
const { join, resolve } = require('node:path');
const root = resolve(__dirname, '..');
const staging = join(root, '.packaged-app');
const manifest = JSON.parse(readFileSync(join(root, 'package.json'), 'utf8'));
rmSync(staging, { recursive: true, force: true });
mkdirSync(staging, { recursive: true });
for (const name of ['LICENSE', 'NOTICE'])
  cpSync(join(root, '../..', name), join(staging, name));
for (const name of ['build', 'renderer'])
  cpSync(join(root, '.vite', name), join(staging, '.vite', name), {
    recursive: true,
    filter: (source) => !source.endsWith('.map'),
  });
// Vite bundles application dependencies; only the updater remains an external package.
writeFileSync(
  join(staging, 'package.json'),
  JSON.stringify(
    {
      name: manifest.name,
      productName: manifest.productName,
      version: manifest.version,
      description: manifest.description,
      author: manifest.author,
      license: manifest.license,
      main: manifest.main,
      dependencies: { 'electron-updater': manifest.dependencies['electron-updater'] },
    },
    null,
    2,
  ),
);
symlinkSync(
  join(root, 'node_modules'),
  join(staging, 'node_modules'),
  process.platform === 'win32' ? 'junction' : 'dir',
);
