const { chmodSync, copyFileSync, cpSync, existsSync, mkdirSync, rmSync } = require('node:fs');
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

const packagePath = require.resolve('node-pty/package.json', {
  paths: [join(__dirname, '..', 'packages', 'runtime')],
});
const packageRoot = dirname(packagePath);

if (targetPlatform !== 'win32') {
  const helpers = [
    join(packageRoot, 'prebuilds', `${targetPlatform}-${targetArch}`, 'spawn-helper'),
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
  join(packageRoot, 'prebuilds', `${targetPlatform}-${targetArch}`),
  join(packagedRoot, 'prebuilds', `${targetPlatform}-${targetArch}`),
  { recursive: true },
);
const packagedHelper = join(
  packagedRoot,
  'prebuilds',
  `${targetPlatform}-${targetArch}`,
  'spawn-helper',
);
if (existsSync(packagedHelper)) chmodSync(packagedHelper, 0o755);
