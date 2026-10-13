import { afterEach, describe, expect, test } from 'bun:test';
import {
  cpSync,
  mkdtempSync,
  mkdirSync,
  readFileSync,
  realpathSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { DiscoveredProviderSkillSchema } from '@hearth/contracts';
import {
  SkillMaintenance,
  githubUpdateSource,
  readSkillLock,
  redactCliDiagnostic,
  type SkillCliRunner,
} from './skill-maintenance';

function withInstalledSkills(
  runner: SkillCliRunner,
  entries: Array<{ name: string; path: string; agents?: string[] }>,
): SkillCliRunner {
  return async (args) =>
    args[0] === 'list'
      ? {
          code: 0,
          stdout: JSON.stringify(
            entries.map((entry) => ({ scope: 'global', agents: ['Codex'], ...entry })),
          ),
          stderr: '',
        }
      : runner(args);
}

const homes: string[] = [];
const oldHash = 'a'.repeat(40);
const newHash = 'b'.repeat(40);
function fixture(
  options: { hash?: string; path?: string; ref?: string; fetcher?: typeof fetch } = {},
) {
  const home = mkdtempSync(join(tmpdir(), 'hearth-skill-maintenance-'));
  homes.push(home);
  const skillDirectory = join(home, '.agents', 'skills', 'review');
  mkdirSync(skillDirectory, { recursive: true });
  const path = join(skillDirectory, 'SKILL.md');
  writeFileSync(path, '---\nname: display-name\ndescription: Test\n---\n');
  const entry = {
    source: 'owner/repository',
    sourceType: 'github',
    sourceUrl: 'https://github.com/owner/repository',
    skillPath: options.path ?? 'skills/review/SKILL.md',
    skillFolderHash: options.hash ?? oldHash,
    installedAt: '2026-01-01T00:00:00.000Z',
    updatedAt: '2026-01-01T00:00:00.000Z',
    ...(options.ref ? { ref: options.ref } : {}),
  };
  const lockPath = join(home, '.agents', '.skill-lock.json');
  const writeLock = (next = entry) =>
    writeFileSync(lockPath, JSON.stringify({ version: 3, skills: { review: next } }));
  writeLock();
  let calls = 0;
  let clock = 1_800_000_000_000;
  const tree = {
    sha: newHash,
    tree: [
      { type: 'tree', path: 'skills/review', sha: newHash },
      { type: 'blob', path: 'skills/review/SKILL.md', sha: newHash },
    ],
  };
  const fetcher = (async (...args: Parameters<typeof fetch>) => {
    calls++;
    return options.fetcher ? options.fetcher(...args) : Response.json(tree);
  }) as unknown as typeof fetch;
  const manager = new SkillMaintenance(
    async () => realpathSync(path),
    () => {},
    home,
    fetcher,
    () => clock,
    '',
  );
  const inventory = () => ({
    failures: [],
    skills: [
      DiscoveredProviderSkillSchema.parse({
        id: 'test',
        name: 'display-name',
        description: '',
        scope: 'personal',
        enabled: false,
        manageable: true,
        revealable: true,
        execution: { kind: 'file', invocation: 'display-name' },
        providers: [{ instanceId: 'codex', kind: 'codex', displayName: 'Codex', enabled: false }],
      }),
    ],
  });
  return {
    home,
    path,
    entry,
    lockPath,
    writeLock,
    manager,
    inventory,
    setRunner: (runner: SkillCliRunner, agents = ['Codex']) =>
      manager.setRunner(
        withInstalledSkills(runner, [{ name: 'review', path: skillDirectory, agents }]),
      ),
    tree,
    calls: () => calls,
    advance: () => {
      clock += 16 * 60_000;
    },
  };
}
afterEach(() => {
  for (const home of homes.splice(0)) rmSync(home, { recursive: true, force: true });
});

describe('Skill provenance and read-only update checks', () => {
  test('built-in Skills have no update status and never request an update check', async () => {
    const f = fixture();
    const inventory = await f.manager.decorate(f.inventory());
    const skill = inventory.skills[0]!;
    skill.scope = 'builtin';
    // Even a stale binding must not make a built-in Skill eligible for a forced check.
    await f.manager.check(inventory.skills, true);
    expect(f.calls()).toBe(0);
    await f.manager.decorate(inventory);
    expect(skill.update).toBeUndefined();
    await f.manager.check(inventory.skills, false);
    await f.manager.check(inventory.skills, true);
    expect(f.calls()).toBe(0);
    expect(() => f.manager.update(skill)).toThrow('cannot be updated automatically');
  });

  test('uses the install directory instead of frontmatter name and does not write files', async () => {
    const f = fixture();
    const before = readFileSync(f.lockPath, 'utf8');
    const markdown = readFileSync(f.path, 'utf8');
    const inventory = await f.manager.decorate(f.inventory());
    expect(inventory.skills[0]!.source).toMatchObject({ repository: 'owner/repository' });
    await f.manager.check(inventory.skills, false);
    expect((await f.manager.decorate(f.inventory())).skills[0]!.update?.status).toBe('available');
    expect(readFileSync(f.lockPath, 'utf8')).toBe(before);
    expect(readFileSync(f.path, 'utf8')).toBe(markdown);
  });
  test('checks the whole directory, caches results, and force/expiry bypass cache', async () => {
    const f = fixture();
    f.tree.tree[0]!.sha = oldHash;
    const list = async () => (await f.manager.decorate(f.inventory())).skills;
    await f.manager.check(await list(), false);
    expect((await list())[0]!.update?.status).toBe('current');
    f.tree.tree[0]!.sha = newHash;
    await f.manager.check(await list(), false);
    expect(f.calls()).toBe(1);
    await f.manager.check(await list(), true);
    expect(f.calls()).toBe(2);
    expect((await list())[0]!.update?.status).toBe('available');
    f.advance();
    await f.manager.check(await list(), false);
    expect(f.calls()).toBe(3);
  });
  test('rechecks an installation invalidated while another check was in flight', async () => {
    let release!: () => void;
    const wait = new Promise<void>((resolve) => {
      release = resolve;
    });
    let requests = 0;
    const f = fixture({
      fetcher: (async () => {
        if (++requests === 1) await wait;
        return Response.json({
          sha: newHash,
          tree: [
            { type: 'tree', path: 'skills/review', sha: newHash },
            { type: 'blob', path: 'skills/review/SKILL.md', sha: oldHash },
          ],
        });
      }) as unknown as typeof fetch,
    });
    const initial = await f.manager.decorate(f.inventory());
    const first = f.manager.check(initial.skills, true);
    f.writeLock({ ...f.entry, skillFolderHash: newHash });
    const refreshed = await f.manager.decorate(f.inventory());
    const second = f.manager.check(refreshed.skills, true);
    release();
    await Promise.all([first, second]);
    expect(requests).toBe(2);
    expect((await f.manager.decorate(f.inventory())).skills[0]!.update?.status).toBe('current');
  });
  test('respects refs, root-level hashes, and source record invalidation', async () => {
    let url = '';
    const f = fixture({
      path: 'SKILL.md',
      ref: 'release/v1',
      fetcher: (async (input: RequestInfo | URL) => {
        url = String(input);
        return Response.json({
          sha: newHash,
          tree: [{ type: 'blob', path: 'SKILL.md', sha: oldHash }],
        });
      }) as unknown as typeof fetch,
    });
    await f.manager.check((await f.manager.decorate(f.inventory())).skills, false);
    expect(url).toContain('release%2Fv1');
    expect((await f.manager.decorate(f.inventory())).skills[0]!.update?.status).toBe('available');
    f.writeLock({ ...f.entry, skillFolderHash: newHash });
    expect((await f.manager.decorate(f.inventory())).skills[0]!.update?.status).toBe('idle');
    expect(githubUpdateSource(f.entry)).toBe('owner/repository#release/v1');
  });
  test.each([403, 404, 429, 500])('HTTP %s never means current', async (status) => {
    const f = fixture({
      fetcher: (async () => new Response('', { status })) as unknown as typeof fetch,
    });
    await f.manager.check((await f.manager.decorate(f.inventory())).skills, false);
    expect((await f.manager.decorate(f.inventory())).skills[0]!.update?.status).toBe('error');
  });
  test('truncated trees and missing remote paths are explicit errors', async () => {
    const f = fixture({
      fetcher: (async () =>
        Response.json({ sha: newHash, truncated: true, tree: [] })) as unknown as typeof fetch,
    });
    await f.manager.check((await f.manager.decorate(f.inventory())).skills, false);
    expect((await f.manager.decorate(f.inventory())).skills[0]!.update?.reason).toBe(
      'incompleteResponse',
    );
    const missing = fixture();
    missing.tree.tree.length = 0;
    await missing.manager.check(
      (await missing.manager.decorate(missing.inventory())).skills,
      false,
    );
    expect((await missing.manager.decorate(missing.inventory())).skills[0]!.update?.reason).toBe(
      'remotePathMissing',
    );
  });
  test('unknown files and independent copies do not get automatic updates', async () => {
    const f = fixture();
    mkdirSync(join(f.home, '.claude', 'skills', 'review'), { recursive: true });
    writeFileSync(join(f.home, '.claude', 'skills', 'review', 'SKILL.md'), 'Local edits');
    const inventory = await f.manager.decorate(f.inventory());
    expect(inventory.skills[0]!.update?.reason).toBe('independentCopy');
    await f.manager.check(inventory.skills, true);
    expect(f.calls()).toBe(0);
    f.writeLock({ ...f.entry, sourceType: 'local', source: '/private/source/path' });
    expect(JSON.stringify(await f.manager.decorate(f.inventory()))).not.toContain(
      '/private/source/path',
    );
    writeFileSync(f.lockPath, '{broken');
    expect((await f.manager.decorate(f.inventory())).skills[0]!.update?.reason).toBe(
      'unknownSource',
    );
  });
  test('supports XDG provenance and refuses unsafe source paths', () => {
    const f = fixture();
    const state = join(f.home, 'state');
    mkdirSync(join(state, 'skills'), { recursive: true });
    writeFileSync(join(state, 'skills', '.skill-lock.json'), readFileSync(f.lockPath));
    expect(readSkillLock(f.home, state).review?.source).toBe('owner/repository');
    expect(() => githubUpdateSource({ ...f.entry, skillPath: '../SKILL.md' })).toThrow();
  });
});

describe('Official CLI update delegation', () => {
  test.each([
    ['--all', 'all'],
    ['--copy', 'copy'],
    ['-g', 'g'],
    ['*', 'unnamed-skill'],
    ['review\nname', 'review-name'],
  ])(
    'rejects unsafe official selector %s before checking or running the CLI',
    async (lockName, directoryName) => {
      const f = fixture();
      const directory = join(f.home, '.agents', 'skills', directoryName);
      mkdirSync(directory, { recursive: true });
      const path = join(directory, 'SKILL.md');
      writeFileSync(path, 'Skill fixture');
      writeFileSync(f.lockPath, JSON.stringify({ version: 3, skills: { [lockName]: f.entry } }));
      let requests = 0;
      let runs = 0;
      const manager = new SkillMaintenance(
        async () => realpathSync(path),
        () => {},
        f.home,
        (async () => {
          requests++;
          return Response.json(f.tree);
        }) as unknown as typeof fetch,
        Date.now,
        '',
      );
      manager.setRunner(async () => {
        runs++;
        return { code: 0, stdout: '[]', stderr: '' };
      });
      const inventory = await manager.decorate(f.inventory());
      const skill = inventory.skills[0]!;
      expect(skill.update).toMatchObject({ status: 'unsupported', reason: 'unsupportedName' });
      await manager.check(inventory.skills, true);
      expect(requests).toBe(0);
      // The mutation boundary must reject it even if a caller presents stale available status.
      skill.update = { status: 'available' };
      expect(() => manager.update(skill)).toThrow('cannot be updated automatically');
      expect(runs).toBe(0);
    },
  );

  test('matches original lock names to sanitized directories and uses the original CLI selector', async () => {
    const f = fixture();
    const directory = join(f.home, '.agents', 'skills', 'code-review');
    mkdirSync(directory, { recursive: true });
    const path = join(directory, 'SKILL.md');
    writeFileSync(path, '---\nname: Code Review\ndescription: Test\n---\n');
    const save = (hash = oldHash) =>
      writeFileSync(
        f.lockPath,
        JSON.stringify({
          version: 3,
          skills: { 'Code Review': { ...f.entry, skillFolderHash: hash } },
        }),
      );
    save();
    const manager = new SkillMaintenance(
      async () => realpathSync(path),
      () => {},
      f.home,
      (async () => Response.json(f.tree)) as unknown as typeof fetch,
      Date.now,
      '',
    );
    await manager.check((await manager.decorate(f.inventory())).skills, true);
    const skill = (await manager.decorate(f.inventory())).skills[0]!;
    expect(skill.source?.repository).toBe(f.entry.source);
    expect(skill.update?.status).toBe('available');
    let argv: string[] = [];
    manager.setRunner(
      withInstalledSkills(
        async (args) => {
          argv = args;
          save(newHash);
          return {
            code: 0,
            stdout: JSON.stringify([{ name: 'Code Review', status: 'installed', scope: 'global' }]),
            stderr: '',
          };
        },
        [{ name: 'Code Review', path: directory }],
      ),
    );
    await manager.update(skill);
    expect(argv[argv.indexOf('--skill') + 1]).toBe('Code Review');
    expect((await manager.decorate(f.inventory())).skills[0]!.update?.status).toBe('idle');
    save();
    const lock = JSON.parse(readFileSync(f.lockPath, 'utf8'));
    lock.skills['code-review'] = f.entry;
    writeFileSync(f.lockPath, JSON.stringify(lock));
    expect((await manager.decorate(f.inventory())).skills[0]!.update?.reason).toBe('unknownSource');
  });

  test('uses the official read-only inventory to block unmaintained agent copies before installation', async () => {
    const f = fixture();
    const copy = join(f.home, '.aider-desk', 'skills', 'review');
    cpSync(dirname(f.path), copy, { recursive: true });
    await f.manager.check((await f.manager.decorate(f.inventory())).skills, true);
    let installs = 0;
    f.setRunner(async () => {
      installs++;
      return { code: 0, stdout: '[]', stderr: '' };
    }, ['Codex', 'AiderDesk']);
    const before = readFileSync(f.lockPath, 'utf8');
    await expect(
      f.manager.update((await f.manager.decorate(f.inventory())).skills[0]!),
    ).rejects.toThrow();
    expect(installs).toBe(0);
    expect(readFileSync(f.lockPath, 'utf8')).toBe(before);
    expect((await f.manager.decorate(f.inventory())).skills[0]!.update?.reason).toBe(
      'independentCopy',
    );
  });

  test('also blocks separately listed copies whose frontmatter was edited', async () => {
    const f = fixture();
    const copy = join(f.home, '.aider-desk', 'skills', 'review');
    cpSync(dirname(f.path), copy, { recursive: true });
    writeFileSync(join(copy, 'SKILL.md'), '---\nname: edited-name\ndescription: Test\n---\n');
    await f.manager.check((await f.manager.decorate(f.inventory())).skills, true);
    let installs = 0;
    f.manager.setRunner(
      withInstalledSkills(async () => {
        installs++;
        return { code: 0, stdout: '[]', stderr: '' };
      }, [
        { name: 'review', path: dirname(f.path) },
        { name: 'edited-name', path: copy, agents: ['AiderDesk'] },
      ]),
    );
    await expect(
      f.manager.update((await f.manager.decorate(f.inventory())).skills[0]!),
    ).rejects.toThrow();
    expect(installs).toBe(0);
  });

  test('revalidates provenance after the official list preflight', async () => {
    const f = fixture();
    await f.manager.check((await f.manager.decorate(f.inventory())).skills, true);
    let installs = 0;
    f.manager.setRunner(async (args) => {
      if (args[0] !== 'list') {
        installs++;
        return { code: 0, stdout: '[]', stderr: '' };
      }
      f.writeLock({ ...f.entry, source: 'different/repository' });
      return {
        code: 0,
        stdout: JSON.stringify([
          { name: 'review', path: dirname(f.path), scope: 'global', agents: ['Codex'] },
        ]),
        stderr: '',
      };
    });
    await expect(
      f.manager.update((await f.manager.decorate(f.inventory())).skills[0]!),
    ).rejects.toThrow();
    expect(installs).toBe(0);
  });

  test('checks a shared repository once and serializes updates to its global lock', async () => {
    const f = fixture();
    const secondPath = join(f.home, '.agents', 'skills', 'second', 'SKILL.md');
    mkdirSync(join(f.home, '.agents', 'skills', 'second'), { recursive: true });
    writeFileSync(secondPath, 'Second Skill');
    const entries = {
      review: f.entry,
      second: { ...f.entry, skillPath: 'skills/second/SKILL.md' },
    };
    const save = () => writeFileSync(f.lockPath, JSON.stringify({ version: 3, skills: entries }));
    save();
    f.tree.tree.push(
      { type: 'tree', path: 'skills/second', sha: newHash },
      { type: 'blob', path: 'skills/second/SKILL.md', sha: newHash },
    );
    let requests = 0;
    const manager = new SkillMaintenance(
      async (id) => realpathSync(id === 'test' ? f.path : secondPath),
      () => {},
      f.home,
      (async () => {
        requests++;
        return Response.json(f.tree);
      }) as unknown as typeof fetch,
      Date.now,
      '',
    );
    const inventory = f.inventory();
    inventory.skills.push({ ...inventory.skills[0]!, id: 'second' });
    await manager.check((await manager.decorate(inventory)).skills, false);
    expect(requests).toBe(1);
    let running = 0;
    let maximum = 0;
    manager.setRunner(
      withInstalledSkills(
        async (args) => {
          maximum = Math.max(maximum, ++running);
          await new Promise((resolve) => setTimeout(resolve, 10));
          const name = args[args.indexOf('--skill') + 1] as keyof typeof entries;
          entries[name].skillFolderHash = newHash;
          save();
          running--;
          return {
            code: 0,
            stdout: JSON.stringify([{ name, status: 'installed', scope: 'global' }]),
            stderr: '',
          };
        },
        [
          { name: 'review', path: dirname(f.path) },
          { name: 'second', path: dirname(secondPath) },
        ],
      ),
    );
    const skills = (await manager.decorate(inventory)).skills;
    await Promise.all(skills.map((skill) => manager.update(skill)));
    expect(maximum).toBe(1);
  });
  test('preserves matching copy installations with the official --copy flag', async () => {
    const f = fixture();
    cpSync(
      join(f.home, '.agents', 'skills', 'review'),
      join(f.home, '.claude', 'skills', 'review'),
      { recursive: true },
    );
    await f.manager.check((await f.manager.decorate(f.inventory())).skills, false);
    let argv: string[] = [];
    f.setRunner(async (args) => {
      argv = args;
      f.writeLock({ ...f.entry, skillFolderHash: newHash });
      return {
        code: 0,
        stdout: '[{"name":"review","status":"installed","scope":"global"}]',
        stderr: '',
      };
    });
    await f.manager.update((await f.manager.decorate(f.inventory())).skills[0]!);
    expect(argv).toContain('--copy');
    expect(argv).toContain('claude-code');
  });
  test('uses the configured OpenCode destination and rejects legacy independent copies', async () => {
    const f = fixture();
    const config = join(f.home, 'custom-config');
    cpSync(
      join(f.home, '.agents', 'skills', 'review'),
      join(config, 'opencode', 'skills', 'review'),
      { recursive: true },
    );
    const manager = new SkillMaintenance(
      async () => realpathSync(f.path),
      () => {},
      f.home,
      (async () => Response.json(f.tree)) as unknown as typeof fetch,
      Date.now,
      '',
      config,
    );
    await manager.check((await manager.decorate(f.inventory())).skills, false);
    let argv: string[] = [];
    manager.setRunner(
      withInstalledSkills(
        async (args) => {
          argv = args;
          f.writeLock({ ...f.entry, skillFolderHash: newHash });
          return {
            code: 0,
            stdout: '[{"name":"review","status":"installed","scope":"global"}]',
            stderr: '',
          };
        },
        [{ name: 'review', path: dirname(f.path), agents: ['Codex', 'OpenCode'] }],
      ),
    );
    await manager.update((await manager.decorate(f.inventory())).skills[0]!);
    expect(argv).toContain('opencode');
    expect(argv).toContain('--copy');
    cpSync(
      join(f.home, '.agents', 'skills', 'review'),
      join(f.home, '.codex', 'skills', 'review'),
      { recursive: true },
    );
    expect((await manager.decorate(f.inventory())).skills[0]!.update?.reason).toBe(
      'independentCopy',
    );
  });
  test('uses install name, source path, existing links, and preserves enablement', async () => {
    const f = fixture();
    mkdirSync(join(f.home, '.claude', 'skills'), { recursive: true });
    symlinkSync(
      join(f.home, '.agents', 'skills', 'review'),
      join(f.home, '.claude', 'skills', 'review'),
    );
    await f.manager.check((await f.manager.decorate(f.inventory())).skills, false);
    let argv: string[] = [];
    f.setRunner(async (args) => {
      argv = args;
      f.writeLock({ ...f.entry, skillFolderHash: newHash, updatedAt: '2026-10-13T00:00:00.000Z' });
      return {
        code: 0,
        stdout: JSON.stringify([{ name: 'review', status: 'installed', scope: 'global' }]),
        stderr: '',
      };
    });
    const skill = (await f.manager.decorate(f.inventory())).skills[0]!;
    await f.manager.update(skill);
    expect(argv).toEqual([
      'add',
      'owner/repository/skills/review',
      '--skill',
      'review',
      '-g',
      '-y',
      '--json',
      '-a',
      'codex',
      'claude-code',
    ]);
    const next = await f.manager.decorate(f.inventory());
    expect(next.skills[0]!.enabled).toBe(false);
    expect(next.skills[0]!.source?.updatedAt).toBe('2026-10-13T00:00:00.000Z');
  });
  test('blocks duplicate updates and keeps state when the caller leaves', async () => {
    const f = fixture();
    await f.manager.check((await f.manager.decorate(f.inventory())).skills, false);
    let complete!: () => void;
    const pending = new Promise<void>((resolve) => {
      complete = resolve;
    });
    f.setRunner(async () => {
      await pending;
      return { code: 1, stdout: '[]', stderr: 'Download failed' };
    });
    const skill = (await f.manager.decorate(f.inventory())).skills[0]!;
    const operation = f.manager.update(skill);
    expect((await f.manager.decorate(f.inventory())).skills[0]!.update?.status).toBe('updating');
    expect(() => f.manager.update(skill)).toThrow('already updating');
    complete();
    await expect(operation).rejects.toThrow('Skill update failed');
    expect((await f.manager.decorate(f.inventory())).skills[0]!.update?.status).toBe('error');
  });
  test('a zero exit with skipped installation is not success', async () => {
    const f = fixture();
    await f.manager.check((await f.manager.decorate(f.inventory())).skills, false);
    f.setRunner(async () => ({
      code: 0,
      stdout: '[{"name":"review","status":"skipped"}]',
      stderr: '',
    }));
    await expect(
      f.manager.update((await f.manager.decorate(f.inventory())).skills[0]!),
    ).rejects.toThrow();
  });
  test('revalidates the source immediately before installation', async () => {
    const f = fixture();
    await f.manager.check((await f.manager.decorate(f.inventory())).skills, false);
    const skill = (await f.manager.decorate(f.inventory())).skills[0]!;
    let calls = 0;
    f.setRunner(async () => {
      calls++;
      return { code: 0, stdout: '[]', stderr: '' };
    });
    f.writeLock({ ...f.entry, source: 'different/repo' });
    await expect(f.manager.update(skill)).rejects.toThrow();
    expect(calls).toBe(0);
  });
  test('redacts URL credentials, queries, and explicit tokens', () => {
    const previous = process.env.GH_TOKEN;
    process.env.GH_TOKEN = 'test-secret';
    try {
      expect(redactCliDiagnostic('test-secret https://user:password@github.com/a/b?token=x')).toBe(
        '[redacted] https://github.com/a/b',
      );
    } finally {
      if (previous === undefined) delete process.env.GH_TOKEN;
      else process.env.GH_TOKEN = previous;
    }
  });
});
