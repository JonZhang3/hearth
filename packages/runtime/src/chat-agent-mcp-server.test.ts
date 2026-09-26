import { describe, expect, test } from 'bun:test';
import { Client } from '@modelcontextprotocol/sdk/client/index.js';
import { StreamableHTTPClientTransport } from '@modelcontextprotocol/sdk/client/streamableHttp.js';
import { ThreadIdSchema } from '@hearth/contracts';
import { ChatAgentMcpServer } from './chat-agent-mcp-server.ts';

describe('managed Chat Agent MCP server', () => {
  test('scopes tool execution to the parent Thread encoded by the endpoint', async () => {
    const calls: unknown[] = [];
    const server = new ChatAgentMcpServer(async (threadId, tool, input) => {
      calls.push({ threadId, tool, input });
      return { id: 'child-1', status: 'pending' };
    });
    const threadId = ThreadIdSchema.parse('parent-1');
    const client = new Client({ name: 'test', version: '1.0.0' });
    const transport = new StreamableHTTPClientTransport(new URL(await server.endpoint(threadId)));
    try {
      await client.connect(transport);
      const tools = await client.listTools();
      expect(tools.tools.map(({ name }) => name)).toEqual([
        'create_agent',
        'send_agent_input',
        'list_agents',
        'manage_agent',
      ]);
      const result = await client.callTool({
        name: 'create_agent',
        arguments: { title: 'Review', prompt: 'Review the current changes.' },
      });
      expect(result.isError).not.toBe(true);
      expect(calls).toEqual([
        {
          threadId,
          tool: 'create_agent',
          input: { title: 'Review', prompt: 'Review the current changes.' },
        },
      ]);
    } finally {
      await client.close();
      await server.close();
    }
  });
});
