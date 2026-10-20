const { execFileSync } = require('node:child_process');
const { mkdirSync } = require('node:fs');
const path = require('node:path');
if (process.platform !== 'darwin') process.exit(0);
const args = process.argv.slice(2);
const output = args.includes('--output')
  ? args[args.indexOf('--output') + 1]
  : path.join(__dirname, '../.native/window-header.node');
const arch = args.includes('--arch') ? args[args.indexOf('--arch') + 1] : process.arch;
if (!output || !['arm64', 'x64'].includes(arch)) throw new Error('Invalid output or architecture');
mkdirSync(path.dirname(output), { recursive: true });
execFileSync(
  'xcrun',
  [
    'clang++',
    '-std=c++17',
    '-DNAPI_VERSION=8',
    '-fobjc-arc',
    '-shared',
    '-undefined',
    'dynamic_lookup',
    '-framework',
    'AppKit',
    '-arch',
    arch === 'arm64' ? 'arm64' : 'x86_64',
    '-mmacosx-version-min=11.0',
    '-I',
    require('node-api-headers').include_dir,
    path.join(__dirname, '../native/window-header-macos/main.mm'),
    '-o',
    output,
  ],
  { stdio: 'inherit' },
);
