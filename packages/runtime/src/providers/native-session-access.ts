import type { ChatSessionAccessResult, ProviderInstanceConfig } from '@hearth/contracts';
import { basename } from 'node:path';
import { now, runCommandResult } from './shared.ts';

interface ProcessSessionMatcher {
  processNames: readonly string[];
  sessionIdentities: readonly string[];
}

function normalize(value: string): string {
  return value.trim().toLowerCase();
}

/** Matches a Provider process whose command line contains the exact native session identity. */
export function hasNativeSessionProcess(output: string, matcher: ProcessSessionMatcher): boolean {
  const names = matcher.processNames.map(normalize).filter(Boolean);
  const identities = matcher.sessionIdentities.map((value) => value.trim()).filter(Boolean);
  if (names.length === 0 || identities.length === 0) return false;
  return output.split('\n').some((line) => {
    const trimmed = line.trim();
    if (!trimmed) return false;
    const columns = trimmed.match(/^(\d+)\s+(\S+)\s+(.*)$/);
    if (!columns) return false;
    const command = normalize(basename(columns[2]!));
    const args = columns[3]!;
    const executableNames = args
      .split(/\s+/)
      .slice(0, 2)
      .map((value) => normalize(basename(value)));
    const providerProcess = names.some(
      (name) =>
        command === name || command.startsWith(`${name}-`) || executableNames.includes(name),
    );
    return providerProcess && identities.some((identity) => args.includes(identity));
  });
}

/** Performs a non-invasive process inspection without starting or resuming a Provider. */
export async function inspectNativeSessionProcess(
  config: ProviderInstanceConfig,
  matcher: ProcessSessionMatcher,
): Promise<ChatSessionAccessResult> {
  const checkedAt = now();
  if (process.platform !== 'darwin' && process.platform !== 'linux')
    return { status: 'unknown', checkedAt };
  try {
    const result = await runCommandResult(
      'ps',
      ['-axo', 'pid=,comm=,args='],
      config,
      new AbortController().signal,
    );
    if (result.exitCode !== 0) return { status: 'unknown', checkedAt };
    return {
      status: hasNativeSessionProcess(result.stdout, matcher) ? 'occupied' : 'unknown',
      checkedAt,
    };
  } catch {
    return { status: 'unknown', checkedAt };
  }
}
