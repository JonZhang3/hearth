const { execFileSync } = require('node:child_process');
const { mkdirSync } = require('node:fs');
const path = require('node:path');
if (process.platform !== 'darwin') process.exit(0);
const args = process.argv.slice(2);
const output = args[args.indexOf('--output') + 1];
const arch = args.includes('--arch') ? args[args.indexOf('--arch') + 1] : process.arch;
if (!args.includes('--output') || !output || !['arm64', 'x64'].includes(arch))
  throw new Error('Valid --output and architecture are required.');
mkdirSync(path.dirname(output), { recursive: true });
execFileSync(
  '/usr/bin/xcrun',
  [
    'swiftc',
    '-O',
    path.join(__dirname, '../native/display-metrics-macos/main.swift'),
    '-target',
    `${arch === 'arm64' ? 'arm64' : 'x86_64'}-apple-macosx11.0`,
    '-o',
    output,
  ],
  { stdio: 'inherit' },
);
