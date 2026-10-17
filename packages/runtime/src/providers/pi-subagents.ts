import { createHash } from 'node:crypto';
import { StringDecoder } from 'node:string_decoder';
import { constants } from 'node:fs';
import { open } from 'node:fs/promises';
import { isAbsolute, join } from 'node:path';
import type {
  ProviderInstanceConfig,
  ProviderRuntimeEvent,
  ThreadId,
  TurnId,
} from '@hearth/contracts';
import {
  asRecord,
  readString,
  runtimeEvent,
  toolActivityEvent,
  toolPresentation,
  toolItemType,
} from './shared.ts';

type Child = {
  id: string;
  turnId?: TurnId;
  parentAgentId?: string;
  title: string;
  description?: string;
  state: string;
  file?: string;
  offset: number;
  remainder: string;
  summary?: string;
  deadline: number;
  decoder: StringDecoder;
  files: Set<string>;
  tools: Map<string, { name: string; input: unknown }>;
  published?: string;
};
const terminal = (status: string) => ['completed', 'failed', 'canceled'].includes(status);
const statusOf = (value: unknown): string =>
  ['complete', 'completed', 'done', 'success'].includes(String(value).toLowerCase())
    ? 'completed'
    : ['failed', 'error'].includes(String(value).toLowerCase())
      ? 'failed'
      : ['canceled', 'cancelled', 'stopped', 'aborted', 'interrupted'].includes(
            String(value).toLowerCase(),
          )
        ? 'canceled'
        : 'running';
const textOf = (value: unknown): string =>
  typeof value === 'string'
    ? value
    : Array.isArray(value)
      ? value.map((item) => readString(asRecord(item), 'text') ?? '').join('\n')
      : '';

/** Normalizes explicit extension protocols; ordinary tools never imply child ownership. */
export class PiSubagents {
  private readonly children = new Map<string, Child>();
  private readonly aliases = new Map<string, string>();
  private readonly calls = new Map<string, Record<string, unknown>>();
  private readonly grouped = new Set<string>();
  private readonly directories = new Map<string, string>();
  private readonly pendingFiles = new Map<string, string>();
  private timer?: ReturnType<typeof setTimeout>;
  private closed = false;
  private polling = false;

  constructor(
    private readonly config: ProviderInstanceConfig,
    private readonly threadId: ThreadId,
    private readonly emit: (event: ProviderRuntimeEvent) => void,
  ) {}

  handle(value: unknown, turnId?: TurnId): void {
    if (this.closed) return;
    const event = asRecord(value);
    const type = readString(event, 'type');
    const callId = readString(event, 'toolCallId');
    const tool = readString(event, 'toolName');
    if (
      type === 'tool_execution_start' &&
      callId &&
      ['subagent', 'Agent', 'bg_wait', 'get_subagent_result'].includes(tool ?? '')
    ) {
      const args = asRecord(event?.args) ?? {};
      this.calls.set(callId, args);
      if (
        (typeof args.agent === 'string' && typeof args.task === 'string') ||
        (typeof args.subagent_type === 'string' && typeof args.prompt === 'string')
      )
        this.upsert(
          callId,
          {
            title: String(args.agent ?? args.subagent_type),
            description: String(args.description ?? args.task ?? args.prompt),
          },
          turnId,
        );
    }
    if (
      (type === 'tool_execution_update' || type === 'tool_execution_end') &&
      callId &&
      ['subagent', 'Agent', 'bg_wait', 'get_subagent_result'].includes(tool ?? '')
    ) {
      const result = asRecord(event?.result ?? event?.partialResult);
      const details = asRecord(result?.details);
      const args = this.calls.get(callId) ?? {};
      if (type === 'tool_execution_end') this.calls.delete(callId);
      if (!details) {
        if (type === 'tool_execution_end' && event?.isError === true && this.children.has(callId))
          this.settle(callId, 'failed', turnId, textOf(result?.content));
        return;
      }
      const nativeId = readString(details, 'agentId');
      if (nativeId && typeof details.status === 'string') {
        const owner =
          tool === 'Agent' || tool === 'subagent'
            ? callId
            : (this.aliases.get(nativeId) ?? nativeId);
        this.aliases.set(nativeId, owner);
        this.upsert(
          owner,
          {
            title: String(details.subagentType ?? details.displayName ?? 'Agent'),
            description: readString(details, 'description'),
            state: statusOf(details.status),
            summary: readString(details, 'preview') ?? textOf(result?.content),
            file:
              readString(details, 'sessionFile') ??
              readString(details, 'transcriptPath') ??
              /^Output file: (.+)$/m.exec(textOf(result?.content))?.[1] ??
              this.pendingFiles.get(nativeId),
          },
          turnId,
        );
      } else if (['single', 'parallel', 'chain', 'management'].includes(String(details.mode))) {
        const runId = readString(details, 'runId') ?? readString(details, 'asyncId');
        const owner = (runId && this.aliases.get(runId)) || callId;
        if (runId) this.aliases.set(runId, owner);
        if (details.mode === 'parallel' || details.mode === 'chain') this.grouped.add(owner);
        const directory = readString(details, 'asyncDir');
        if (directory && isAbsolute(directory)) this.directories.set(directory, owner);
        const rows = Array.isArray(details.results) ? details.results : [];
        if (!rows.length && directory)
          this.upsert(owner, { title: String(args.agent ?? 'Agent'), state: 'running' }, turnId);
        this.results(owner, rows, turnId);
        if (Array.isArray(details.completions))
          for (const completion of details.completions) {
            const record = asRecord(completion);
            const known = this.aliases.get(String(record?.runId));
            if (known && Array.isArray(record?.results))
              this.results(known, record.results, turnId);
          }
      }
      if (type === 'tool_execution_end' && event?.isError === true)
        this.settle(callId, 'failed', turnId, textOf(result?.content));
    }
    if (type === 'message_end') {
      const message = asRecord(event?.message);
      const details = asRecord(message?.details);
      if (['subagent-notification', 'subagent-update'].includes(String(message?.customType))) {
        const records = [details, ...(Array.isArray(details?.others) ? details.others : [])];
        for (const value of records) {
          const row = asRecord(value);
          const owner = this.aliases.get(String(row?.id));
          if (owner)
            this.upsert(
              owner,
              {
                state: statusOf(row?.status),
                summary: readString(row, 'resultPreview'),
                file: readString(row, 'outputFile'),
              },
              turnId,
            );
        }
      } else if (message?.customType === 'subagent-notify') {
        const text = textOf(message.content);
        const match =
          /^(?:Background tasks?|Detached foreground task) (completed|failed|stopped)/.exec(text);
        if (match) {
          let owner: string | undefined;
          for (const line of text.split('\n')) {
            if (line.startsWith('Retention-managed async directory: ')) {
              owner = this.directories.get(
                line.slice('Retention-managed async directory: '.length),
              );
              if (owner) this.settle(owner, statusOf(match[1]), turnId, text);
            } else if (owner && line.startsWith('Session file: '))
              this.upsert(owner, { file: line.slice('Session file: '.length) }, turnId);
          }
        }
      }
    }
    if (
      type === 'extension_ui_request' &&
      event?.method === 'notify' &&
      typeof event.message === 'string' &&
      event.message.startsWith('HEARTH_CHILD_SESSION ')
    ) {
      try {
        const detail = asRecord(JSON.parse(event.message.slice('HEARTH_CHILD_SESSION '.length)));
        const owner = this.aliases.get(String(detail?.agentId));
        const file = readString(detail, 'file');
        if (owner) this.upsert(owner, { file }, turnId);
        else if (file && typeof detail?.agentId === 'string' && this.pendingFiles.size < 256)
          this.pendingFiles.set(detail.agentId, file);
      } catch {
        /* Ignore malformed extension metadata. */
      }
    }
    this.schedule();
  }

  private settle(owner: string, state: string, turnId?: TurnId, summary?: string): void {
    for (const child of this.children.values())
      if (child.id === owner || child.parentAgentId === owner)
        this.upsert(child.id, { state, summary: child.id === owner ? summary : undefined }, turnId);
  }

  private results(owner: string, values: unknown[], turnId?: TurnId, runState?: string): void {
    for (const [index, value] of values.entries()) {
      const row = asRecord(value);
      if (typeof row?.agent !== 'string') continue;
      if (values.length > 1) this.grouped.add(owner);
      const childId = this.grouped.has(owner) ? `${owner}:${row.index ?? index}` : owner;
      this.upsert(
        childId,
        {
          parentAgentId: childId !== owner && this.children.has(owner) ? owner : undefined,
          title: row.agent,
          description: readString(row, 'task'),
          file: readString(row, 'sessionFile'),
          state:
            runState !== undefined
              ? !terminal(runState)
                ? 'running'
                : runState === 'canceled' || statusOf(row.status) === 'canceled'
                  ? 'canceled'
                  : runState === 'failed' || statusOf(row.status) === 'failed'
                    ? 'failed'
                    : 'completed'
              : typeof row.exitCode === 'number'
                ? row.exitCode === 0
                  ? 'completed'
                  : 'failed'
                : row.success === true
                  ? 'completed'
                  : row.success === false
                    ? 'failed'
                    : statusOf(row.status),
          summary: readString(row, 'finalOutput'),
        },
        turnId,
      );
    }
  }

  private upsert(id: string, update: Partial<Child>, turnId?: TurnId): void {
    let child = this.children.get(id);
    if (!child) {
      if (this.children.size >= 256) {
        const retired = [...this.children.values()].find(
          (value) => terminal(value.state) && !value.file,
        );
        if (!retired) return;
        this.children.delete(retired.id);
        for (const [alias, owner] of this.aliases)
          if (owner === retired.id) this.aliases.delete(alias);
      }
      child = {
        id,
        turnId,
        parentAgentId: update.parentAgentId,
        title: update.title ?? 'Agent',
        state: 'running',
        offset: 0,
        remainder: '',
        deadline: Date.now() + 2 * 60 * 60_000,
        decoder: new StringDecoder('utf8'),
        files: new Set(),
        tools: new Map(),
      };
      this.children.set(id, child);
      child.description = update.description;
      this.publish(child, 'agent.started');
    }
    const previousState = child.state;
    const file = update.file;
    // Only explicitly declared transcript files are read; each record is validated before projection.
    if (
      file &&
      isAbsolute(file) &&
      (file.endsWith('.jsonl') || file.endsWith('.output')) &&
      !child.files.has(file)
    ) {
      child.file = file;
      child.files.add(file);
      child.offset = 0;
      child.remainder = '';
      child.decoder = new StringDecoder('utf8');
    }
    for (const key of ['title', 'description', 'summary'] as const)
      if (update[key] !== undefined) child[key] = update[key];
    if (update.state && !terminal(previousState)) child.state = update.state;
    this.publish(
      child,
      terminal(child.state)
        ? child.state === 'completed'
          ? 'agent.completed'
          : child.state === 'failed'
            ? 'agent.failed'
            : 'agent.canceled'
        : 'agent.updated',
    );
  }

  private publish(child: Child, type: ProviderRuntimeEvent['type']): void {
    if (this.closed) return;
    const signature = JSON.stringify([
      type,
      child.title,
      child.description,
      child.state,
      child.summary,
    ]);
    if (signature === child.published) return;
    child.published = signature;
    this.emit(
      runtimeEvent(
        this.config,
        type,
        {
          title: child.title,
          description: child.description,
          status: child.state,
          progress: child.summary,
        },
        {
          threadId: this.threadId,
          turnId: child.turnId,
          agentId: child.id,
          parentAgentId: child.parentAgentId,
          agentRunId: child.id,
        },
      ),
    );
  }

  private schedule(): void {
    if (this.closed || this.timer) return;
    this.timer = setTimeout(() => {
      this.timer = undefined;
      void this.poll().finally(() => {
        if (
          [...this.children.values()].some(
            (child) => Date.now() < child.deadline && (!terminal(child.state) || child.file),
          )
        )
          this.schedule();
      });
    }, 500);
    this.timer.unref?.();
  }

  /** Reads bounded chunks; partial JSONL records are retained for the next poll. */
  async poll(): Promise<void> {
    if (this.closed || this.polling) return;
    this.polling = true;
    try {
      for (const [directory, owner] of this.directories) {
        const child = this.children.get(owner);
        if (!child || Date.now() > child.deadline) {
          this.directories.delete(directory);
          continue;
        }
        if (terminal(child.state)) continue;
        try {
          const file = await open(
            join(directory, 'status.json'),
            constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK,
          );
          try {
            const stat = await file.stat();
            if (!stat.isFile() || stat.size > 1024 * 1024) continue;
            const status = asRecord(JSON.parse(await file.readFile('utf8')));
            const state = statusOf(status?.state);
            // A finished step does not settle its run while finalization is still pending.
            if (Array.isArray(status?.steps))
              this.results(owner, status.steps, child.turnId, state);
            if (terminal(state)) this.settle(owner, state, child.turnId);
            else this.upsert(owner, { state }, child.turnId);
          } finally {
            await file.close();
          }
        } catch {
          /* Status files may not exist until the child starts. */
        }
      }
      for (const child of this.children.values()) {
        if (this.closed || !child.file || Date.now() > child.deadline) continue;
        try {
          const file = await open(
            child.file,
            constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK,
          );
          try {
            const stat = await file.stat();
            if (!stat.isFile() || stat.size < child.offset) {
              child.file = undefined;
              continue;
            }
            const bytes = Buffer.alloc(Math.min(1024 * 1024, stat.size - child.offset));
            const read = await file.read(bytes, 0, bytes.length, child.offset);
            child.offset += read.bytesRead;
            const lines = (
              child.remainder + child.decoder.write(bytes.subarray(0, read.bytesRead))
            ).split('\n');
            child.remainder = lines.pop() ?? '';
            if (child.remainder.length > 2 * 1024 * 1024) {
              child.file = undefined;
              continue;
            }
            for (const line of lines) {
              try {
                this.project(child, JSON.parse(line));
              } catch {
                /* A malformed entry does not invalidate the transcript. */
              }
            }
            if (terminal(child.state) && child.offset === stat.size) {
              child.file = undefined;
              child.published = undefined;
              this.publish(
                child,
                child.state === 'completed'
                  ? 'agent.completed'
                  : child.state === 'failed'
                    ? 'agent.failed'
                    : 'agent.canceled',
              );
            }
          } finally {
            await file.close();
          }
        } catch {
          /* A declared transcript can arrive after its task declaration. */
        }
      }
    } finally {
      this.polling = false;
    }
  }

  private project(child: Child, value: unknown): void {
    if (this.closed) return;
    const entry = asRecord(value);
    const message = asRecord(entry?.message);
    const sidechain =
      entry?.isSidechain === true && this.aliases.get(String(entry.agentId)) === child.id;
    const entryId =
      readString(entry, 'id') ??
      (sidechain ? createHash('sha256').update(JSON.stringify(value)).digest('hex') : undefined);
    if (!entryId || (!sidechain && entry?.type !== 'message') || !message) return;
    const metadata = {
      threadId: this.threadId,
      turnId: child.turnId,
      agentId: child.id,
      agentRunId: child.id,
    };
    if (message.role === 'assistant' && Array.isArray(message.content))
      for (const [index, value] of message.content.entries()) {
        const block = asRecord(value);
        if (block?.type === 'text' || block?.type === 'thinking')
          this.emit(
            runtimeEvent(
              this.config,
              'content.completed',
              {
                blockId: `${entryId}:${index}`,
                stream: block.type === 'thinking' ? 'reasoning' : 'assistant',
                delta: block.text ?? block.thinking ?? '',
              },
              metadata,
            ),
          );
        else if (
          (block?.type === 'toolCall' || block?.type === 'tool_use') &&
          typeof block.name === 'string'
        ) {
          child.tools.set(String(block.id), {
            name: block.name,
            input: block.arguments ?? block.input,
          });
          this.emit(
            toolActivityEvent(
              this.config,
              'item.started',
              {
                toolName: block.name,
                toolCallId: String(block.id),
                itemType: toolItemType(block.name),
                ...toolPresentation(block.name, block.arguments ?? block.input),
                status: 'inProgress',
              },
              { ...metadata, itemId: String(block.id) },
            ),
          );
        }
      }
    if (sidechain && message.role === 'user' && Array.isArray(message.content))
      for (const value of message.content) {
        const block = asRecord(value);
        if (block?.type === 'tool_result' && typeof block.tool_use_id === 'string') {
          const tool = child.tools.get(block.tool_use_id);
          const name = tool?.name ?? 'Tool';
          this.emit(
            toolActivityEvent(
              this.config,
              'item.completed',
              {
                toolName: name,
                toolCallId: block.tool_use_id,
                itemType: toolItemType(name),
                ...toolPresentation(name, tool?.input ?? {}),
                status: block.is_error ? 'failed' : 'completed',
                detail: textOf(block.content),
              },
              { ...metadata, itemId: block.tool_use_id },
            ),
          );
          child.tools.delete(block.tool_use_id);
        }
      }
    if (message.role === 'toolResult') {
      const tool = child.tools.get(String(message.toolCallId));
      const name = tool?.name ?? String(message.toolName ?? 'Tool');
      this.emit(
        toolActivityEvent(
          this.config,
          'item.completed',
          {
            toolName: name,
            toolCallId: String(message.toolCallId),
            itemType: toolItemType(name),
            ...toolPresentation(name, tool?.input ?? {}),
            status: message.isError ? 'failed' : 'completed',
            detail: textOf(message.content),
          },
          { ...metadata, itemId: String(message.toolCallId) },
        ),
      );
      child.tools.delete(String(message.toolCallId));
    }
  }

  close(): void {
    this.closed = true;
    if (this.timer) clearTimeout(this.timer);
    this.children.clear();
    this.calls.clear();
    this.aliases.clear();
    this.directories.clear();
    this.pendingFiles.clear();
    this.grouped.clear();
  }
}
