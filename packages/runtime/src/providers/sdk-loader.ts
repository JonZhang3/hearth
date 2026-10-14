/** Coalesces first use across adapters and permits retry after a failed module load. */
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';
import { createRequire } from 'node:module';
import { existsSync } from 'node:fs';
import type { LoadedMcpConfig, McpExtensionOptions } from '@earendil-works/pi-coding-agent';

// Electron supplies a fixed resource root; plain Node (including SSH relay) uses package imports.
function piModuleUrl(name: string): string | undefined {
  const root = process.env.HEARTH_PI_SDK_ROOT;
  return root
    ? pathToFileURL(join(root, 'node_modules', '@earendil-works', name, 'dist', 'index.js')).href
    : undefined;
}
export const loadPiSdk = createSdkLoader(
  async (): Promise<typeof import('@earendil-works/pi-coding-agent')> => {
    const url = piModuleUrl('pi-coding-agent');
    return url ? import(/* @vite-ignore */ url) : import('@earendil-works/pi-coding-agent');
  },
);
export const loadPiAi = createSdkLoader(
  async (): Promise<typeof import('@earendil-works/pi-ai')> => {
    const url = piModuleUrl('pi-ai');
    return url ? import(/* @vite-ignore */ url) : import('@earendil-works/pi-ai');
  },
);

/** Pinned SDK helpers preserve official parsing and OAuth storage for per-instance agent directories.
 * Pi 1.2 exposes the extension hooks publicly but not these implementations at its package root. */
export const loadPiMcpSupport = createSdkLoader(
  async (): Promise<{
    loadMcpConfig(options: {
      agentDir: string;
      cwd: string;
      projectTrusted: boolean;
    }): LoadedMcpConfig;
    createCredentials(agentDir: string): NonNullable<McpExtensionOptions['credentials']>;
  }> => {
    const directory = resolvePiSdkDirectory();
    const configUrl = pathToFileURL(join(directory, 'dist/extensions/mcp/config.js')).href;
    const oauthUrl = pathToFileURL(join(directory, 'dist/extensions/mcp/oauth.js')).href;
    const authUrl = pathToFileURL(join(directory, 'dist/core/auth-storage.js')).href;
    const [config, oauth, auth] = await Promise.all([
      import(/* @vite-ignore */ configUrl),
      import(/* @vite-ignore */ oauthUrl),
      import(/* @vite-ignore */ authUrl),
    ]);
    return {
      loadMcpConfig: config.loadMcpConfig,
      createCredentials: (agentDir) =>
        new oauth.McpOAuthCredentialStore(
          new auth.FileAuthStorageBackend(join(agentDir, 'mcp-auth.json')),
          agentDir,
        ),
    };
  },
);

/** Resolves packaged or development Pi modules for runtime-owned extensions. */
export function resolvePiSdkDirectory(): string {
  const name = '@earendil-works/pi-coding-agent';
  const root = process.env.HEARTH_PI_SDK_ROOT;
  const directory = root
    ? join(root, 'node_modules', name)
    : createRequire(import.meta.url)
        .resolve.paths(name)
        ?.map((path) => join(path, name))
        .find((path) => existsSync(join(path, 'package.json')));
  if (!directory) throw new Error('Pi SDK resources are unavailable.');
  return directory;
}

export function createSdkLoader<T>(importModule: () => Promise<T>): () => Promise<T> {
  let loading: Promise<T> | undefined;
  return () => {
    if (!loading) {
      loading = Promise.resolve()
        .then(importModule)
        .catch((error) => {
          loading = undefined;
          throw error;
        });
    }
    return loading;
  };
}

export const loadClaudeSdk = createSdkLoader(() => import('@anthropic-ai/claude-agent-sdk'));
export const loadOpenCodeSdk = createSdkLoader(() => import('@opencode-ai/sdk/v2/client'));
