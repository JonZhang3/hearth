import { createHash } from 'node:crypto';
import { spawn, type ChildProcessWithoutNullStreams } from 'node:child_process';
import type { TerminalAgentKind } from '@hearth/contracts';

const START_TIMEOUT_MS = 8_000;

interface RelayState {
  distro: string;
  child: ChildProcessWithoutNullStreams;
  endpointFile?: string;
  ready: Promise<string | undefined>;
  exited: Promise<void>;
}

interface WslAgentHookRelayOptions {
  scriptsDirectory: string;
  endpoint(): string | undefined;
  openCodePluginSource: string;
  piExtensionSource: string;
}

/** Owns one loopback hook relay per WSL distribution without relying on host networking. */
export class WslAgentHookRelayManager {
  private readonly states = new Map<string, RelayState>();
  private readonly stoppedDistros = new Set<string>();
  private enabled = true;
  private readonly instanceKey: string;
  private transitionGeneration = 0;
  private transitionTail: Promise<void> = Promise.resolve();

  constructor(private readonly options: WslAgentHookRelayOptions) {
    this.instanceKey = createHash('sha256')
      .update(options.scriptsDirectory)
      .digest('hex')
      .slice(0, 12);
  }

  async ensure(distro: string): Promise<string | undefined> {
    if (!this.enabled || process.platform !== 'win32') return undefined;
    const key = distro.toLowerCase();
    const existing = this.states.get(key);
    if (existing) return existing.endpointFile ?? existing.ready;
    const state = this.start(distro, 'on');
    this.states.set(key, state);
    const endpointFile = await state.ready;
    if (this.states.get(key) === state) state.endpointFile = endpointFile;
    return endpointFile;
  }

  async prepareDisabled(distro: string): Promise<void> {
    if (process.platform !== 'win32') return;
    this.stoppedDistros.add(distro);
    await this.runCleanup(distro);
  }

  getGuestEndpointFilePath(): string {
    return `.cache/hearth/agent-hooks/${this.instanceKey}/endpoint.env`;
  }

  async setEnabled(enabled: boolean): Promise<void> {
    this.enabled = enabled;
    const generation = ++this.transitionGeneration;
    const transition = this.transitionTail.then(async () => {
      if (generation !== this.transitionGeneration) return;
      if (enabled) {
        const distros = [...this.stoppedDistros];
        this.stoppedDistros.clear();
        await Promise.all(distros.map((distro) => this.ensure(distro)));
        return;
      }
      const distros = new Set([
        ...this.stoppedDistros,
        ...[...this.states.values()].map(({ distro }) => distro),
        ...(await this.listDistros()),
      ]);
      if (generation !== this.transitionGeneration) return;
      for (const state of this.states.values()) {
        this.stoppedDistros.add(state.distro);
        state.child.kill();
      }
      this.states.clear();
      await Promise.all([...distros].map((distro) => this.runCleanup(distro)));
    });
    this.transitionTail = transition.catch(() => undefined);
    await transition;
  }

  close(): void {
    this.enabled = false;
    for (const state of this.states.values()) state.child.kill();
    this.states.clear();
  }

  private start(distro: string, action: 'on' | 'off'): RelayState {
    const executable = `${process.env.WINDIR ?? 'C:\\Windows'}\\System32\\wsl.exe`;
    const guestPath = `.cache/hearth/agent-hooks/${this.instanceKey}/relay.js`;
    const command =
      'root="$HOME/$1"; mkdir -p "$(dirname "$root")"; cat > "$root"; exec node "$root" "$2" "$3"';
    const child = spawn(
      executable,
      [
        '-d',
        distro,
        '--exec',
        'sh',
        '-c',
        command,
        'hearth-agent-hook-relay',
        guestPath,
        action,
        this.instanceKey,
      ],
      {
        stdio: ['pipe', 'pipe', 'pipe'],
        windowsHide: true,
      },
    );
    child.stdin.on('error', () => undefined);
    child.stdin.end(
      buildWslAgentHookRelaySource(
        this.options.openCodePluginSource,
        this.options.piExtensionSource,
      ),
    );
    child.stderr.resume();
    let resolveReady!: (value: string | undefined) => void;
    const ready = new Promise<string | undefined>((resolve) => {
      resolveReady = resolve;
    });
    let resolveExited!: () => void;
    const exited = new Promise<void>((resolve) => {
      resolveExited = resolve;
    });
    const timer = setTimeout(() => resolveReady(undefined), START_TIMEOUT_MS);
    timer.unref?.();
    child.once('error', () => {
      clearTimeout(timer);
      resolveReady(undefined);
      resolveExited();
    });
    let buffered = '';
    const handleLine = (line: string) => {
      let message: {
        type?: string;
        endpointFile?: string;
        source?: TerminalAgentKind;
        token?: string;
        payload?: unknown;
      };
      try {
        message = JSON.parse(line) as typeof message;
      } catch {
        return;
      }
      if (message.type === 'ready' && message.endpointFile) {
        clearTimeout(timer);
        resolveReady(message.endpointFile);
        return;
      }
      if (message.type !== 'hook' || !message.source || !message.token || !message.payload) return;
      const endpoint = this.options.endpoint();
      if (!endpoint) return;
      void fetch(`${endpoint}/hook/${message.source}`, {
        method: 'POST',
        headers: {
          'content-type': 'application/json',
          'x-hearth-agent-session-token': message.token,
        },
        body: JSON.stringify(message.payload),
        signal: AbortSignal.timeout(1_000),
      }).catch(() => undefined);
    };
    child.stdout.setEncoding('utf8');
    child.stdout.on('data', (chunk: string) => {
      buffered += chunk;
      for (;;) {
        const newline = buffered.indexOf('\n');
        if (newline < 0) break;
        const line = buffered.slice(0, newline);
        buffered = buffered.slice(newline + 1);
        handleLine(line);
      }
    });
    child.once('exit', () => {
      clearTimeout(timer);
      resolveReady(undefined);
      const key = distro.toLowerCase();
      const current = this.states.get(key);
      if (current?.child === child) this.states.delete(key);
      resolveExited();
    });
    return { distro, child, ready, exited };
  }

  private async runCleanup(distro: string): Promise<void> {
    const state = this.start(distro, 'off');
    await Promise.race([
      state.exited,
      new Promise<void>((resolve) => setTimeout(resolve, START_TIMEOUT_MS)),
    ]);
    state.child.kill();
  }

  private async listDistros(): Promise<string[]> {
    if (process.platform !== 'win32') return [];
    const executable = `${process.env.WINDIR ?? 'C:\\Windows'}\\System32\\wsl.exe`;
    return await new Promise((resolve) => {
      const child = spawn(executable, ['--list', '--quiet'], {
        stdio: ['ignore', 'pipe', 'ignore'],
        windowsHide: true,
      });
      let stdout = '';
      const timer = setTimeout(() => {
        child.kill();
        resolve([]);
      }, START_TIMEOUT_MS);
      timer.unref?.();
      child.stdout.setEncoding('utf8');
      child.stdout.on('data', (chunk: string) => {
        stdout += chunk;
      });
      child.once('error', () => {
        clearTimeout(timer);
        resolve([]);
      });
      child.once('exit', (code) => {
        clearTimeout(timer);
        resolve(
          code === 0
            ? stdout
                .replaceAll('\0', '')
                .split(/\r?\n/)
                .map((distro) => distro.trim())
                .filter(Boolean)
            : [],
        );
      });
    });
  }
}

export function buildWslAgentHookRelaySource(
  openCodePluginSource: string,
  piExtensionSource: string,
): string {
  return String.raw`
const fs = require('node:fs');
const crypto = require('node:crypto');
const http = require('node:http');
const os = require('node:os');
const path = require('node:path');
const cp = require('node:child_process');
const action = process.argv[2];
const instanceKey = process.argv[3];
const marker = 'hearth-agent-session';
const root = path.join(os.homedir(), '.cache', 'hearth', 'agent-hooks', instanceKey);
const endpointFile = path.join(root, 'endpoint.env');
const agents = ['codex', 'claude', 'opencode', 'pi'];
const exists = (command) => { try { cp.execFileSync('sh', ['-lc', 'command -v "$1" >/dev/null 2>&1', 'hearth-probe', command]); return true; } catch { return false; } };
const readJson = (file) => { try { return JSON.parse(fs.readFileSync(file, 'utf8')); } catch (error) { return error && error.code === 'ENOENT' ? {} : null; } };
const writeJson = (file, value) => { fs.mkdirSync(path.dirname(file), { recursive: true, mode: 0o700 }); fs.writeFileSync(file, JSON.stringify(value, null, 2) + '\n', { mode: 0o600 }); };
const managed = (value, agent) => typeof value === 'string' && value.replaceAll('\\', '/').includes(marker + '-' + agent + '.');
const cleanEntries = (entries, agent) => Array.isArray(entries) ? entries.flatMap((entry) => {
  if (!entry || typeof entry !== 'object') return [entry];
  const next = { ...entry };
  let changed = false;
  for (const key of ['command', 'bash']) if (managed(next[key], agent)) { delete next[key]; changed = true; }
  if (Array.isArray(entry.hooks)) { const hooks = entry.hooks.filter((hook) => !hook || typeof hook !== 'object' || !managed(hook.command, agent)); if (hooks.length !== entry.hooks.length) { changed = true; if (hooks.length) next.hooks = hooks; else delete next.hooks; } }
  return changed && !next.command && !next.bash && !next.hooks ? [] : [next];
}) : entries;
const scriptPath = (agent) => path.join(root, marker + '-' + agent + '.sh');
const hookScript = (agent) => '#!/bin/sh\n# ' + marker + '\n' + (agent === 'claude' ? "printf '{}\\n'\n" : '') +
  'payload=$(cat)\n[ -n "$HEARTH_AGENT_SESSION_TOKEN" ] || exit 0\n' +
  'endpoint=$(sed -n "s/^HEARTH_AGENT_SESSION_ENDPOINT=//p" "$HEARTH_AGENT_SESSION_ENDPOINT_FILE" 2>/dev/null | tail -n 1)\n' +
  '[ -n "$endpoint" ] || exit 0\n' +
  'curl -fsS --connect-timeout 0.25 --max-time 1 -X POST "$endpoint/hook/' + agent + '" -H "Content-Type: application/json" -H "X-Hearth-Agent-Session-Token: $HEARTH_AGENT_SESSION_TOKEN" --data-binary "$payload" >/dev/null 2>&1 || true\nexit 0\n';
const installJsonHooks = (agent, file, events) => {
  const config = readJson(file); if (!config || (config.hooks !== undefined && (!config.hooks || typeof config.hooks !== 'object' || Array.isArray(config.hooks)))) return;
  const hooks = { ...(config.hooks || {}) }; const command = '/bin/sh ' + JSON.stringify(scriptPath(agent));
  for (const event of events) { const current = Array.isArray(hooks[event]) ? hooks[event] : []; hooks[event] = [...cleanEntries(current, agent), { hooks: [{ type: 'command', command, timeout: 10 }] }]; }
  writeJson(file, { ...config, hooks });
};
const codexHash = (eventName, handler) => {
  const identity = { event_name: eventName, hooks: [{ async: false, command: handler.command, timeout: handler.timeout, type: 'command' }] };
  return 'sha256:' + crypto.createHash('sha256').update(JSON.stringify(identity)).digest('hex');
};
const enableCodexHooks = (content) => {
  const eol = content.includes('\r\n') ? '\r\n' : '\n'; const lines = content.split(/\r?\n/); let table = ''; let features = -1; let end = lines.length; let setting = -1;
  for (let index = 0; index < lines.length; index += 1) { const header = /^\s*\[([^\]]+)\]\s*(?:#.*)?$/.exec(lines[index])?.[1]?.trim(); if (header) { if (table === 'features' && end === lines.length) end = index; table = header; if (header === 'features' && features < 0) features = index; continue; } if (table === 'features' && /^\s*hooks\s*=\s*(?:true|false)\s*(?:#.*)?$/.test(lines[index])) setting = index; }
  if (setting >= 0) lines[setting] = lines[setting].replace(/^(\s*hooks\s*=\s*)(?:true|false)(\s*(?:#.*)?)$/, '$1true$2');
  else if (features >= 0) lines.splice(end, 0, 'hooks = true');
  else { while (lines.at(-1) === '') lines.pop(); if (lines.length) lines.push(''); lines.push('[features]', 'hooks = true'); }
  return lines.join(eol).trimEnd() + eol;
};
const reconcileCodexTrust = (hooksPath, recognized, entries) => {
  const file = path.join(codexHome, 'config.toml'); if (!fs.existsSync(file) && !entries.length) return;
  let content = fs.existsSync(file) ? fs.readFileSync(file, 'utf8') : ''; if (entries.length) content = enableCodexHooks(content);
  const eol = content.includes('\r\n') ? '\r\n' : '\n'; const lines = content.split(/\r?\n/); const retained = []; const desired = new Set(entries.map((entry) => entry.key));
  for (let index = 0; index < lines.length;) { const match = /^\s*\[hooks\.state\."((?:\\.|[^"\\])*)"\]\s*(?:#.*)?$/.exec(lines[index]); if (!match) { retained.push(lines[index]); index += 1; continue; } let end = index + 1; while (end < lines.length && !/^\s*\[/.test(lines[end])) end += 1; const block = lines.slice(index, end); const hash = block.map((line) => /^\s*trusted_hash\s*=\s*"([^"]+)"\s*$/.exec(line)?.[1]).find(Boolean); const label = Object.keys(recognized).find((value) => match[1].startsWith(hooksPath + ':' + value + ':')); if (!(desired.has(match[1]) || (label && hash && recognized[label].has(hash)))) retained.push(...block); index = end; }
  content = retained.join(eol).trimEnd(); for (const entry of entries) content += eol + eol + '[hooks.state."' + entry.key.replaceAll('\\', '\\\\').replaceAll('"', '\\"') + '"]' + eol + 'trusted_hash = "' + entry.hash + '"';
  fs.mkdirSync(path.dirname(file), { recursive: true, mode: 0o700 }); fs.writeFileSync(file, content + eol, { mode: 0o600 });
};
const installCodexHooks = (file) => {
  const config = readJson(file); if (!config || (config.hooks !== undefined && (!config.hooks || typeof config.hooks !== 'object' || Array.isArray(config.hooks)))) return;
  const hooks = { ...(config.hooks || {}) }; const command = '/bin/sh ' + JSON.stringify(scriptPath('codex')); const recognized = {}; const trust = [];
  for (const [event, label] of [['SessionStart', 'session_start'], ['UserPromptSubmit', 'user_prompt_submit'], ['Stop', 'stop']]) { const current = Array.isArray(hooks[event]) ? hooks[event] : []; const hashes = new Set(); for (const definition of current) for (const hook of Array.isArray(definition?.hooks) ? definition.hooks : []) if (managed(hook?.command, 'codex')) hashes.add(codexHash(label, hook)); const cleaned = cleanEntries(current, 'codex'); const handler = { type: 'command', command, timeout: 10 }; hooks[event] = [...cleaned, { hooks: [handler] }]; hashes.add(codexHash(label, handler)); recognized[label] = hashes; trust.push({ key: file + ':' + label + ':' + cleaned.length + ':0', hash: codexHash(label, handler) }); }
  writeJson(file, { ...config, hooks }); reconcileCodexTrust(file, recognized, trust);
};
const removeJsonHooks = (agent, file) => {
  const config = readJson(file); if (!config || !config.hooks || typeof config.hooks !== 'object') return; const hooks = { ...config.hooks }; const recognized = {}; const labels = { SessionStart: 'session_start', UserPromptSubmit: 'user_prompt_submit', Stop: 'stop' };
  for (const [event, entries] of Object.entries(hooks)) { if (agent === 'codex' && Array.isArray(entries) && labels[event]) { const hashes = new Set(); for (const definition of entries) for (const hook of Array.isArray(definition?.hooks) ? definition.hooks : []) if (managed(hook?.command, agent)) hashes.add(codexHash(labels[event], hook)); recognized[labels[event]] = hashes; } hooks[event] = cleanEntries(entries, agent); }
  writeJson(file, { ...config, hooks }); if (agent === 'codex') reconcileCodexTrust(file, recognized, []);
};
const removeFile = (file) => { try { if (fs.readFileSync(file, 'utf8').includes(marker)) fs.unlinkSync(file); } catch {} };
const codexHome = process.env.CODEX_HOME || path.join(os.homedir(), '.codex');
const claudeHome = process.env.CLAUDE_CONFIG_DIR || path.join(os.homedir(), '.claude');
const openCodeHome = process.env.OPENCODE_CONFIG_DIR || path.join(os.homedir(), '.config', 'opencode');
const piHome = process.env.PI_CODING_AGENT_DIR || path.join(os.homedir(), '.pi', 'agent');
function removeAll() {
  removeJsonHooks('codex', path.join(codexHome, 'hooks.json')); removeJsonHooks('claude', path.join(claudeHome, 'settings.json'));
  removeFile(path.join(openCodeHome, 'plugins', marker + '.js')); removeFile(path.join(piHome, 'extensions', marker + '.ts'));
  for (const agent of agents) removeFile(scriptPath(agent));
  try { fs.unlinkSync(endpointFile); } catch {}
}
if (action === 'off') { removeAll(); process.exit(0); }
fs.mkdirSync(root, { recursive: true, mode: 0o700 });
for (const agent of agents) if (exists(agent)) fs.writeFileSync(scriptPath(agent), hookScript(agent), { mode: 0o700 });
if (exists('codex')) installCodexHooks(path.join(codexHome, 'hooks.json'));
if (exists('claude')) installJsonHooks('claude', path.join(claudeHome, 'settings.json'), ['SessionStart', 'UserPromptSubmit', 'PermissionRequest', 'PreToolUse', 'PostToolUse', 'PostToolUseFailure', 'SubagentStart', 'SubagentStop', 'Stop', 'StopFailure', 'SessionEnd']);
if (exists('opencode')) { const file = path.join(openCodeHome, 'plugins', marker + '.js'); fs.mkdirSync(path.dirname(file), { recursive: true, mode: 0o700 }); fs.writeFileSync(file, ${JSON.stringify(openCodePluginSource)}, { mode: 0o600 }); }
if (exists('pi')) { const file = path.join(piHome, 'extensions', marker + '.ts'); fs.mkdirSync(path.dirname(file), { recursive: true, mode: 0o700 }); fs.writeFileSync(file, ${JSON.stringify(piExtensionSource)}, { mode: 0o600 }); }
const server = http.createServer((request, response) => {
  const match = /^\/hook\/(codex|claude|opencode|pi)$/.exec(request.url || ''); const token = request.headers['x-hearth-agent-session-token'];
  if (request.method !== 'POST' || !match || typeof token !== 'string') { response.writeHead(404).end(); return; }
  let body = ''; request.setEncoding('utf8'); request.on('data', (chunk) => { if (body.length <= 262144) body += chunk; });
  request.on('end', () => { try { process.stdout.write(JSON.stringify({ type: 'hook', source: match[1], token, payload: JSON.parse(body) }) + '\n'); response.writeHead(204).end(); } catch { response.writeHead(400).end(); } });
});
server.listen(0, '127.0.0.1', () => { const address = server.address(); const endpoint = 'http://127.0.0.1:' + address.port; fs.writeFileSync(endpointFile, 'HEARTH_AGENT_SESSION_ENDPOINT=' + endpoint + '\n', { mode: 0o600 }); process.stdout.write(JSON.stringify({ type: 'ready', endpointFile }) + '\n'); });
`;
}
