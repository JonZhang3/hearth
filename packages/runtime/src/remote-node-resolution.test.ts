import { expect, test } from 'bun:test';
import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { resolveRemoteNode } from './remote-node-resolution.ts';

const host = { platform: 'linux', arch: 'x64' } as const;
const output = (version = 'v22.19.0', npm = true, arch = 'x64') =>
  `HEARTH_NODE_TOOLCHAIN ${JSON.stringify({ nodePath: '/opt/node/bin/node', version, abi: '127', platform: 'linux', arch })}\n${npm ? 'HEARTH_NPM_PATH /usr/local/bin/npm\nHEARTH_NPM_VERSION\n10.9.3\n' : ''}`;

test('accepts the minimum Node version and split Node/npm locations', async () => {
  const result = await resolveRemoteNode(host, async (script) =>
    script.includes('command -v node 2>') ? '/opt/node/bin/node\n' : output(),
  );
  expect(result).toMatchObject({
    version: 'v22.19.0',
    nodePath: '/opt/node/bin/node',
    npmPath: '/usr/local/bin/npm',
  });
});

for (const [name, response] of [
  ['old Node', output('v22.18.0')],
  ['missing npm', output('v22.19.0', false)],
  ['wrong architecture', output('v22.19.0', true, 'arm64')],
  ['prerelease Node', output('v24.0.0-pre')],
  ['unsafe path', output().replace('/opt/node/bin/node', '/opt/node\\u0000')],
] as const) {
  test(`rejects ${name} and leaves automatic deployment available`, async () => {
    expect(
      await resolveRemoteNode(host, async (script) =>
        script.includes('command -v node 2>')
          ? '/opt/node/bin/node\n'
          : script.includes('-lc')
            ? ''
            : response,
      ),
    ).toBeUndefined();
  });
}

test('a failed candidate does not prevent discovery through the login shell', async () => {
  const calls: string[] = [];
  const result = await resolveRemoteNode(host, async (script) => {
    calls.push(script);
    if (script.includes('command -v node 2>')) return '/broken/node\n';
    if (script.includes('/broken/node')) throw new Error('glibc unavailable');
    if (script.includes('-lc')) return 'login banner\n/opt/custom/node\n';
    return output();
  });
  expect(result?.version).toBe('v22.19.0');
  expect(calls.some((script) => script.includes('-lc'))).toBe(true);
});

test('a remote Node without SQLite support is rejected', async () => {
  expect(
    await resolveRemoteNode(host, async (script) => {
      if (script.includes('command -v node 2>')) return '/opt/node/bin/node\n';
      if (script.includes('-lc')) return '';
      throw new Error('No such built-in module: node:sqlite');
    }),
  ).toBeUndefined();
});

(process.platform === 'win32' ? test.skip : test)(
  'discovers and probes the actual host Node/npm without shell configuration',
  async () => {
    const run = promisify(execFile);
    const result = await resolveRemoteNode(
      { platform: process.platform as 'darwin' | 'linux', arch: process.arch as 'arm64' | 'x64' },
      async (script, timeout) => {
        const { stdout } = await run('/bin/sh', ['-c', script], { timeout });
        return stdout;
      },
    );
    const actual = JSON.parse(
      (await run('node', ['-p', 'JSON.stringify({path:process.execPath,version:process.version})']))
        .stdout,
    );
    expect(result?.nodePath).toBe(actual.path);
    expect(result?.version).toBe(actual.version);
    expect(result?.npmVersion).toMatch(/^\d+\.\d+\.\d+$/);
  },
);

test('Windows probes quoted native paths and accepts a complete toolchain', async () => {
  const scripts: string[] = [];
  const result = await resolveRemoteNode({ platform: 'win32', arch: 'x64' }, async (script) => {
    const decoded = Buffer.from(script.split(' ').at(-1)!, 'base64').toString('utf16le');
    scripts.push(decoded);
    if (!decoded.includes('HEARTH_NODE_TOOLCHAIN')) return 'C:\\Program Files\\nodejs\\node.exe\n';
    return `HEARTH_NODE_TOOLCHAIN ${JSON.stringify({ nodePath: 'C:\\Program Files\\nodejs\\node.exe', version: 'v24.21.0', abi: '137', platform: 'win32', arch: 'x64' })}\nHEARTH_NPM_PATH C:\\Program Files\\nodejs\\npm.cmd\nHEARTH_NPM_VERSION\n11.6.0\n`;
  });
  expect(result?.nodePath).toBe('C:\\Program Files\\nodejs\\node.exe');
  expect(scripts[1]).toContain("& 'C:\\Program Files\\nodejs\\node.exe'");
});
