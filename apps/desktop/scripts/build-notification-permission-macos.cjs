#!/usr/bin/env node
const { execFileSync } = require('node:child_process');
const { mkdirSync, mkdtempSync, rmSync, writeFileSync } = require('node:fs');
const { tmpdir } = require('node:os');
const path = require('node:path');

if (process.platform !== 'darwin') process.exit(0);

const args = process.argv.slice(2);
const readArg = (name) => {
  const index = args.indexOf(name);
  return index >= 0 ? args[index + 1] : undefined;
};
const output = readArg('--output');
const bundleId = readArg('--bundle-id') || 'ai.hearthwork';
const targetArch = readArg('--arch') || process.arch;
if (!output) throw new Error('--output is required.');
if (targetArch !== 'arm64' && targetArch !== 'x64')
  throw new Error(`Unsupported macOS architecture: ${targetArch}`);

const workDirectory = mkdtempSync(path.join(tmpdir(), 'hearth-notification-permission-'));
try {
  const plist = path.join(workDirectory, 'Info.plist');
  writeFileSync(
    plist,
    `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>${bundleId}</string><key>CFBundleName</key><string>hearth-notification-permission</string></dict></plist>\n`,
  );
  mkdirSync(path.dirname(output), { recursive: true });
  execFileSync(
    'swiftc',
    [
      '-O',
      path.join(__dirname, '..', 'native', 'notification-permission-macos', 'main.swift'),
      '-target',
      `${targetArch === 'arm64' ? 'arm64' : 'x86_64'}-apple-macosx11.0`,
      '-o',
      output,
      '-Xlinker',
      '-sectcreate',
      '-Xlinker',
      '__TEXT',
      '-Xlinker',
      '__info_plist',
      '-Xlinker',
      plist,
    ],
    { stdio: 'inherit' },
  );
} finally {
  rmSync(workDirectory, { recursive: true, force: true });
}
