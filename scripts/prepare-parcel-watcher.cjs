const { copyFileSync, cpSync, existsSync, mkdirSync, rmSync } = require('node:fs');
const { createRequire } = require('node:module');
const { dirname, join } = require('node:path');

const args = process.argv.slice(2);
const readArg = (name) => {
  const index = args.indexOf(name);
  return index >= 0 ? args[index + 1] : undefined;
};
const targetPlatform = readArg('--platform') || process.platform;
const targetArch = readArg('--arch') || process.arch;
const supportedArchitectures = new Set(['arm64', 'x64']);
if (!supportedArchitectures.has(targetArch)) {
  throw new Error(`Unsupported target architecture: ${targetArch}`);
}

const watcherPackagePath = require.resolve('@parcel/watcher/package.json', {
  paths: [join(__dirname, '..', 'packages', 'runtime')],
});
const watcherRequire = createRequire(watcherPackagePath);
const packagedModulesRoot = join(__dirname, '..', 'apps', 'desktop', '.native', 'node_modules');
const runtimePackages = ['detect-libc', 'is-glob', 'is-extglob', 'picomatch'];

rmSync(packagedModulesRoot, { recursive: true, force: true });
mkdirSync(packagedModulesRoot, { recursive: true });

const watcherRoot = dirname(watcherPackagePath);
let watcherBinding = join(watcherRoot, 'build', 'Release', 'watcher.node');
if (
  targetPlatform !== process.platform ||
  targetArch !== process.arch ||
  !existsSync(watcherBinding)
) {
  let bindingPackageName = `@parcel/watcher-${targetPlatform}-${targetArch}`;
  if (targetPlatform === 'linux') {
    const { MUSL, familySync } = watcherRequire('detect-libc');
    bindingPackageName += familySync() === MUSL ? '-musl' : '-glibc';
  }
  try {
    watcherBinding = watcherRequire.resolve(`${bindingPackageName}/watcher.node`);
  } catch (error) {
    throw new Error(
      `${bindingPackageName} is not installed. Run bun install --os=${targetPlatform} --cpu=${targetArch} before preparing native resources.`,
      { cause: error },
    );
  }
}
const packagedWatcherRoot = join(packagedModulesRoot, '@parcel', 'watcher');
const packagedWatcherBindingRoot = join(packagedWatcherRoot, 'build', 'Release');
mkdirSync(packagedWatcherBindingRoot, { recursive: true });
for (const fileName of ['package.json', 'index.js', 'wrapper.js', 'LICENSE'])
  copyFileSync(join(watcherRoot, fileName), join(packagedWatcherRoot, fileName));
copyFileSync(
  watcherBinding,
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
  throw new Error(`@parcel/watcher did not provide a native binding for ${targetPlatform}-${targetArch}.`);
