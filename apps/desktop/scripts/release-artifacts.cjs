const { createHash } = require('node:crypto');
const { readFileSync, readdirSync, writeFileSync, statSync } = require('node:fs');
const { join, basename } = require('node:path');
const { parse, stringify } = require('yaml');

function filesIn(directory) {
  return readdirSync(directory, { withFileTypes: true }).flatMap((entry) =>
    entry.isDirectory() ? filesIn(join(directory, entry.name)) : [join(directory, entry.name)],
  );
}
function sha512(file) {
  return createHash('sha512').update(readFileSync(file)).digest('base64');
}

/** Merge architecture metadata only after every referenced immutable artifact is present. */
function prepareReleaseArtifacts(directory, version) {
  const files = filesIn(directory);
  const artifacts = new Map();
  for (const file of files.filter((file) =>
    /\.(zip|dmg|exe|AppImage|deb|rpm|blockmap)$/.test(file),
  )) {
    const name = basename(file);
    if (artifacts.has(name)) throw new Error(`Duplicate release artifact: ${name}`);
    artifacts.set(name, file);
  }
  const required = [
    ...['arm64', 'x64'].flatMap((arch) => [
      `Hearth-${version}-${arch}.dmg`,
      `Hearth-${version}-${arch}.zip`,
      `Hearth-${version}-${arch}.zip.blockmap`,
      `Hearth-${version}-${arch}.AppImage`,
      `Hearth-${version}-${arch}.deb`,
      `Hearth-${version}-${arch}.rpm`,
    ]),
    `Hearth-${version}-x64-setup.exe`,
    `Hearth-${version}-x64-setup.exe.blockmap`,
  ];
  for (const name of required)
    if (!artifacts.has(name)) throw new Error(`Missing release artifact: ${name}`);
  const manifests = new Map();
  for (const file of files.filter((file) =>
    /^latest(?:-mac|-linux(?:-arm64)?)?\.yml$/.test(basename(file)),
  )) {
    const manifest = parse(readFileSync(file, 'utf8'));
    if (manifest.version !== version || !Array.isArray(manifest.files) || !manifest.files.length)
      throw new Error(`Invalid update manifest: ${file}`);
    for (const item of manifest.files) {
      if (typeof item.url !== 'string' || basename(item.url) !== item.url)
        throw new Error(`Unexpected update path in ${file}`);
      const artifact = artifacts.get(item.url);
      if (
        !artifact ||
        item.sha512 !== sha512(artifact) ||
        (item.size !== undefined && item.size !== statSync(artifact).size)
      )
        throw new Error(`Update artifact hash or size mismatch: ${item.url}`);
    }
    const key = basename(file);
    const existing = manifests.get(key);
    if (existing) {
      for (const item of manifest.files)
        if (!existing.files.some((other) => other.url === item.url)) existing.files.push(item);
    } else manifests.set(key, manifest);
  }
  for (const name of [
    'latest-mac.yml',
    'latest.yml',
    'latest-linux.yml',
    'latest-linux-arm64.yml',
  ]) {
    if (!manifests.has(name)) throw new Error(`Missing update manifest: ${name}`);
  }
  for (const [name, expected] of [
    ['latest-mac.yml', ['arm64', 'x64'].map((arch) => `Hearth-${version}-${arch}.zip`)],
    ['latest.yml', [`Hearth-${version}-x64-setup.exe`]],
    ['latest-linux.yml', [`Hearth-${version}-x64.AppImage`]],
    ['latest-linux-arm64.yml', [`Hearth-${version}-arm64.AppImage`]],
  ]) {
    for (const artifact of expected) {
      if (!manifests.get(name).files.some((file) => file.url === artifact))
        throw new Error(`Missing architecture in ${name}: ${artifact}`);
    }
  }
  const output = [...artifacts.values()];
  for (const [name, manifest] of manifests) {
    const file = join(directory, name);
    writeFileSync(file, stringify(manifest));
    output.push(file);
  }
  return output;
}
module.exports = { prepareReleaseArtifacts };
