const { copyFileSync, cpSync, existsSync, mkdirSync, rmSync } = require('node:fs');
const { createRequire } = require('node:module');
const { dirname, join } = require('node:path');

const watcherPackagePath = require.resolve('@parcel/watcher/package.json', {
  paths: [join(__dirname, '..', 'packages', 'runtime')],
});
const watcherRequire = createRequire(watcherPackagePath);
const packagedModulesRoot = join(__dirname, '..', 'apps', 'desktop', '.native', 'node_modules');
const runtimePackages = ['detect-libc', 'is-glob', 'is-extglob', 'picomatch'];

rmSync(packagedModulesRoot, { recursive: true, force: true });
mkdirSync(packagedModulesRoot, { recursive: true });

const watcherRoot = dirname(watcherPackagePath);
const packagedWatcherRoot = join(packagedModulesRoot, '@parcel', 'watcher');
const packagedWatcherBindingRoot = join(packagedWatcherRoot, 'build', 'Release');
mkdirSync(packagedWatcherBindingRoot, { recursive: true });
for (const fileName of ['package.json', 'index.js', 'wrapper.js', 'LICENSE'])
  copyFileSync(join(watcherRoot, fileName), join(packagedWatcherRoot, fileName));
copyFileSync(
  join(watcherRoot, 'build', 'Release', 'watcher.node'),
  join(packagedWatcherBindingRoot, 'watcher.node'),
);

for (const packageName of runtimePackages) {
  const packagePath = watcherRequire.resolve(`${packageName}/package.json`);
  const packageRoot = dirname(packagePath);
  const destination = join(packagedModulesRoot, ...packageName.split('/'));
  cpSync(packageRoot, destination, {
    recursive: true,
    filter: (source) =>
      source === packageRoot || !source.startsWith(join(packageRoot, 'node_modules')),
  });
}

const nativeBinding = join(packagedWatcherBindingRoot, 'watcher.node');
if (!existsSync(nativeBinding))
  throw new Error('@parcel/watcher did not provide a native binding for the packaging host.');
