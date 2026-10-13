const { createRequire } = require('node:module');
const { dirname, join, sep } = require('node:path');
const { cpSync, mkdirSync, readFileSync, realpathSync, rmSync } = require('node:fs');

// Keep the published CLI, ESM chunks, dependencies, and license files together.
const root = join(__dirname, '..', '.skills-cli');
rmSync(root, { recursive: true, force: true });
mkdirSync(join(root, 'node_modules'), { recursive: true });
const copied = new Set();
function copyPackage(name, from) {
  if (copied.has(name)) return;
  const manifest = realpathSync(from.resolve(`${name}/package.json`));
  const directory = dirname(manifest);
  const metadata = JSON.parse(readFileSync(manifest, 'utf8'));
  copied.add(name);
  cpSync(directory, join(root, 'node_modules', name), {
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
    copyPackage(dependency, createRequire(manifest));
}
copyPackage('skills', createRequire(join(__dirname, '..', 'package.json')));
