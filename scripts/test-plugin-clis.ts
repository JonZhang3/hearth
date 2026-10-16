import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { mkdtempSync, rmSync, mkdirSync, writeFileSync, readFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { PluginRegistry } from '../packages/runtime/src/plugin-registry.ts';
import { ChatPlugins } from '../packages/runtime/src/chat-plugins.ts';

// Opt-in native discovery checks. No prompt is sent and no user's CLI configuration is changed.
const root = mkdtempSync(join(tmpdir(), 'hearth-plugin-clis-'));
const registry = new PluginRegistry(
  () => [],
  () => {},
);
const materialize = registry.materialize.bind(registry);
registry.materialize = () => materialize(join(root, 'resources'));
const environment = {
  PATH: process.env.PATH ?? '',
  HOME: root,
  CODEX_HOME: join(root, 'codex'),
  CLAUDE_CONFIG_DIR: join(root, 'claude'),
  PI_CODING_AGENT_DIR: join(root, 'pi'),
  XDG_CONFIG_HOME: join(root, 'config'),
  XDG_DATA_HOME: join(root, 'data'),
  XDG_CACHE_HOME: join(root, 'cache'),
};

async function rpc(executable: string, args: string[], agent: 'codex' | 'pi'): Promise<unknown> {
  const child = Bun.spawn([executable, ...args], {
    cwd: root,
    env: environment,
    stdin: 'pipe',
    stdout: 'pipe',
    stderr: 'ignore',
  });
  const timer = setTimeout(() => child.kill(), 20_000);
  const send = (value: unknown) => child.stdin.write(JSON.stringify(value) + '\n');
  if (agent === 'codex')
    send({
      id: 1,
      method: 'initialize',
      params: {
        clientInfo: { name: 'hearth-plugin-test', version: '1' },
        capabilities: { experimentalApi: true },
      },
    });
  else send({ id: '2', type: 'get_commands' });
  let pending = '';
  try {
    for await (const chunk of child.stdout) {
      pending += new TextDecoder().decode(chunk);
      let end: number;
      while ((end = pending.indexOf('\n')) >= 0) {
        const line = pending.slice(0, end);
        pending = pending.slice(end + 1);
        if (!line.trim()) continue;
        const value = JSON.parse(line);
        if (agent === 'codex' && value.id === 1) {
          assert(!value.error);
          send({ method: 'initialized' });
          send({ id: 2, method: 'skills/list', params: { cwds: [root], forceReload: true } });
        }
        if (String(value.id) === '2') return value;
      }
    }
    throw new Error(`${agent} did not return discovery metadata.`);
  } finally {
    clearTimeout(timer);
    child.kill();
    await child.exited;
  }
}

try {
  for (const agent of ['codex', 'claude', 'opencode', 'pi'] as const) {
    const executable = Bun.which(agent);
    assert(executable, `Install ${agent} before running native plugin checks.`);
    if (agent === 'opencode') {
      const native = join(root, 'native-skills', 'native-check');
      mkdirSync(native, { recursive: true });
      writeFileSync(
        join(native, 'SKILL.md'),
        '---\nname: native-check\ndescription: Native configuration preservation check.\n---\nCheck native configuration.\n',
      );
      const config = join(environment.XDG_CONFIG_HOME, 'opencode');
      mkdirSync(config, { recursive: true });
      writeFileSync(
        join(config, 'opencode.json'),
        JSON.stringify({ skills: { paths: [join(root, 'native-skills')] } }),
      );
    }
    const plugins = new ChatPlugins(registry, agent);
    const launch = await plugins.prepare(
      'smoke',
      { agent, accountId: null, executable, args: [], environment },
      root,
    );
    if (agent === 'codex' || agent === 'pi') {
      const args =
        agent === 'codex'
          ? [...launch.args, 'app-server']
          : [...launch.args, '--mode', 'rpc', '--no-session', '--no-extensions', '--no-mcp'];
      const result = await rpc(executable, args, agent);
      if (agent === 'codex') {
        const response = result as {
          result: {
            data: {
              skills: { name: string; path: string; enabled: boolean }[];
              errors: unknown[];
            }[];
          };
        };
        const entry = response.result.data.find((entry) =>
          entry.skills.some((skill) => skill.name === 'code-simplifier:code-simplifier'),
        );
        assert(entry);
        assert.deepEqual(entry.errors, []);
        const skill = entry.skills.find(
          (skill) => skill.name === 'code-simplifier:code-simplifier',
        )!;
        assert(skill.enabled);
        assert.equal(
          readFileSync(join(dirname(skill.path), 'agents/openai.yaml'), 'utf8'),
          'policy:\n  allow_implicit_invocation: false\n',
        );
        // skills/list does not expose invocation policy; this checks the discovered cache resource.
        console.log(
          'codex: explicit-only policy present in discovered cache; context not measured',
        );
      }
      assert(
        JSON.stringify(result).includes('code-simplifier'),
        `${agent} did not discover the Skill.`,
      );
    } else if (agent === 'opencode') {
      const inspect = async (target: 'skill' | 'config') => {
        const child = Bun.spawn([executable, 'debug', target], {
          cwd: root,
          env: {
            ...environment,
            OPENCODE_CONFIG_CONTENT: launch.environment.HEARTH_TERMINAL_MCP_CONFIG!,
          },
          stdout: 'pipe',
          stderr: 'ignore',
        });
        const timer = setTimeout(() => child.kill(), 20_000);
        try {
          const output = await new Response(child.stdout).text();
          assert.equal(await child.exited, 0);
          return JSON.parse(output);
        } finally {
          clearTimeout(timer);
          child.kill();
          await child.exited;
        }
      };
      const skills = JSON.stringify(await inspect('skill'));
      assert(!skills.includes('code-simplifier'), 'OpenCode must not discover the bundled Skill.');
      assert(skills.includes('native-check'), 'OpenCode lost a native configured skill root.');
      const config = await inspect('config');
      assert.equal(
        config.command['code-simplifier'].template,
        registry.read('hearth.code-simplifier').markdown + '\n\n$ARGUMENTS',
      );
    } else {
      const require = createRequire(new URL('../packages/runtime/package.json', import.meta.url));
      const { query } = await import(require.resolve('@anthropic-ai/claude-agent-sdk'));
      const controller = new AbortController();
      const timer = setTimeout(() => controller.abort(), 20_000);
      const prompt = (async function* () {
        await new Promise<void>((resolve) =>
          controller.signal.addEventListener('abort', () => resolve(), { once: true }),
        );
      })();
      const session = query({
        prompt,
        options: {
          cwd: root,
          env: environment,
          pathToClaudeCodeExecutable: executable,
          settingSources: [],
          persistSession: false,
          allowedTools: [],
          abortController: controller,
          plugins: [{ type: 'local', path: launch.args[1] }],
        },
      });
      try {
        const commands: { name: string }[] = await session.supportedCommands();
        assert(
          commands.some((command) => command.name === 'hearth-code-simplifier:code-simplifier'),
        );
      } finally {
        clearTimeout(timer);
        controller.abort();
        session.close();
      }
    }
    console.log(
      `${agent}: ${agent === 'opencode' ? 'command configured; bundled Skill absent; native Skill preserved' : 'bundled Skill discovered'}`,
    );
  }
} finally {
  rmSync(root, { recursive: true, force: true, maxRetries: 3, retryDelay: 100 });
}
