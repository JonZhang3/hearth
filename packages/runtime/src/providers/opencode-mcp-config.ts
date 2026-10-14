import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import type { SessionMcpBinding } from '../managed-mcp.ts';
import { managedMcpError } from '../managed-mcp.ts';
import { asRecord } from './shared.ts';

/** Merge session routes without discarding inline models, providers or unrelated MCPs. */
export function openCodeMcpConfig(
  content: string | undefined,
  bindings: SessionMcpBinding[],
): string {
  let existing: Record<string, unknown>;
  try {
    existing = content ? asRecord(JSON.parse(content))! : {};
    if (!existing || (existing.mcp !== undefined && !asRecord(existing.mcp))) throw new Error();
  } catch {
    // Parsing diagnostics may contain secrets from the inline configuration.
    throw managedMcpError('MCP_CONFIG_INVALID');
  }
  const mcp = { ...asRecord(existing.mcp) };
  for (const binding of bindings) {
    mcp[binding.name] = { ...asRecord(mcp[binding.name]), enabled: false };
    mcp[binding.alias] = {
      type: 'remote',
      url: binding.url,
      headers: binding.headers,
      oauth: false,
      enabled: binding.enabled,
    };
  }
  return JSON.stringify({ ...existing, mcp });
}

/** Ask the CLI to resolve user, project and inline configuration without connecting MCPs. */
export async function openCodeNativeMcpNames(
  executable: string,
  environment: NodeJS.ProcessEnv,
  cwd: string,
): Promise<Set<string>> {
  try {
    const { stdout } = await promisify(execFile)(executable, ['debug', 'config'], {
      cwd,
      env: environment,
      timeout: 15_000,
      maxBuffer: 8 * 1024 * 1024,
    });
    const config = asRecord(JSON.parse(stdout));
    if (!config) throw new Error();
    return new Set(Object.keys(asRecord(config.mcp) ?? {}));
  } catch {
    // Do not expose CLI diagnostics, which may contain credentials.
    throw managedMcpError('MCP_INTERFACE_UNAVAILABLE');
  }
}
