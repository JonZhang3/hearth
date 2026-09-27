import {
  existsSync,
  lstatSync,
  readFileSync,
  readdirSync,
  realpathSync,
  statSync,
  type Dirent,
} from 'node:fs';
import { basename, join, resolve } from 'node:path';
import type { ProviderSkillScope } from '@hearth/contracts';
import type { ProviderDiscoveredSkill } from './provider-adapter.ts';

export interface ProviderSkillRoot {
  path: string;
  scope: ProviderSkillScope;
  sourceName?: string;
}

const MAX_SKILL_DEPTH = 10;
const MAX_SKILL_FILE_BYTES = 256 * 1024;

function frontmatterValue(markdown: string, key: string): string | undefined {
  const match = markdown.match(/^---\s*\r?\n([\s\S]*?)\r?\n---(?:\r?\n|$)/);
  if (!match) return undefined;
  const line = match[1]!
    .split(/\r?\n/)
    .find((candidate) => candidate.trimStart().startsWith(`${key}:`));
  if (!line) return undefined;
  const value = line.slice(line.indexOf(':') + 1).trim();
  if (!value) return undefined;
  return value.replace(/^(['"])(.*)\1$/, '$2').trim();
}

function scanRoot(root: ProviderSkillRoot): ProviderDiscoveredSkill[] {
  if (!existsSync(root.path)) return [];
  const skills: ProviderDiscoveredSkill[] = [];
  const visited = new Set<string>();
  const visit = (directory: string, depth: number): void => {
    if (depth > MAX_SKILL_DEPTH) return;
    let canonical: string;
    try {
      canonical = realpathSync(directory);
      if (visited.has(canonical) || !statSync(canonical).isDirectory()) return;
      visited.add(canonical);
    } catch {
      return;
    }
    const skillFile = join(canonical, 'SKILL.md');
    if (existsSync(skillFile)) {
      try {
        if (statSync(skillFile).size > MAX_SKILL_FILE_BYTES) return;
        const markdown = readFileSync(skillFile, 'utf8');
        skills.push({
          name: frontmatterValue(markdown, 'name') ?? basename(canonical),
          description: frontmatterValue(markdown, 'description') ?? '',
          scope: root.scope,
          path: skillFile,
          ...(root.sourceName ? { sourceName: root.sourceName } : {}),
          enabled: true,
        });
      } catch {
        // Provider-native discovery owns diagnostics; unreadable supplemental entries are skipped.
      }
      return;
    }
    let entries: Dirent<string>[];
    try {
      entries = readdirSync(canonical, { withFileTypes: true });
    } catch {
      return;
    }
    for (const entry of entries) {
      if (entry.name.startsWith('.') && depth > 0) continue;
      const child = join(canonical, entry.name);
      if (entry.isDirectory()) visit(child, depth + 1);
      else if (entry.isSymbolicLink()) {
        try {
          if (lstatSync(child).isSymbolicLink() && statSync(child).isDirectory())
            visit(child, depth + 1);
        } catch {
          // Ignore broken or inaccessible links.
        }
      }
    }
  };
  visit(resolve(root.path), 0);
  return skills;
}

/** Scans only explicitly trusted Provider roots and never walks a workspace. */
export function scanProviderSkillRoots(
  roots: readonly ProviderSkillRoot[],
): ProviderDiscoveredSkill[] {
  return roots.flatMap(scanRoot);
}

/** Applies native availability and descriptions to filesystem provenance. */
export function reconcileNativeSkills(
  nativeSkills: readonly { name: string; description?: string }[],
  filesystemSkills: readonly ProviderDiscoveredSkill[],
): ProviderDiscoveredSkill[] {
  const remaining = [...filesystemSkills];
  const results: ProviderDiscoveredSkill[] = [];
  for (const native of nativeSkills) {
    const normalized = native.name.trim().toLowerCase();
    const index = remaining.findIndex((skill) => {
      const candidate = skill.name.trim().toLowerCase();
      return candidate === normalized || normalized.endsWith(`:${candidate}`);
    });
    if (index >= 0) {
      const skill = remaining[index]!;
      remaining.splice(index, 1);
      results.push({
        ...skill,
        name: native.name,
        description: native.description?.trim() || skill.description,
      });
    } else {
      results.push({
        name: native.name,
        description: native.description?.trim() ?? '',
        scope: 'builtin',
        enabled: true,
      });
    }
  }
  return [...results, ...remaining.map((skill) => ({ ...skill, enabled: false }))];
}
