import './bundle-plugins.ts';
import { mkdir, readFile, writeFile } from 'node:fs/promises';
import { createHash } from 'node:crypto';
import { resolve } from 'node:path';

const root = resolve(import.meta.dir, '..');
const output = resolve(root, 'apps/desktop/.remote-relay');
const manifestRoot = resolve(root, 'packages/runtime/remote');
const manifest = JSON.parse(await readFile(resolve(manifestRoot, 'package.json'), 'utf8')) as {
  dependencies: Record<string, string>;
};
// Keep UMD packages such as jsonc-parser external: their indirect relative require calls
// must resolve beside the installed package, not beside the single-file relay bundle.
const external = Object.keys(manifest.dependencies).filter((name) => !name.startsWith('@xterm/'));
await mkdir(output, { recursive: true });
const initial = await Bun.build({
  entrypoints: [resolve(root, 'packages/runtime/src/remote-relay-entry.ts')],
  target: 'node',
  format: 'esm',
  external,
});
if (!initial.success) throw new Error(initial.logs.map(String).join('\n'));
const lock = await readFile(resolve(manifestRoot, 'package-lock.json'));
const buildId = createHash('sha256')
  .update(await initial.outputs[0]!.text())
  .update(lock)
  .digest('hex');
const result = await Bun.build({
  entrypoints: [resolve(root, 'packages/runtime/src/remote-relay-entry.ts')],
  target: 'node',
  format: 'esm',
  external,
  define: { HEARTH_RELAY_BUILD_ID: JSON.stringify(buildId) },
});
if (!result.success) throw new Error(result.logs.map(String).join('\n'));
await writeFile(
  resolve(output, 'relay.mjs'),
  await result.outputs[0]!.arrayBuffer().then((bytes) => Buffer.from(bytes)),
);
await writeFile(
  resolve(output, 'package.json'),
  await readFile(resolve(manifestRoot, 'package.json')),
);
await writeFile(resolve(output, 'package-lock.json'), lock);
await writeFile(resolve(output, 'manifest.json'), JSON.stringify({ buildId }, null, 2) + '\n');
process.stdout.write(`Built SSH relay ${buildId.slice(0, 12)}\n`);
