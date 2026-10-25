const { execFileSync } = require('node:child_process');
const { resolve } = require('node:path');
const { readFileSync } = require('node:fs');
const { prepareReleaseArtifacts } = require('./release-artifacts.cjs');
const root = resolve(__dirname, '..');
const version = JSON.parse(readFileSync(resolve(root, 'package.json'), 'utf8')).version;
const tag = `v${version}`;
const repo = 'JonZhang3/hearth';
const args = process.argv.slice(2);
const directory = resolve(
  args.find((arg) => !arg.startsWith('--')) || resolve(root, 'out/release'),
);
const publish = args.includes('--publish');
const gh = (...arguments_) =>
  execFileSync('gh', arguments_, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'inherit'] }).trim();
const files = prepareReleaseArtifacts(directory, version);
const visibility = JSON.parse(gh('repo', 'view', repo, '--json', 'visibility')).visibility;
if (publish && visibility !== 'PUBLIC')
  throw new Error('The release repository must be public before publishing updates.');
let release;
try {
  release = JSON.parse(gh('release', 'view', tag, '--repo', repo, '--json', 'isDraft'));
} catch {
  const revision = execFileSync('git', ['rev-parse', 'HEAD'], {
    cwd: root,
    encoding: 'utf8',
  }).trim();
  gh(
    'release',
    'create',
    tag,
    '--repo',
    repo,
    '--target',
    revision,
    '--draft',
    '--title',
    `Hearth ${version}`,
    '--generate-notes',
  );
  release = { isDraft: true };
}
if (!release.isDraft)
  throw new Error(`Release ${tag} is already public; never replace published update bytes.`);
gh('release', 'upload', tag, ...files, '--repo', repo, '--clobber');
const uploaded = JSON.parse(gh('release', 'view', tag, '--repo', repo, '--json', 'assets')).assets;
for (const file of files) {
  const { basename } = require('node:path');
  const { statSync } = require('node:fs');
  if (
    !uploaded.some((asset) => asset.name === basename(file) && asset.size === statSync(file).size)
  )
    throw new Error(`Uploaded artifact missing or incomplete: ${file}`);
}
if (publish) gh('release', 'edit', tag, '--repo', repo, '--draft=false', '--latest');
console.log(`${publish ? 'Published' : 'Prepared draft'} ${repo}@${tag}`);
