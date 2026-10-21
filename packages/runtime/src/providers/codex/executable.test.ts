import { expect, test } from 'bun:test';
import { execFileSync } from 'node:child_process';
import { copyFileSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { CodexAppServerClient } from './client';
import { resolveCodexBinary } from './executable';

const windowsTest = process.platform === 'win32' ? test : test.skip;

function fixture(local: boolean, bundled: boolean, layout: 'bin' | 'codex') {
  const root = mkdtempSync(join(tmpdir(), 'hearth-codex-executable-'));
  const prefix = join(root, 'CLI with spaces 中文');
  const bin = local ? join(prefix, 'node_modules', '.bin') : prefix;
  const packageRoot = join(prefix, 'node_modules', '@openai', 'codex');
  const nativePackage = bundled
    ? packageRoot
    : join(packageRoot, 'node_modules', '@openai', `codex-win32-${process.arch}`);
  const target = process.arch === 'arm64' ? 'aarch64' : 'x86_64';
  const native = join(nativePackage, 'vendor', `${target}-pc-windows-msvc`, layout, 'codex.exe');
  mkdirSync(bin, { recursive: true });
  mkdirSync(dirname(native), { recursive: true });
  writeFileSync(join(packageRoot, 'package.json'), JSON.stringify({ name: '@openai/codex' }));
  if (!bundled)
    writeFileSync(
      join(nativePackage, 'package.json'),
      JSON.stringify({ name: `@openai/codex-win32-${process.arch}` }),
    );
  const shim = join(bin, 'codex.cmd');
  writeFileSync(shim, '@echo off\r\nexit /b 99\r\n');
  writeFileSync(native, 'fixture');
  const environment = Object.fromEntries(
    Object.entries(process.env).filter(([key]) => key.toUpperCase() !== 'PATH'),
  );
  environment.Path = `${bin};${process.env.PATH ?? process.env.Path ?? ''}`;
  return { root, bin, native, shim, environment };
}

for (const local of [false, true]) {
  for (const layout of ['bin', 'codex'] as const) {
    windowsTest(
      `resolves ${local ? 'local' : 'global'} npm Codex shims with vendor/${layout}`,
      () => {
        const f = fixture(local, layout === 'codex', layout);
        try {
          expect(resolveCodexBinary('codex', f.root, f.environment)).toBe(f.native);
          expect(resolveCodexBinary(f.shim, f.root, f.environment)).toBe(f.native);
        } finally {
          rmSync(f.root, { recursive: true, force: true });
        }
      },
    );
  }
}

windowsTest('preserves direct executables, custom wrappers and missing commands', () => {
  const f = fixture(false, false, 'bin');
  try {
    expect(resolveCodexBinary(f.native, f.root, f.environment)).toBe(f.native);
    const custom = join(f.bin, 'custom.cmd');
    writeFileSync(custom, '@echo off\r\n');
    expect(resolveCodexBinary(custom, f.root, f.environment)).toBe(custom);
    expect(resolveCodexBinary('missing-codex-fixture', f.root, f.environment)).toBe(
      'missing-codex-fixture',
    );
    const nativeOnPath = join(f.bin, 'codex.exe');
    writeFileSync(nativeOnPath, 'fixture');
    expect(resolveCodexBinary('codex', f.root, f.environment).toLowerCase()).toBe(
      nativeOnPath.toLowerCase(),
    );
  } finally {
    rmSync(f.root, { recursive: true, force: true });
  }
});

windowsTest(
  'exchanges RPC through resolved npm Codex without shell expansion',
  async () => {
    const f = fixture(false, false, 'bin');
    try {
      // A native Node executable stands in for Codex, using its app-server argument as a script.
      copyFileSync(
        execFileSync('node', ['-p', 'process.execPath'], { encoding: 'utf8' }).trim(),
        f.native,
      );
      writeFileSync(
        join(f.root, 'app-server'),
        `const readline = require('node:readline');
readline.createInterface({ input: process.stdin }).on('line', line => {
  const message = JSON.parse(line);
  console.log(JSON.stringify({ id: message.id, result: { args: process.argv.slice(2), method: message.method } }));
});
`,
      );
      const config = 'probe="spaces & pipes | parentheses (test) and 中文"';
      for (const binary of ['codex', f.shim]) {
        const client = new CodexAppServerClient(
          binary,
          f.root,
          f.environment,
          undefined,
          undefined,
          [config],
        );
        try {
          expect(await client.request('account/rateLimits/read', {}, 5_000)).toEqual({
            args: ['--config', config],
            method: 'account/rateLimits/read',
          });
        } finally {
          await client.close();
        }
      }
    } finally {
      rmSync(f.root, { recursive: true, force: true });
    }
  },
  20_000,
);

test.skipIf(process.platform === 'win32')(
  'keeps the configured executable unchanged on Unix',
  () => {
    expect(resolveCodexBinary('/usr/local/bin/codex', '/tmp', {})).toBe('/usr/local/bin/codex');
  },
);
