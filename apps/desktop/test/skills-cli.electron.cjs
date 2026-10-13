// Run with Electron after packaging/building. All installations use an isolated HOME.
const { app, utilityProcess } = require('electron');
const { mkdtempSync, mkdirSync, readFileSync, rmSync, writeFileSync } = require('node:fs');
const { tmpdir } = require('node:os');
const { join, resolve } = require('node:path');
const { spawnSync } = require('node:child_process');
const assert = require('node:assert/strict');
const directory = mkdtempSync(join(tmpdir(), 'hearth-skills-cli-'));
app.setPath('userData', join(directory, 'electron'));
const home = join(directory, 'home');
const source = join(directory, 'source');
mkdirSync(source, { recursive: true });
mkdirSync(join(home, '.claude', 'skills'), { recursive: true });
const resources = process.env.HEARTH_SKILLS_TEST_RESOURCES;
const worker = resources
  ? join(resources, 'app.asar', '.vite', 'build', 'skills-cli-worker.js')
  : resolve('apps/desktop/.vite/build/skills-cli-worker.js');
const entry = resources
  ? join(resources, '.skills-cli', 'node_modules', 'skills', 'bin', 'cli.mjs')
  : resolve('apps/desktop/.skills-cli/node_modules/skills/bin/cli.mjs');
const environment = {
  ...process.env,
  HOME: home,
  USERPROFILE: home,
  PATH: '/usr/bin:/bin',
  XDG_STATE_HOME: join(home, 'state'),
  NO_COLOR: '1',
  DISABLE_TELEMETRY: '1',
};
for (const name of ['GITHUB_TOKEN', 'GH_TOKEN', 'NODE_OPTIONS', 'NODE_PATH'])
  delete environment[name];
const hostModule = process.env.HEARTH_SKILLS_TEST_HOST;
const host = hostModule
  ? new (require(resolve(hostModule)).SkillsCliHost)(
      worker,
      resources ? join(resources, '.skills-cli') : resolve('apps/desktop/.skills-cli'),
    )
  : undefined;
const workers = new Set();
const timer = setTimeout(() => finish(1), process.env.HEARTH_SKILLS_TEST_GITHUB ? 180000 : 60000);
async function finish(code) {
  clearTimeout(timer);
  await host?.close();
  for (const worker of workers) worker.kill();
  rmSync(directory, { recursive: true, force: true });
  app.exit(code);
}
function run(args) {
  if (host)
    return host.run(args, environment).then((result) => {
      assert.equal(result.code, 0, result.stderr);
      return JSON.parse(result.stdout);
    });
  return new Promise((resolve, reject) => {
    const child = utilityProcess.fork(worker, [], { stdio: 'pipe', env: environment });
    workers.add(child);
    const chunks = [];
    let stderr = '';
    child.stdout.on('data', (chunk) => chunks.push(chunk));
    child.stderr.on('data', (chunk) => {
      stderr += chunk;
    });
    child.once('exit', (code) => {
      workers.delete(child);
      if (code !== 0) reject(new Error(stderr));
      else {
        try {
          resolve(JSON.parse(Buffer.concat(chunks).toString()));
        } catch (error) {
          reject(error);
        }
      }
    });
    child.once('message', () => child.postMessage({ entry, args }));
  });
}
app
  .whenReady()
  .then(async () => {
    for (const executable of ['node', 'npm', 'npx'])
      assert.equal(
        spawnSync(executable, ['--version'], { env: environment }).error?.code,
        'ENOENT',
      );
    writeFileSync(
      join(source, 'SKILL.md'),
      '---\nname: hearth-cli-test\ndescription: Test\n---\nVersion one\n',
    );
    const args = [
      'add',
      source,
      '--skill',
      'hearth-cli-test',
      '-g',
      '-y',
      '--json',
      '-a',
      'codex',
      'claude-code',
    ];
    const first = await run(args);
    assert(first.some((entry) => entry.name === 'hearth-cli-test' && entry.status === 'installed'));
    writeFileSync(
      join(source, 'SKILL.md'),
      '---\nname: hearth-cli-test\ndescription: Test\n---\nVersion two\n',
    );
    const second = await run(args);
    assert(
      second.some((entry) => entry.name === 'hearth-cli-test' && entry.status === 'installed'),
    );
    for (const root of ['.agents', '.claude'])
      assert.match(
        readFileSync(join(home, root, 'skills', 'hearth-cli-test', 'SKILL.md'), 'utf8'),
        /Version two/,
      );
    writeFileSync(
      join(source, 'SKILL.md'),
      '---\nname: Code Review\ndescription: Test\n---\nReview fixture\n',
    );
    await run([
      'add',
      source,
      '--skill',
      'Code Review',
      '-g',
      '-y',
      '--json',
      '--copy',
      '-a',
      'codex',
      'aider-desk',
    ]);
    const listed = await run(['list', '-g', '--json']);
    const originalName = listed.find((skill) => skill.name === 'Code Review');
    assert(originalName, 'The official inventory lost the original name');
    assert.equal(require('node:path').basename(originalName.path), 'code-review');
    assert(
      originalName.agents.includes('AiderDesk'),
      `The official inventory missed an independent Aider Desk copy: ${JSON.stringify(listed)}`,
    );
    assert.equal(
      readFileSync(join(home, '.aider-desk', 'skills', 'code-review', 'SKILL.md'), 'utf8'),
      readFileSync(join(home, '.agents', 'skills', 'code-review', 'SKILL.md'), 'utf8'),
    );
    const originalLock = JSON.parse(
      readFileSync(join(home, 'state', 'skills', '.skill-lock.json'), 'utf8'),
    );
    assert(originalLock.skills['Code Review'], 'The official lock lost the original name');
    assert(
      !originalLock.skills['code-review'],
      'The official lock key must not be the sanitized directory',
    );
    console.log('SKILLS_CLI_ORIGINAL_NAME_AND_AGENTS: PASS');
    if (process.env.HEARTH_SKILLS_TEST_GITHUB) {
      const github = await run([
        'add',
        'vercel-labs/skills/skills/find-skills',
        '--skill',
        'find-skills',
        '-g',
        '-y',
        '--json',
        '-a',
        'codex',
      ]);
      assert(github.some((entry) => entry.name === 'find-skills' && entry.status === 'installed'));
      const lock = JSON.parse(
        readFileSync(join(home, 'state', 'skills', '.skill-lock.json'), 'utf8'),
      );
      assert.equal(lock.skills['find-skills'].source, 'vercel-labs/skills');
      assert.equal(lock.skills['find-skills'].skillPath, 'skills/find-skills/SKILL.md');
      assert.match(lock.skills['find-skills'].skillFolderHash, /^[0-9a-f]{40}$/i);
      console.log('SKILLS_CLI_GITHUB_PROVENANCE: PASS');
    }
    if (hostModule) {
      const cleanupWorker = join(directory, 'cleanup-worker.cjs');
      const childPidFile = join(directory, 'child.pid');
      writeFileSync(
        cleanupWorker,
        `
        const { spawn } = require('node:child_process');
        const { writeFileSync } = require('node:fs');
        const timer = setInterval(() => {}, 1000);
        process.parentPort.once('message', () => {
          const child = spawn('/bin/sleep', ['30']);
          writeFileSync(${JSON.stringify(childPidFile)}, String(child.pid));
        });
        process.parentPort.postMessage({ type: 'skills.cli.ready' });
      `,
      );
      const cleanupHost = new (require(resolve(hostModule)).SkillsCliHost)(
        cleanupWorker,
        resources ? join(resources, '.skills-cli') : resolve('apps/desktop/.skills-cli'),
      );
      const pending = cleanupHost.run([], environment).catch(() => undefined);
      const deadline = Date.now() + 5000;
      while (!require('node:fs').existsSync(childPidFile)) {
        assert(Date.now() < deadline, 'Cleanup worker did not initialize');
        await new Promise((resolve) => setTimeout(resolve, 30));
      }
      const childPid = Number(readFileSync(childPidFile, 'utf8'));
      await cleanupHost.close();
      await pending;
      const cleanupDeadline = Date.now() + 5000;
      let gone = false;
      while (Date.now() < cleanupDeadline) {
        try {
          process.kill(childPid, 0);
        } catch (error) {
          if (error.code === 'ESRCH') {
            gone = true;
            break;
          }
          throw error;
        }
        await new Promise((resolve) => setTimeout(resolve, 30));
      }
      assert(gone, 'The CLI descendant survived cleanup');
      console.log('SKILLS_CLI_DESCENDANT_CLEANUP: PASS');
    }
    await host?.close();
    console.log('SKILLS_CLI_NO_SYSTEM_NODE: PASS');
    finish(0);
  })
  .catch((error) => {
    console.error(error);
    finish(1);
  });
