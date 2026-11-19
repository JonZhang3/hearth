// Bundles the original read-only discovery rules for the embedded Go engine.
import { resolve, dirname, relative, join } from 'node:path';
import { createHash } from 'node:crypto';
import { readFile, readdir, stat, writeFile } from 'node:fs/promises';
const root = resolve(import.meta.dir, '../../..');
// Bun emits module paths relative to cwd. Keep the license scan and bundle
// identical when invoked from go generate or from the repository root.
process.chdir(root);
const modules: Record<string, string> = {
  'node:path': `const h=globalThis.__hearthHost; export const sep=h.sep; export const resolve=(...p)=>h.path('resolve',p); export const relative=(...p)=>h.path('relative',p); export const isAbsolute=(p)=>h.path('isAbsolute',[p]); export const basename=(...p)=>h.path('basename',p); export const dirname=(...p)=>h.path('dirname',p); export const posix={join:(...p)=>h.posix('join',p), normalize:(p)=>h.posix('normalize',[p]),dirname:(p)=>h.posix('dirname',[p]),basename:(...p)=>h.posix('basename',p),relative:(...p)=>h.posix('relative',p)};`,
  'node:crypto': `export function createHash(name){let text='';return {update(value){text+=value;return this},digest(format){return __hearthHost.sha256(text)}}}`,
  'node:fs/promises': `const h=globalThis.__hearthHost; const stat=(v)=>({size:v.size,isFile:()=>v.file,isDirectory:()=>v.directory,isSymbolicLink:()=>v.symlink}); export async function realpath(p){return h.realpath(p)}; export async function lstat(p){return stat(h.stat(p))};export async function readdir(p){return h.readdir(p).map(v=>({name:v.name,...stat(v)}))};export async function open(p){const f=h.open(p);return {stat:async()=>stat(h.fstat(f)),read:async(buffer,off,len,position)=>{const data=h.read(f,len,position);buffer.set(data,off);return {bytesRead:data.length}},close:async()=>h.close(f)}};`,
};
const result = await Bun.build({
  entrypoints: [resolve(root, 'packages/runtime/src/script-discovery.ts')],
  target: 'browser',
  format: 'iife',
  naming: 'script-discovery.js',
  plugins: [
    {
      name: 'host',
      setup(build) {
        build.onResolve({ filter: /^@hearth\/contracts$/ }, () => ({
          path: resolve(root, 'packages/contracts/src/script.ts'),
        }));
        build.onLoad({ filter: /[\\/]script-discovery\.ts$/ }, async ({ path }) => ({
          contents:
            (await Bun.file(path).text()) +
            '\nglobalThis.__hearthDiscover = discoverScriptCommands;',
          loader: 'ts',
        }));
        build.onResolve({ filter: /^node:/ }, ({ path }) => ({ path, namespace: 'native-host' }));
        build.onLoad({ filter: /.*/, namespace: 'native-host' }, ({ path }) => ({
          contents:
            modules[path] ??
            (() => {
              throw new Error('Unmapped ' + path);
            })(),
          loader: 'js',
        }));
      },
    },
  ],
});
if (!result.success) {
  console.error(result.logs);
  process.exit(1);
}
const output = await result.outputs[0]!.text();
const sourcePaths = [...output.matchAll(/^\s*\/\/ ((?:packages|node_modules)\/[^\n]+)$/gm)].map(
  (match) => match[1]!,
);
const inputs = new Map<string, string>();
const packages = new Map<
  string,
  { name: string; version: string; license: string; notices: string[] }
>();
for (const source of [...sourcePaths, 'apps/desktop-native/scripts/generate-script-discovery.ts']) {
  const path = resolve(root, source);
  inputs.set(
    source,
    createHash('sha256')
      .update(await readFile(path))
      .digest('hex'),
  );
  if (!source.startsWith('node_modules/')) continue;
  let directory = dirname(path);
  while (directory !== root) {
    const metadata = join(directory, 'package.json');
    if (
      await stat(metadata)
        .then((s) => s.isFile())
        .catch(() => false)
    ) {
      const pkg = JSON.parse(await readFile(metadata, 'utf8'));
      if (pkg.name && pkg.version) {
        if (!packages.has(pkg.name)) {
          const notices = [];
          for (const file of (await readdir(directory)).sort()) {
            if (
              /^(?:licen[sc]e|notice|copying)(?:[.\-]|$)/i.test(file) &&
              (await stat(join(directory, file))).isFile()
            )
              notices.push(await readFile(join(directory, file), 'utf8'));
          }
          if (notices.length === 0 && pkg.repository?.url?.includes('nodable/val-parsers')) {
            // This upstream package omits its repository license from the npm archive.
            const licensePath = 'apps/desktop-native/third-party/nodable-val-parsers-LICENSE';
            const notice = await readFile(resolve(root, licensePath), 'utf8');
            notices.push(notice);
            inputs.set(licensePath, createHash('sha256').update(notice).digest('hex'));
          }
          if (notices.length === 0) throw new Error('Missing license notice for ' + pkg.name);
          packages.set(pkg.name, {
            name: pkg.name,
            version: pkg.version,
            license: pkg.license,
            notices,
          });
        }
        break;
      }
    }
    directory = dirname(directory);
  }
}
const dependencies = [...packages.values()].sort((a, b) => a.name.localeCompare(b.name));
const notices = dependencies
  .map((p) => `${p.name}@${p.version} (${p.license})\n${p.notices.join('\n')}`)
  .join('\n\n----------------------------------------\n\n')
  .replace(/\r\n/g, '\n');
const manifest =
  JSON.stringify(
    {
      generator: 'Bun ' + Bun.version,
      inputs: Object.fromEntries([...inputs].sort()),
      dependencies: dependencies.map(({ notices, ...p }) => p),
    },
    null,
    2,
  ) + '\n';
for (const [name, data] of [
  ['script-discovery.js', output],
  ['script-discovery-manifest.json', manifest],
  ['script-discovery-NOTICES.txt', notices],
]) {
  const path = resolve(import.meta.dir, '../internal/runtime/assets', name!);
  if (process.argv.includes('--check')) {
    if ((await readFile(path, 'utf8')) !== data)
      throw new Error('Stale discovery asset: ' + relative(root, path));
  } else await writeFile(path, data!);
}
console.log(
  process.argv.includes('--check')
    ? 'Discovery assets are current.'
    : 'Generated discovery rules, manifest and dependency notices.',
);
