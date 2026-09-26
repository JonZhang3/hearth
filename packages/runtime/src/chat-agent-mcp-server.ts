import { randomUUID } from 'node:crypto';
import type { Server } from 'node:http';
import { McpServer } from '@modelcontextprotocol/sdk/server/mcp.js';
import { StreamableHTTPServerTransport } from '@modelcontextprotocol/sdk/server/streamableHttp.js';
import { createMcpExpressApp } from '@modelcontextprotocol/sdk/server/express.js';
import type { ThreadId } from '@hearth/contracts';
import {
  CHAT_AGENT_TOOLS,
  runChatAgentTool,
  type ChatAgentToolExecutor,
} from './chat-agent-tools.ts';

type TransportRequest = Parameters<StreamableHTTPServerTransport['handleRequest']>[0];
type TransportResponse = Parameters<StreamableHTTPServerTransport['handleRequest']>[1];

interface McpHttpRequest extends TransportRequest {
  params: Record<string, string>;
  body: unknown;
}

interface McpHttpResponse extends TransportResponse {
  status(code: number): McpHttpResponse;
  json(value: unknown): void;
}

/** Hosts thread-scoped managed Agent tools for Providers that require remote MCP. */
export class ChatAgentMcpServer {
  private readonly tokens = new Map<string, ThreadId>();
  private readonly tokenByThread = new Map<ThreadId, string>();
  private server?: Server;
  private port?: number;
  private starting?: Promise<void>;

  constructor(private readonly execute: ChatAgentToolExecutor) {}

  /** Binds the loopback listener once; only remote-MCP Providers ever trigger it. */
  start(): Promise<void> {
    this.starting ??= this.listen().catch((error: unknown) => {
      this.starting = undefined;
      throw error;
    });
    return this.starting;
  }

  private async listen(): Promise<void> {
    const app = createMcpExpressApp({ host: '127.0.0.1' });
    app.post('/mcp/:token', async (request: McpHttpRequest, response: McpHttpResponse) => {
      const threadId = this.tokens.get(String(request.params.token));
      if (!threadId) {
        response.status(404).end();
        return;
      }
      const server = this.createServer(threadId);
      const transport = new StreamableHTTPServerTransport({ sessionIdGenerator: undefined });
      try {
        await server.connect(transport);
        await transport.handleRequest(request, response, request.body);
      } catch (error) {
        if (!response.headersSent)
          response.status(500).json({
            jsonrpc: '2.0',
            error: {
              code: -32603,
              message: error instanceof Error ? error.message : String(error),
            },
            id: null,
          });
      } finally {
        await transport.close().catch(() => undefined);
        await server.close().catch(() => undefined);
      }
    });
    app.get('/mcp/:token', (_request: McpHttpRequest, response: McpHttpResponse) =>
      response.status(405).end(),
    );
    app.delete('/mcp/:token', (_request: McpHttpRequest, response: McpHttpResponse) =>
      response.status(405).end(),
    );
    this.server = await new Promise<Server>((resolve, reject) => {
      const server = app.listen(0, '127.0.0.1', () => resolve(server));
      server.once('error', reject);
    });
    const address = this.server.address();
    if (!address || typeof address === 'string')
      throw new Error('Managed Agent tool server failed to bind.');
    this.port = address.port;
  }

  async endpoint(threadId: ThreadId): Promise<string> {
    await this.start();
    let token = this.tokenByThread.get(threadId);
    if (!token) {
      token = randomUUID();
      this.tokenByThread.set(threadId, token);
      this.tokens.set(token, threadId);
    }
    return `http://127.0.0.1:${this.port}/mcp/${token}`;
  }

  async close(): Promise<void> {
    const server = this.server;
    this.server = undefined;
    this.port = undefined;
    this.starting = undefined;
    this.tokens.clear();
    this.tokenByThread.clear();
    if (server)
      await new Promise<void>((resolve, reject) =>
        server.close((error) => (error ? reject(error) : resolve())),
      );
  }

  private createServer(threadId: ThreadId): McpServer {
    const server = new McpServer({ name: 'hearth-agents', version: '1.0.0' });
    for (const tool of CHAT_AGENT_TOOLS)
      server.registerTool(
        tool.name,
        { description: tool.description, inputSchema: tool.shape },
        async (input: Record<string, unknown>) => {
          const { text, isError } = await runChatAgentTool(
            this.execute,
            threadId,
            tool.name,
            input,
          );
          return { content: [{ type: 'text' as const, text }], ...(isError ? { isError } : {}) };
        },
      );
    return server;
  }
}
