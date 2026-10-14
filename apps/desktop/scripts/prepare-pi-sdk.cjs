const { createRequire } = require('node:module');
const { dirname, join, sep } = require('node:path');
const { cpSync, existsSync, mkdirSync, readFileSync, realpathSync, rmSync } = require('node:fs');

// Keep the official SDK's workers, WASM, templates and dependency resolution intact.
const root = join(__dirname, '..', '.pi-sdk');
const modules = join(root, 'node_modules');
rmSync(root, { recursive: true, force: true });
mkdirSync(modules, { recursive: true });
function manifestFor(name, from) {
  // Import-only packages may deliberately hide both their manifest and require entry.
  for (const path of from.resolve.paths(name) ?? []) {
    const manifest = join(path, name, 'package.json');
    if (existsSync(manifest)) return realpathSync(manifest);
  }
  throw new Error(`Missing package manifest: ${name}`);
}
function copyPackage(name, from, parent = root) {
  const manifest = manifestFor(name, from);
  const metadata = JSON.parse(readFileSync(manifest, 'utf8'));
  let destination = join(modules, name);
  if (existsSync(join(destination, 'package.json'))) {
    if (
      JSON.parse(readFileSync(join(destination, 'package.json'), 'utf8')).version ===
      metadata.version
    )
      return;
    destination = join(parent, 'node_modules', name);
    if (existsSync(join(destination, 'package.json'))) return;
  }
  const directory = dirname(manifest);
  cpSync(directory, destination, {
    recursive: true,
    dereference: true,
    filter: (path) =>
      path === directory ||
      !path
        .slice(directory.length + 1)
        .split(sep)
        .includes('node_modules'),
  });
  for (const dependency of Object.keys(metadata.dependencies ?? {}))
    copyPackage(dependency, createRequire(manifest), destination);
  for (const dependency of Object.keys(metadata.optionalDependencies ?? {})) {
    try {
      manifestFor(dependency, createRequire(manifest));
    } catch {
      continue;
    }
    copyPackage(dependency, createRequire(manifest), destination);
  }
}
const runtime = createRequire(
  join(__dirname, '..', '..', '..', 'packages', 'runtime', 'package.json'),
);
copyPackage('@earendil-works/pi-coding-agent', runtime);
copyPackage('@earendil-works/pi-ai', runtime);
