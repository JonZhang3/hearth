import { readFile } from 'node:fs/promises';
import type { GitRemoteSummary } from '@hearth/contracts';

type RunGit = (args: string[]) => Promise<string>;
type Snapshot = { refs: Map<string, string>; head?: string; shallow: boolean };

/** Statistics are optional: failures must never turn a successful Git write into a failure. */
export class GitRemoteStatistics {
  private readonly git: RunGit;
  constructor(git: RunGit) {
    this.git = git;
  }

  async snapshot(): Promise<Snapshot | undefined> {
    try {
      const lines = (await this.git(['for-each-ref', '--format=%(refname) %(objectname)']))
        .trim()
        .split('\n')
        .filter(Boolean);
      if (lines.length > 512) return undefined;
      return {
        refs: new Map(
          lines.map((line) => {
            const [name, sha] = line.split(' ');
            return [name!, sha!];
          }),
        ),
        head: (await this.git(['rev-parse', 'HEAD'])).trim(),
        shallow: (await this.git(['rev-parse', '--is-shallow-repository'])).trim() !== 'false',
      };
    } catch {
      return undefined;
    }
  }

  private async count(tips: string[], excludes: string[]): Promise<number | undefined> {
    if (!tips.length) return 0;
    try {
      const value = (
        await this.git([
          'rev-list',
          '--count',
          ...new Set(tips),
          ...[...new Set(excludes)].map((sha) => `^${sha}`),
          '--',
        ])
      ).trim();
      return /^\d+$/.test(value) ? Number(value) : undefined;
    } catch {
      return undefined;
    }
  }

  async pull(before: Snapshot | undefined): Promise<Pick<GitRemoteSummary, 'pulled' | 'changed'>> {
    if (!before) return {};
    try {
      const head = (await this.git(['rev-parse', 'HEAD'])).trim();
      const changed = head !== before.head;
      if (before.shallow || !before.head) return { changed };
      const path = (
        await this.git(['rev-parse', '--path-format=absolute', '--git-path', 'FETCH_HEAD'])
      ).trim();
      const targets = (await readFile(path, 'utf8'))
        .split('\n')
        .filter((line) => line.split('\t')[1] === '')
        .map((line) => line.split('\t')[0]!)
        .filter((sha) => /^[a-f0-9]{40,64}$/.test(sha));
      if (!targets.length || targets.length > 512) return { changed };
      return { changed, pulled: await this.count(targets, [before.head]) };
    } catch {
      return {};
    }
  }

  async fetch(before: Snapshot | undefined, remotes: string[]): Promise<Partial<GitRemoteSummary>> {
    const after = await this.snapshot();
    if (!before || !after) return {};
    const relevant = (name: string) =>
      name.startsWith('refs/tags/') ||
      remotes.some(
        (remote) => name.startsWith(`refs/remotes/${remote}/`) && !name.endsWith('/HEAD'),
      );
    let updatedBranches = 0,
      addedBranches = 0,
      removedBranches = 0,
      forcedBranches: number | undefined = 0,
      changedTags = 0;
    const tips: string[] = [];
    const deadline = Date.now() + 4000;
    for (const name of new Set([...before.refs.keys(), ...after.refs.keys()])) {
      if (!relevant(name)) continue;
      const old = before.refs.get(name),
        next = after.refs.get(name);
      if (old === next) continue;
      if (next) tips.push(next);
      if (name.startsWith('refs/tags/')) {
        changedTags++;
        continue;
      }
      if (!old) addedBranches++;
      else if (!next) removedBranches++;
      else {
        updatedBranches++;
        if (Date.now() > deadline || before.shallow) {
          forcedBranches = undefined;
          continue;
        }
        const lost = await this.count([old], [next]);
        if (lost === undefined) forcedBranches = undefined;
        else if (lost > 0 && forcedBranches !== undefined) forcedBranches++;
      }
    }
    return {
      updatedBranches,
      addedBranches,
      removedBranches,
      forcedBranches,
      changedTags,
      newCommits:
        before.shallow || after.shallow
          ? undefined
          : await this.count(tips, [
              ...before.refs.values(),
              ...(before.head ? [before.head] : []),
            ]),
    };
  }

  /** Porcelain reports the range accepted by the remote, avoiding stale upstream counts. */
  async pushed(output: string): Promise<number | undefined> {
    const rows = output.split('\n').filter((line) => /^[ =*+!-]\t/.test(line));
    if (!rows.length || rows.some((line) => line.startsWith('!'))) return undefined;
    if (rows.every((line) => line.startsWith('='))) return 0;
    const tips: string[] = [],
      excludes: string[] = [];
    for (const row of rows) {
      if (row.startsWith('=')) continue;
      const range = row.split('\t')[2]?.match(/^([a-f0-9]+)\.\.([a-f0-9]+)(?:\s|$)/);
      if (!range) return undefined;
      excludes.push(range[1]!);
      tips.push(range[2]!);
    }
    if (
      (await this.git(['rev-parse', '--is-shallow-repository']).catch(() => 'true')).trim() !==
      'false'
    )
      return undefined;
    return this.count(tips, excludes);
  }
}
