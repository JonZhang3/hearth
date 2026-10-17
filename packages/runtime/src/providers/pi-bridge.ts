import { createServer } from 'node:http';
import { randomUUID } from 'node:crypto';
import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';
import { allocateSessionMcpAliases, type SessionMcpBinding } from '../managed-mcp.ts';
import { CHAT_AGENT_TOOLS } from '../chat-agent-tools.ts';
import type { PiRpcClient } from './pi-rpc.ts';

export const PI_BRIDGE_VERSION = 4;
const RESULT_CHUNK_BYTES = 1024 * 1024;
/** Shared process-local MCP overlay. Modules always belong to the selected CLI. */
export function piMcpExtensionSource(
  installation: string,
  agentDir: string,
  bindings: SessionMcpBinding[],
): string {
  const url = (path: string) => JSON.stringify(pathToFileURL(join(installation, path)).href);
  return `
import { createMcpExtension } from ${url('dist/extensions/mcp/index.js')};
import { loadMcpConfig } from ${url('dist/extensions/mcp/config.js')};
import { McpOAuthCredentialStore } from ${url('dist/extensions/mcp/oauth.js')};
import { FileAuthStorageBackend } from ${url('dist/core/auth-storage.js')};
const bindings = ${JSON.stringify(bindings)};
const allocateSessionMcpAliases = ${allocateSessionMcpAliases.toString()};
const mcp = createMcpExtension({
  loadConfig(ctx) {
    const loaded = loadMcpConfig({ agentDir: ${JSON.stringify(agentDir)}, cwd: ctx.cwd, projectTrusted: ctx.isProjectTrusted() });
    const aliases = allocateSessionMcpAliases(bindings, new Set(loaded.servers.map(server => server.name)));
    return { ...loaded, servers: [
      ...loaded.servers.filter(server => !bindings.some(b => b.name === server.name)),
      ...aliases.map(b => ({ name: b.alias, config: { type: 'http', url: b.url, headers: b.headers, enabled: b.enabled }, source: 'Hearth', scope: 'extension' })),
    ] };
  },
  credentials: new McpOAuthCredentialStore(new FileAuthStorageBackend(${JSON.stringify(join(agentDir, 'mcp-auth.json'))}), ${JSON.stringify(agentDir)}),
  logPath: ${JSON.stringify(join(agentDir, 'mcp.log'))},
});
`;
}

/** Authenticated loopback channel. Control payloads never enter Pi prompts or session files. */
export async function createPiBridge(options: {
  installation: string;
  agentDir: string;
  bindings: SessionMcpBinding[];
  skipStartupHooks?: boolean;
  executeTool?: (name: string, input: Record<string, unknown>) => Promise<unknown>;
}) {
  const token = randomUUID();
  const command = `hearth_bridge_${token.replaceAll('-', '')}`;
  const controls = new Map<
    string,
    {
      operation: string;
      input: unknown;
      chunks: Buffer[];
      resolve(value: any): void;
      reject(error: Error): void;
    }
  >();
  const server = createServer(async (request, response) => {
    if (request.headers.authorization !== `Bearer ${token}` || request.method !== 'POST') {
      response.writeHead(403).end();
      return;
    }
    try {
      const body = await new Promise<string>((resolve, reject) => {
        const chunks: Buffer[] = [];
        let bytes = 0;
        request.on('data', (chunk: Buffer) => {
          bytes += chunk.length;
          if (bytes > 32 * 1024 * 1024) {
            reject(new Error('Bridge request too large.'));
            request.destroy();
          } else chunks.push(chunk);
        });
        request.once('end', () => resolve(Buffer.concat(chunks).toString('utf8')));
        request.once('error', reject);
      });
      const value = JSON.parse(body);
      let result: unknown;
      if (request.url === '/control') {
        const control = controls.get(value.id);
        if (!control) throw new Error('Unknown bridge request.');
        result = { operation: control.operation, input: control.input };
      } else if (request.url === '/result-chunk') {
        const control = controls.get(value.id);
        if (!control) throw new Error('Expired bridge request.');
        if (value.index !== control.chunks.length || typeof value.data !== 'string')
          throw new Error('Invalid bridge result chunk.');
        control.chunks.push(Buffer.from(value.data, 'base64'));
        result = {};
      } else if (request.url === '/result') {
        const control = controls.get(value.id);
        if (!control) throw new Error('Expired bridge request.');
        if (value.error) control.reject(new Error(value.error));
        else {
          try {
            control.resolve(
              value.chunked
                ? JSON.parse(Buffer.concat(control.chunks).toString('utf8'))
                : value.result,
            );
          } catch (error) {
            control.reject(error instanceof Error ? error : new Error(String(error)));
          }
        }
        result = {};
      } else if (request.url === '/tool' && options.executeTool) {
        if (!CHAT_AGENT_TOOLS.some((tool) => tool.name === value.name))
          throw new Error('Unknown Hearth tool.');
        result = await options.executeTool(value.name, value.input);
      } else throw new Error('Unknown bridge operation.');
      response.setHeader('Content-Type', 'application/json');
      response.end(JSON.stringify(result ?? null));
    } catch (error) {
      response
        .writeHead(400)
        .end(JSON.stringify({ error: error instanceof Error ? error.message : String(error) }));
    }
  });
  await new Promise<void>((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', resolve);
  });
  const address = server.address();
  if (!address || typeof address === 'string') throw new Error('Pi bridge could not listen.');
  const directory = await mkdtemp(join(tmpdir(), 'hearth-pi-bridge-'));
  const extension = join(directory, 'bridge.mjs');
  await writeFile(
    extension,
    (options.bindings.length
      ? piMcpExtensionSource(options.installation, options.agentDir, options.bindings)
      : 'const mcp = () => {};\n') +
      `
// Pi's official extension loader binds this specifier to the executing CLI's module,
// including bundled installations. Hearth never resolves or imports it itself.
import * as native from '@earendil-works/pi-coding-agent';
const resourceKey = Symbol.for('hearth.pi.resources.v3');
const resources = globalThis[resourceKey] ??= {};
if (!resources.captureInstalled) {
  resources.captureInstalled = true;
  const getExtensions = native.DefaultResourceLoader.prototype.getExtensions;
  native.DefaultResourceLoader.prototype.getExtensions = function() {
    const result = getExtensions.call(this);
    if (result.extensions.some(extension => extension.path === ${JSON.stringify(extension)})) resources.loader = this;
    return result;
  };
}
import { loadEntriesFromFile } from ${JSON.stringify(pathToFileURL(join(options.installation, 'dist/core/session-manager.js')).href)};
// The CLI normally waits for session_start before reading stdin. Run the initial
// binding concurrently so startup dialogs can be answered after Hearth attaches.
if (!resources.startupBindingInstalled) {
  for (const name of ['bindExtensions', 'sendUserMessage', 'sendCustomMessage']) {
    if (typeof native.AgentSession?.prototype[name] !== 'function')
      throw new Error('Pi lacks required session capability: ' + name + '. Upgrade Pi.');
  }
  resources.startupBindingInstalled = true;
  // Resource inventory must run discovery hooks without opening an interactive session.
  if (${Boolean(options.skipStartupHooks)}) {
    const emit = native.ExtensionRunner.prototype.emit;
    native.ExtensionRunner.prototype.emit = function(event, ...args) {
      return event.type === 'session_start' ? Promise.resolve() : emit.call(this, event, ...args);
    };
  }
  resources.pendingRuns = 0;
  for (const name of ['sendUserMessage', 'sendCustomMessage']) {
    const original = native.AgentSession.prototype[name];
    native.AgentSession.prototype[name] = async function(...args) {
      resources.pendingRuns++;
      try { return await original.apply(this, args); }
      finally { resources.pendingRuns--; }
    };
  }
  const bind = native.AgentSession.prototype.bindExtensions;
  native.AgentSession.prototype.bindExtensions = function(bindings) {
    if (bindings.mode !== 'rpc' || resources.startup) return bind.call(this, bindings);
    resources.startup = bind.call(this, bindings);
    resources.startup.catch(() => {});
    return Promise.resolve();
  };
}
const endpoint = ${JSON.stringify(`http://127.0.0.1:${address.port}`)};
async function call(path, value, signal) {
  const response = await fetch(endpoint + path, { method: 'POST', headers: { Authorization: ${JSON.stringify(`Bearer ${token}`)}, 'Content-Type': 'application/json' }, body: JSON.stringify(value), signal: signal ? AbortSignal.any([signal, AbortSignal.timeout(120000)]) : AbortSignal.timeout(120000) });
  const result = await response.json();
  if (!response.ok) throw new Error(result.error || 'Hearth bridge failed.');
  return result;
}
async function sendResult(id, result) {
  const bytes = Buffer.from(JSON.stringify(result ?? null));
  if (bytes.length <= ${RESULT_CHUNK_BYTES}) return call('/result', { id, result });
  // Base64 keeps chunk boundaries independent of UTF-8 code points and JSON escaping.
  for (let offset = 0, index = 0; offset < bytes.length; offset += ${RESULT_CHUNK_BYTES}, index++)
    await call('/result-chunk', { id, index, data: bytes.subarray(offset, offset + ${RESULT_CHUNK_BYTES}).toString('base64') });
  return call('/result', { id, chunked: true });
}
export default async function hearthBridge(pi) {
  await mcp(pi);
  // Capture this session's extension service before children can replace the global registration.
  let childService;
  let childContext;
  let childTimer;
  const childFiles = new Map();
  pi.on('session_start', (_event, ctx) => {
    childContext = ctx;
    childService = globalThis[Symbol.for('@gotgenes/pi-subagents:service')];
    clearInterval(childTimer);
    childTimer = setInterval(() => {
      if (!childService || typeof childService.listAgents !== 'function') return;
      try {
        for (const child of childService.listAgents()) {
          if (typeof child.id !== 'string' || typeof child.outputFile !== 'string' || childFiles.get(child.id) === child.outputFile) continue;
          childFiles.set(child.id, child.outputFile);
          childContext.ui.notify('HEARTH_CHILD_SESSION ' + JSON.stringify({agentId: child.id, file: child.outputFile}), 'info');
        }
      } catch { /* Extension shutdown can race the session teardown. */ }
    }, 500);
    childTimer.unref?.();
  });
  pi.on('session_shutdown', () => { clearInterval(childTimer); childFiles.clear(); });
  if (!native.SessionManager?.inMemory || typeof loadEntriesFromFile !== 'function' || !native.DefaultResourceLoader || !native.DefaultPackageManager || !native.SettingsManager || typeof pi.registerCommand !== 'function' || typeof pi.registerTool !== 'function') throw new Error('Pi extension API is incompatible. Upgrade Pi.');
  const tools = ${JSON.stringify(options.executeTool ? CHAT_AGENT_TOOLS : [])};
  const string = { type: 'string', minLength: 1 };
  const schemas = {
    create_agent: { title: string, prompt: string },
    send_agent_input: { agent_id: string, prompt: string },
    list_agents: {}, manage_agent: { agent_id: string, action: { type: 'string', enum: ['cancel', 'detach', 'archive'] } },
  };
  for (const tool of tools) pi.registerTool({ ...tool, parameters: { type: 'object', properties: schemas[tool.name], required: Object.keys(schemas[tool.name]) },
    async execute(_id, input, signal) { return call('/tool', { name: tool.name, input }, signal); },
  });
  pi.registerCommand(${JSON.stringify(command)}, { description: 'Hearth session control', async handler(id, ctx) {
    try {
      const { operation, input } = await call('/control', { id });
      let result;
      if (operation === 'hello') {
        for (const name of ['fork', 'reload', 'getSystemPromptOptions']) if (typeof ctx[name] !== 'function') throw new Error('Pi lacks required extension capability: ' + name + '. Upgrade Pi.');
        if (!resources.loader) throw new Error('Pi does not expose the active resource loader to this bridge. Upgrade Pi.');
        result = { version: ${PI_BRIDGE_VERSION}, capabilities: ['history', 'fork-position', 'resources', 'reload', 'agent-tools', 'startup-ui', 'user-entry', 'run-state', 'chunked-results'], sessionId: ctx.sessionManager.getSessionId(), sessionFile: ctx.sessionManager.getSessionFile() };
      } else if (operation === 'history-list') result = await native.SessionManager.list(input.cwd, input.sessionDir);
      else if (operation === 'session-rename') {
        // Validate before open(), which may create or migrate a session file.
        const header = loadEntriesFromFile(input.file).find(entry => entry.type === 'session');
        if (header?.id !== input.sessionId) throw new Error('Pi session identity changed.');
        const manager = native.SessionManager.open(input.file);
        if (manager.getSessionId() !== input.sessionId) throw new Error('Pi session identity changed.');
        manager.appendSessionInfo(input.title);
        result = {};
      }
      else if (operation === 'run-state') result = { busy: !ctx.isIdle() || resources.pendingRuns > 0 };
      else if (operation === 'ready') { await resources.startup; result = {}; }
      else if (operation === 'user-entry') { const entry = ctx.sessionManager.getBranch().findLast(entry => entry.type === 'message' && entry.message.role === 'user' && entry.message.timestamp === input.timestamp); result = { entryId: entry?.id }; }
      else if (operation === 'history-read') result = native.SessionManager.inMemory(ctx.cwd, undefined, loadEntriesFromFile(input.file)).getBranch();
      else if (operation === 'fork') result = await ctx.fork(input.entryId, { position: input.position });
      else if (operation === 'reload') { await ctx.reload(); const errors = resources.loader.getExtensions().errors; if (errors.length) throw new Error('Pi resource reload failed: ' + errors.map(item => item.path + ': ' + item.error).join('; ')); result = {}; }
      else if (operation === 'usage') result = ctx.getContextUsage();
      else if (operation === 'resources') {
        const loader = resources.loader;
        const extensions = loader.getExtensions();
        result = { skills: loader.getSkills(), agents: loader.getAgentsFiles(), prompts: loader.getPrompts().prompts,
          extensions: { extensions: extensions.extensions.map(item => ({ path: item.path, resolvedPath: item.resolvedPath, sourceInfo: item.sourceInfo })), errors: extensions.errors, warnings: extensions.warnings },
        };
      } else throw new Error('Unsupported Hearth bridge operation: ' + operation);
      await sendResult(id, result);
    } catch (error) { await call('/result', { id, error: error.message }); }
  } });
}
`,
    { mode: 0o600 },
  );
  return {
    extension,
    async request(rpc: PiRpcClient, operation: string, input: unknown = {}): Promise<any> {
      const id = randomUUID();
      // These operations can run extension dialogs. Their lifetime is owned by the
      // session and native UI cancellation, rather than a short command timeout.
      const timeout = ['ready', 'fork', 'reload'].includes(operation) ? null : 30_000;
      let timer: ReturnType<typeof setTimeout> | undefined;
      const result = new Promise((resolve, reject) => {
        controls.set(id, { operation, input, chunks: [], resolve, reject });
        timer =
          timeout === null
            ? undefined
            : setTimeout(
                () =>
                  reject(
                    new Error(
                      `Pi bridge ${operation} timed out. Upgrade Pi if its extension API is incompatible.`,
                    ),
                  ),
                timeout,
              );
      });
      // Pi dispatches registered extension commands before model input and persistence.
      // The command carries only an opaque correlation id; control data travels over loopback.
      const dispatch = rpc.request('prompt', { message: `/${command} ${id}` }, { timeout });
      try {
        const [value, disposition] = await Promise.all([result, dispatch]);
        if (disposition?.disposition !== 'handled')
          throw new Error('Pi CLI lacks extension command preflight support. Upgrade Pi.');
        return value;
      } finally {
        clearTimeout(timer!);
        controls.delete(id);
      }
    },
    async dispose() {
      for (const control of controls.values()) control.reject(new Error('Pi bridge closed.'));
      controls.clear();
      server.closeAllConnections();
      await new Promise<void>((resolve) => server.close(() => resolve()));
      await rm(directory, { recursive: true, force: true });
    },
  };
}
