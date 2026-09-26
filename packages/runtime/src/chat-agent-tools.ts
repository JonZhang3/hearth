import { z } from 'zod';
import type { ThreadId } from '@hearth/contracts';

const agentId = z.string().min(1).describe('The managed agent identifier.');

/** Declares each managed Agent tool once so every Provider transport presents identical tools. */
export const CHAT_AGENT_TOOLS = [
  {
    name: 'create_agent',
    label: 'Create Agent',
    description:
      'Create a managed child agent for a focused task. The child runs independently and reports completion back to this conversation.',
    shape: {
      title: z.string().min(1).describe('A short task title.'),
      prompt: z.string().min(1).describe('Complete instructions for the child agent.'),
    },
  },
  {
    name: 'send_agent_input',
    label: 'Send Agent Input',
    description: 'Queue additional instructions for a managed child agent.',
    shape: {
      agent_id: agentId,
      prompt: z.string().min(1).describe('Additional instructions for the child agent.'),
    },
  },
  {
    name: 'list_agents',
    label: 'List Agents',
    description: 'List managed child agents and their current status.',
    shape: {},
  },
  {
    name: 'manage_agent',
    label: 'Manage Agent',
    description: 'Stop, detach, or archive a managed child agent.',
    shape: { agent_id: agentId, action: z.enum(['cancel', 'detach', 'archive']) },
  },
] as const;

export type ChatAgentToolName = (typeof CHAT_AGENT_TOOLS)[number]['name'];

export type ChatAgentToolExecutor = (
  parentThreadId: ThreadId,
  tool: ChatAgentToolName,
  input: Record<string, unknown>,
) => Promise<unknown>;

/** Host entry points every Provider adapter uses to expose managed Agent tools. */
export interface ChatAgentToolBridge {
  execute: ChatAgentToolExecutor;
  /** Resolves a thread-scoped remote MCP endpoint for Providers that cannot host tools in-process. */
  mcpEndpoint: (parentThreadId: ThreadId) => Promise<string>;
}

export function isChatAgentToolName(name: string | undefined): name is ChatAgentToolName {
  return CHAT_AGENT_TOOLS.some((tool) => tool.name === name);
}

/** JSON Schema form of a tool input for transports that do not accept zod. */
export function chatAgentToolJsonSchema(tool: (typeof CHAT_AGENT_TOOLS)[number]) {
  return z.toJSONSchema(z.object(tool.shape).strict());
}

/** Runs one tool call and renders its result or failure as model-facing text. */
export async function runChatAgentTool(
  execute: ChatAgentToolExecutor,
  parentThreadId: ThreadId,
  tool: ChatAgentToolName,
  input: Record<string, unknown>,
): Promise<{ text: string; isError: boolean; result?: unknown }> {
  try {
    const result = await execute(parentThreadId, tool, input);
    return { text: JSON.stringify(result, null, 2), isError: false, result };
  } catch (error) {
    return { text: error instanceof Error ? error.message : String(error), isError: true };
  }
}
