import { expect, test } from 'bun:test';
import { mkdtemp, writeFile, appendFile, rm, symlink } from 'node:fs/promises';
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

for (const [extension, tool] of [
  ['tintinweb-pi-subagents', 'Agent'],
  ['gotgenes-pi-subagents', 'subagent'],
]) {
  test(`${extension} keeps background children running until their notification`, () => {
    const f = fixture();
    try {
      f.send({
        type: 'tool_execution_start',
        toolName: tool,
        toolCallId: 'call',
        args: { subagent_type: 'explorer', prompt: 'Inspect files', run_in_background: true },
      });
      f.send({
        type: 'tool_execution_end',
        toolName: tool,
        toolCallId: 'call',
        result: { details: { agentId: 'native', status: 'background', subagentType: 'explorer' } },
      });
      expect(f.events.filter((e) => e.type === 'agent.completed')).toHaveLength(0);
      f.send({
        type: 'message_end',
        message: {
          role: 'custom',
          customType: 'subagent-notification',
          details: { id: 'native', status: 'completed', resultPreview: 'Inspected files' },
        },
      });
      expect(f.events.at(-1)).toMatchObject({
        type: 'agent.completed',
        agentId: 'call',
        turnId: 'turn',
        payload: { progress: 'Inspected files' },
      });
      const count = f.events.length;
      f.send({
        type: 'message_end',
        message: {
          role: 'custom',
          customType: 'subagent-notification',
          details: { id: 'native', status: 'completed', resultPreview: 'Inspected files' },
        },
      });
      expect(f.events.length).toBe(count);
    } finally {
      f.mapper.close();
    }
  });
}

test('pi-subagents correlates background wait results to the original execution', () => {
  const f = fixture();
  try {
    f.send({
      type: 'tool_execution_start',
      toolName: 'subagent',
      toolCallId: 'spawn',
      args: { agent: 'reader', task: 'Inspect', async: true },
    });
    f.send({
      type: 'tool_execution_end',
      toolName: 'subagent',
      toolCallId: 'spawn',
      result: {
        details: {
          mode: 'single',
          runId: 'run',
          asyncId: 'run',
          asyncDir: '/tmp/hearth-test-child',
          results: [],
        },
      },
    });
    expect(f.events.at(-1).payload.status).toBe('running');
    f.send({
      type: 'tool_execution_end',
      toolName: 'bg_wait',
      toolCallId: 'wait',
      result: {
        details: {
          mode: 'management',
          completions: [
            { runId: 'run', results: [{ agent: 'reader', exitCode: 0, finalOutput: 'Done' }] },
          ],
        },
      },
    });
    expect(f.events.at(-1)).toMatchObject({
      type: 'agent.completed',
      agentId: 'spawn',
      payload: { progress: 'Done' },
    });
    expect(new Set(f.events.map((e) => e.agentId)).size).toBe(1);
  } finally {
    f.mapper.close();
  }
});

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

test('declared child transcripts preserve partial records and stop reading after close', async () => {
  const f = fixture();
  const directory = await mkdtemp(join(tmpdir(), 'hearth-child-stream-'));
  const file = join(directory, 'child.jsonl');
  try {
    const row = JSON.stringify({
      type: 'message',
      id: 'entry',
      message: { role: 'assistant', content: [{ type: 'text', text: 'Child answer' }] },
    });
    await writeFile(file, row.slice(0, 35));
    f.send({
      type: 'tool_execution_end',
      toolName: 'subagent',
      toolCallId: 'spawn',
      result: { details: { mode: 'single', results: [{ agent: 'reader', sessionFile: file }] } },
    });
    await f.mapper.poll();
    expect(f.events.filter((e) => e.type === 'content.completed')).toHaveLength(0);
    await appendFile(file, row.slice(35) + '\n');
    await f.mapper.poll();
    await f.mapper.poll();
    expect(f.events.filter((e) => e.type === 'content.completed')).toEqual([
      expect.objectContaining({
        agentId: 'spawn',
        turnId: 'turn',
        payload: { blockId: 'entry:0', stream: 'assistant', delta: 'Child answer' },
      }),
    ]);
    f.mapper.close();
    await appendFile(file, row + '\n');
    await f.mapper.poll();
    expect(f.events.filter((e) => e.type === 'content.completed')).toHaveLength(1);
  } finally {
    f.mapper.close();
    await rm(directory, { recursive: true, force: true });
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

test('failed spawn calls settle their child without a structured result', () => {
  const f = fixture();
  try {
    f.send({
      type: 'tool_execution_start',
      toolName: 'subagent',
      toolCallId: 'spawn',
      args: { agent: 'reader', task: 'Inspect' },
    });
    f.send({
      type: 'tool_execution_end',
      toolName: 'subagent',
      toolCallId: 'spawn',
      isError: true,
      result: { content: [{ type: 'text', text: 'Unavailable model' }] },
    });
    expect(f.events.at(-1)).toMatchObject({
      type: 'agent.failed',
      agentId: 'spawn',
      payload: { progress: 'Unavailable model' },
    });
  } finally {
    f.mapper.close();
  }
});

for (const [state, expected] of [
  ['complete', 'completed'],
  ['failed', 'failed'],
  ['stopped', 'canceled'],
]) {
  test(`async run ${state} settles every running step`, async () => {
    const f = fixture();
    const directory = await mkdtemp(join(tmpdir(), 'hearth-child-status-'));
    try {
      f.send({
        type: 'tool_execution_end',
        toolName: 'subagent',
        toolCallId: 'spawn',
        result: { details: { mode: 'parallel', asyncDir: directory, results: [] } },
      });
      await writeFile(
        join(directory, 'status.json'),
        JSON.stringify({
          state,
          steps: [
            { agent: 'one', status: 'running' },
            { agent: 'two', status: 'running' },
          ],
        }),
      );
      await f.mapper.poll();
      await f.mapper.poll();
      for (const id of ['spawn', 'spawn:0', 'spawn:1'])
        expect(f.events.filter((e) => e.agentId === id).at(-1)?.payload.status).toBe(expected);
    } finally {
      f.mapper.close();
      await rm(directory, { recursive: true, force: true });
    }
  });
}

test('structured empty spawn errors settle the existing child', () => {
  const f = fixture();
  try {
    f.send({
      type: 'tool_execution_start',
      toolName: 'subagent',
      toolCallId: 'spawn',
      args: { agent: 'reader', task: 'Inspect' },
    });
    f.send({
      type: 'tool_execution_end',
      toolName: 'subagent',
      toolCallId: 'spawn',
      isError: true,
      result: {
        details: { mode: 'single', results: [] },
        content: [{ type: 'text', text: 'Unavailable model' }],
      },
    });
    expect(f.events.at(-1)).toMatchObject({ type: 'agent.failed', agentId: 'spawn' });
  } finally {
    f.mapper.close();
  }
});

test('sidechain results retain the original file and command presentation', async () => {
  const f = fixture();
  const directory = await mkdtemp(join(tmpdir(), 'hearth-child-tools-'));
  try {
    const file = join(directory, 'child.output');
    const rows = [
      {
        role: 'assistant',
        content: [
          { type: 'tool_use', id: 'read', name: 'Read', input: { file_path: '/tmp/file.ts' } },
          { type: 'tool_use', id: 'shell', name: 'Bash', input: { command: 'pwd' } },
        ],
      },
      {
        role: 'user',
        content: [
          { type: 'tool_result', tool_use_id: 'read', content: 'contents' },
          { type: 'tool_result', tool_use_id: 'shell', content: 'error', is_error: true },
        ],
      },
    ];
    await writeFile(
      file,
      rows
        .map((message) =>
          JSON.stringify({
            isSidechain: true,
            agentId: 'native',
            message,
          }),
        )
        .join('\n') + '\n',
    );
    f.send({
      type: 'tool_execution_end',
      toolName: 'Agent',
      toolCallId: 'spawn',
      result: { details: { agentId: 'native', status: 'background', transcriptPath: file } },
    });
    await f.mapper.poll();
    for (const id of ['read', 'shell']) {
      const start = f.events.find((e) => e.type === 'item.started' && e.itemId === id);
      const end = f.events.find((e) => e.type === 'item.completed' && e.itemId === id);
      expect(start).toBeDefined();
      const { status, ...presentation } = start.payload;
      expect(end.payload).toMatchObject(presentation);
      expect(end.payload.status).toBe(id === 'shell' ? 'failed' : 'completed');
    }
  } finally {
    f.mapper.close();
    await rm(directory, { recursive: true, force: true });
  }
});

for (const [state, expected] of [
  ['failed', 'failed'],
  ['stopped', 'canceled'],
  ['complete', 'completed'],
]) {
  test(`single async run uses ${state} after its step finishes`, async () => {
    const f = fixture();
    const directory = await mkdtemp(join(tmpdir(), 'hearth-child-finalization-'));
    try {
      f.send({
        type: 'tool_execution_end',
        toolName: 'subagent',
        toolCallId: 'spawn',
        result: { details: { mode: 'single', asyncDir: directory, results: [] } },
      });
      const statusFile = join(directory, 'status.json');
      await writeFile(
        statusFile,
        JSON.stringify({
          state: 'running',
          steps: [{ agent: 'reader', status: 'complete' }],
        }),
      );
      await f.mapper.poll();
      expect(f.events.at(-1).payload.status).toBe('running');
      await writeFile(
        statusFile,
        JSON.stringify({
          state,
          steps: [{ agent: 'reader', status: 'complete' }],
        }),
      );
      await f.mapper.poll();
      expect(f.events.at(-1).payload.status).toBe(expected);
    } finally {
      f.mapper.close();
      await rm(directory, { recursive: true, force: true });
    }
  });
}
