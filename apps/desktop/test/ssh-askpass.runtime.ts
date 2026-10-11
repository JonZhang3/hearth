import assert from 'node:assert/strict';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import ssh2 from '../../../packages/runtime/node_modules/ssh2/lib/index.js';
import { SshTargetSchema, SshResolvedConfigSchema } from '@hearth/contracts';
import {
  connectSshTransport,
  type SshTransport,
} from '../../../packages/runtime/src/ssh-transport.ts';

async function verify(): Promise<void> {
  assert.ok(process.versions.electron, 'This test must run in an Electron UtilityProcess.');
  const directory = await mkdtemp(join(tmpdir(), 'hearth-electron-askpass-'));
  const key = ssh2.utils.generateKeyPairSync('ed25519');
  const secret = '口令 "$() & test';
  const clients = new Set<any>();
  const server = new ssh2.Server({ hostKeys: [key.private] }, (client) => {
    clients.add(client);
    client.once('close', () => clients.delete(client));
    client.on('error', () => undefined);
    client.on('authentication', (auth) => {
      if (auth.method === 'password' && auth.password === secret) auth.accept();
      else auth.reject(['password']);
    });
    client.on('ready', () =>
      client.on('session', (accept) => {
        const session = accept();
        session.on('exec', (accept) => {
          const stream = accept();
          stream.write('authenticated\n');
          stream.exit(0);
          stream.end();
        });
      }),
    );
  });
  let transport: SshTransport | undefined;
  try {
    await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
    const address = server.address();
    assert.ok(address && typeof address !== 'string');
    const now = new Date().toISOString();
    const target = SshTargetSchema.parse({
      id: 'test',
      label: 'Test',
      source: 'manual',
      gssapiAuthentication: true,
      host: '127.0.0.1',
      username: 'developer',
      port: address.port,
      createdAt: now,
      updatedAt: now,
    });
    const config = SshResolvedConfigSchema.parse({
      gssapiAuthentication: true,
      hostname: target.host,
      user: target.username,
      port: target.port,
      identityFiles: [],
      identityAgent: 'none',
      identitiesOnly: false,
      forwardAgent: false,
      controlMaster: 'no',
      controlPersist: 'no',
      userKnownHostsFiles: [],
      globalKnownHostsFiles: [],
      strictHostKeyChecking: 'ask',
    });
    const prompts: string[] = [];
    transport = await connectSshTransport(
      target,
      config,
      join(directory, 'known_hosts'),
      async (question) => {
        prompts.push(question.kind);
        return question.kind === 'host-key' ? 'yes' : secret;
      },
    );
    const stream = await transport.exec('probe');
    let text = '';
    await new Promise<void>((resolve, reject) => {
      stream.on('data', (bytes) => {
        text += bytes;
      });
      stream.once('error', reject);
      stream.once('end', resolve);
      stream.end();
    });
    assert.equal(text, 'authenticated\n');
    assert.deepEqual(prompts, ['host-key', 'password']);
  } finally {
    transport?.close();
    for (const client of clients) client.end();
    await new Promise<void>((resolve) => server.close(() => resolve()));
    await rm(directory, { recursive: true, force: true });
  }
}
void verify().then(
  () => {
    process.parentPort?.postMessage({ ok: true });
  },
  (error) => {
    process.parentPort?.postMessage({ ok: false, message: String(error.stack ?? error) });
  },
);
