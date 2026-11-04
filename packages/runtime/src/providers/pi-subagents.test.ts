import { expect, test } from 'bun:test';
import { mkdtemp, writeFile, rm, symlink } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import {
  ProviderInstanceConfigSchema,
  ThreadIdSchema,
  TurnIdSchema,
  ProviderRuntimeEventSchema,
} from '@hearth/contracts';
import { PiSubagents } from './pi-subagents';

function fixture() {
  const events: any[] = [];
  const mapper = new PiSubagents(
    ProviderInstanceConfigSchema.parse({
      instanceId: 'pi',
      kind: 'pi',
      displayName: 'Pi',
      enabled: true,
      binaryPath: 'pi',
    }),
    ThreadIdSchema.parse('parent'),
    (event) => events.push(ProviderRuntimeEventSchema.parse(event)),
  );
  return {
    events,
    mapper,
    send: (event: unknown) => mapper.handle(event, TurnIdSchema.parse('turn')),
  };
}

test('unknown tool shapes and unowned notifications do not create agents', () => {
  const f = fixture();
  try {
    f.send({
      type: 'tool_execution_end',
      toolName: 'bash',
      result: { details: { agentId: 'other', status: 'completed' } },
    });
    f.send({
      type: 'tool_execution_start',
      toolName: 'subagent',
      toolCallId: 'unknown',
      args: { command: 'echo done' },
    });
    f.send({
      type: 'message_end',
      message: {
        customType: 'subagent-notification',
        details: { id: 'unknown', status: 'completed' },
      },
    });
    expect(f.events).toHaveLength(0);
  } finally {
    f.mapper.close();
  }
});

test('declared sidechain output is parsed as structured records and symlinks are rejected', async () => {
  const f = fixture();
  const directory = await mkdtemp(join(tmpdir(), 'hearth-child-output-'));
  try {
    const file = join(directory, 'child.output');
    await writeFile(
      file,
      JSON.stringify({
        isSidechain: true,
        agentId: 'native',
        type: 'assistant',
        message: { role: 'assistant', content: [{ type: 'text', text: 'Output' }] },
      }) + '\n',
    );
    const link = join(directory, 'link.output');
    await symlink(file, link);
    f.send({
      type: 'tool_execution_end',
      toolName: 'Agent',
      toolCallId: 'call',
      result: { details: { agentId: 'native', status: 'background', transcriptPath: link } },
    });
    await f.mapper.poll();
    expect(f.events.filter((e) => e.type === 'content.completed')).toHaveLength(0);
    f.send({
      type: 'message_end',
      message: {
        customType: 'subagent-update',
        details: { id: 'native', status: 'completed', outputFile: file },
      },
    });
    await f.mapper.poll();
    expect(f.events.filter((e) => e.type === 'content.completed')).toHaveLength(1);
  } finally {
    f.mapper.close();
    await rm(directory, { recursive: true, force: true });
  }
});
