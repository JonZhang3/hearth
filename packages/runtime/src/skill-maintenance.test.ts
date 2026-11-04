import { type SkillCliRunner } from './skill-maintenance';
import { afterEach, describe, expect, test } from 'bun:test';
import {
  cpSync,
  mkdtempSync,
  mkdirSync,
  readFileSync,
  realpathSync,
  rmSync,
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
