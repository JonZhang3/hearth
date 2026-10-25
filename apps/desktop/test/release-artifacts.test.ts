import { describe, expect, test } from 'bun:test';
import { mkdtempSync, mkdirSync, writeFileSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createHash } from 'node:crypto';
import { parse, stringify } from 'yaml';
import { prepareReleaseArtifacts } from '../scripts/release-artifacts.cjs';

function fixture() {
  const root = mkdtempSync(join(tmpdir(), 'hearth-release-'));
  const version = '0.3.0';
  const hash = createHash('sha512').update('artifact').digest('base64');
  const manifest = (directory: string, name: string, files: string[]) =>
    writeFileSync(
      join(directory, name),
      stringify({ version, files: files.map((url) => ({ url, size: 8, sha512: hash })) }),
    );
  for (const arch of ['x64', 'arm64']) {
    const directory = join(root, arch);
    mkdirSync(directory);
    for (const ext of ['dmg', 'zip', 'zip.blockmap', 'AppImage', 'deb', 'rpm'])
      writeFileSync(join(directory, `Hearth-${version}-${arch}.${ext}`), 'artifact');
    manifest(directory, 'latest-mac.yml', [`Hearth-${version}-${arch}.zip`]);
    manifest(directory, arch === 'arm64' ? 'latest-linux-arm64.yml' : 'latest-linux.yml', [
      `Hearth-${version}-${arch}.AppImage`,
    ]);
  }
  for (const ext of ['exe', 'exe.blockmap'])
    writeFileSync(join(root, `Hearth-${version}-x64-setup.${ext}`), 'artifact');
  manifest(root, 'latest.yml', [`Hearth-${version}-x64-setup.exe`]);
  return { root, version, cleanup: () => rmSync(root, { recursive: true, force: true }) };
}
describe('release assembly', () => {
  test('merges both macOS architectures without dropping a ZIP', () => {
    const f = fixture();
    try {
      const files = prepareReleaseArtifacts(f.root, f.version);
      const manifest = parse(readFileSync(join(f.root, 'latest-mac.yml'), 'utf8'));
      expect(manifest.files.map((file: { url: string }) => file.url).sort()).toEqual([
        'Hearth-0.3.0-arm64.zip',
        'Hearth-0.3.0-x64.zip',
      ]);
      expect(files).toHaveLength(18);
    } finally {
      f.cleanup();
    }
  });
  test('refuses incomplete releases', () => {
    const f = fixture();
    try {
      rmSync(join(f.root, 'arm64/Hearth-0.3.0-arm64.AppImage'));
      expect(() => prepareReleaseArtifacts(f.root, f.version)).toThrow('Missing release artifact');
    } finally {
      f.cleanup();
    }
  });
  test('requires each architecture in metadata even when its installer exists', () => {
    const f = fixture();
    try {
      rmSync(join(f.root, 'arm64/latest-mac.yml'));
      expect(() => prepareReleaseArtifacts(f.root, f.version)).toThrow('Missing architecture');
    } finally {
      f.cleanup();
    }
  });
  test('refuses tampered bytes and mismatched manifest versions', () => {
    const f = fixture();
    try {
      writeFileSync(join(f.root, 'x64/Hearth-0.3.0-x64.zip'), 'tampered');
      expect(() => prepareReleaseArtifacts(f.root, f.version)).toThrow('hash or size mismatch');
      writeFileSync(join(f.root, 'x64/Hearth-0.3.0-x64.zip'), 'artifact');
      expect(() => prepareReleaseArtifacts(f.root, '0.4.0')).toThrow();
    } finally {
      f.cleanup();
    }
  });
});
