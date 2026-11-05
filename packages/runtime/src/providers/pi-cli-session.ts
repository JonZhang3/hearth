import type { ProviderInstanceConfig, ThreadId } from '@hearth/contracts';
import type { InternalProcessRegistry } from '../internal-process-registry.ts';
import type { SessionMcpBinding } from '../managed-mcp.ts';
import { providerEnvironment } from './shared.ts';
import { PiRpcClient } from './pi-rpc.ts';
import { createPiBridge, PI_BRIDGE_VERSION } from './pi-bridge.ts';
import { resolvePiInstallation } from './pi-installation.ts';
import { resolveProviderLaunch } from '../provider-command.ts';

/** CLI-owned session. No Pi code or types are loaded into Hearth. */
export async function createPiCliSession(options: {
  config: ProviderInstanceConfig;
  cwd: string;
  agentDir: string;
  sessionFile?: string;
  pluginArgs?: string[];
  signal?: AbortSignal;
  query?: 'history' | 'resources' | 'models';
  fork?: boolean;
  threadId?: ThreadId;
  registry?: InternalProcessRegistry;
  bindings?: SessionMcpBinding[];
  executeTool?: (name: string, input: Record<string, unknown>) => Promise<unknown>;
}) {
  if (options.signal?.aborted) throw options.signal.reason;
  const env = {
    ...providerEnvironment(options.config),
    PI_CODING_AGENT_DIR: options.agentDir,
    PI_SKIP_VERSION_CHECK: '1',
  };
  const installation = await resolvePiInstallation(options.config.binaryPath, env, options.cwd);
  const launch = await resolveProviderLaunch(
    options.config.binaryPath,
    '@earendil-works/pi-coding-agent',
    env,
    options.cwd,
  );
  const bridge = await createPiBridge({
    installation,
    agentDir: options.agentDir,
    bindings: options.bindings ?? [],
    executeTool: options.executeTool,
    skipStartupHooks: options.query === 'resources',
  });
  const rpc = new PiRpcClient(
    launch.command,
    [
      ...launch.args,
      ...(options.pluginArgs ?? []),
      '--mode',
      'rpc',
      '--extension',
      bridge.extension,
      // History only needs the bridge and the CLI's session reader. User startup
      // hooks, model extensions and MCP connections have no role in this query.
      ...(options.query === 'history'
        ? ['--no-extensions', '--no-skills', '--no-prompt-templates', '--no-context-files']
        : []),
      ...(options.bindings?.length ? ['--no-mcp'] : []),
      ...(options.query
        ? ['--no-session']
        : options.sessionFile
          ? [options.fork ? '--fork' : '--session', options.sessionFile]
          : []),
    ],
    { cwd: options.cwd, env },
  );
  options.registry?.track(rpc.child, { threadId: options.threadId, label: 'Pi CLI' });
  let disposed: Promise<void> | undefined;
  const abort = () => {
    void dispose();
  };
  const dispose = () =>
    (disposed ??= (async () => {
      options.signal?.removeEventListener('abort', abort);
      await rpc.dispose();
      await bridge.dispose();
    })());
  options.signal?.addEventListener('abort', abort, { once: true });
  try {
    if (options.signal?.aborted) throw options.signal.reason;
    const hello = await bridge.request(rpc, 'hello');
    if (
      hello.version !== PI_BRIDGE_VERSION ||
      ![
        'history',
        'fork-position',
        'resources',
        'reload',
        'agent-tools',
        'startup-ui',
        'user-entry',
        'run-state',
        'chunked-results',
      ].every((capability) => hello.capabilities?.includes(capability))
    )
      throw new Error('Pi bridge capability handshake failed. Upgrade Pi.');
    // Preserve startup resource discovery unless a dialog requires the adapter to attach first.
    const startup = bridge.request(rpc, 'ready');
    void startup.catch(() => undefined);
    let needsUi = false;
    await Promise.race([
      startup,
      rpc.startupInteraction.then(() => {
        needsUi = true;
      }),
    ]);
    if (options.query && needsUi)
      throw new Error(
        'A Pi startup extension requires user input. Open a Chat session to complete its setup before querying Pi.',
      );
    let models = (await rpc.request('get_available_models')).models;
    // A dialog can let the host attach before startup registers its final models.
    // All readiness callers share the refresh and observe the same current catalog.
    const ready = startup.then(async () => {
      models = (await rpc.request('get_available_models')).models;
    });
    void ready.catch(() => undefined);
    const state = await rpc.request('get_state');
    const session = {
      rpc,
      bridge,
      sessionId: state.sessionId,
      sessionName: state.sessionName,
      sessionFile: state.sessionFile,
      modelRuntime: {
        getModels: () => models,
        getModel: (provider: string, id: string) =>
          models.find((model: any) => model.provider === provider && model.id === id),
      },
      subscribe: rpc.subscribe.bind(rpc),
      ready: () => ready,
      runState: () => bridge.request(rpc, 'run-state'),
      userEntry: (timestamp: number) => bridge.request(rpc, 'user-entry', { timestamp }),
      prompt: (message: string, input: { images?: unknown[] } = {}) =>
        rpc.request('prompt', { message, ...input }, { timeout: null }),
      abort: () => rpc.request('abort'),
      steer: (message: string) => rpc.request('steer', { message }),
      followUp: (message: string) => rpc.request('follow_up', { message }),
      clearQueue: () => rpc.request('clear_queue'),
      compact: (customInstructions?: string) =>
        rpc.request('compact', { customInstructions }, { timeout: 120_000 }),
      setModel: (model: { provider: string; id: string }) =>
        rpc.request('set_model', { provider: model.provider, modelId: model.id }),
      setThinkingLevel: (level: string) => rpc.request('set_thinking_level', { level }),
      getSessionStats: () => rpc.request('get_session_stats'),
      resources: () => bridge.request(rpc, 'resources'),
      reload: async () => {
        await bridge.request(rpc, 'reload');
        models = (await rpc.request('get_available_models')).models;
      },
      async refresh() {
        const current = await rpc.request('get_state');
        // Fork startup hooks can register models after initial readiness has completed.
        models = (await rpc.request('get_available_models')).models;
        session.sessionId = current.sessionId;
        session.sessionName = current.sessionName;
        session.sessionFile = current.sessionFile;
      },
    };
    return { session, dispose };
  } catch (error) {
    await dispose();
    throw error;
  }
}
