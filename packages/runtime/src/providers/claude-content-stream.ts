import { asRecord, readString } from './shared';

type Stream = 'assistant' | 'reasoning';
interface Block {
  index: number;
  stream: Stream;
  text: string;
  published: boolean;
  stopped: boolean;
  reconciled: boolean;
}
interface Message {
  id: string;
  blocks: Map<number, Block>;
  snapshots: Set<string>;
  stopped: boolean;
}
export interface ClaudeContentUpdate {
  type: 'content.delta' | 'content.completed';
  itemId: string;
  blockId: string;
  stream: Stream;
  delta: string;
  snapshotIndex?: number;
}

function fragment(value: unknown): { stream: Stream; text: string } | undefined {
  const block = asRecord(value);
  if (block?.type === 'text' || block?.type === 'text_delta') {
    const text = readString(block, 'text');
    if (text !== undefined) return { stream: 'assistant', text };
  }
  if (block?.type === 'thinking' || block?.type === 'thinking_delta') {
    const text = readString(block, 'thinking');
    if (text !== undefined) return { stream: 'reasoning', text };
  }
}

/** Reconciles block snapshots with native stream indices within one Turn and agent. */
export class ClaudeContentStream {
  private readonly messages = new Map<string, Message>();
  private activeMessageId?: string;
  private sequence = 0;

  consume(record: Record<string, unknown>): ClaudeContentUpdate[] {
    const updates: ClaudeContentUpdate[] = [];
    if (record.type === 'stream_event') {
      const event = asRecord(record.event) ?? {};
      const nativeId = readString(asRecord(event.message), 'id');
      if (event.type === 'message_start') {
        this.activeMessageId = nativeId ?? `claude-message-${++this.sequence}`;
        this.message(this.activeMessageId);
        return updates;
      }
      const message = this.message(nativeId ?? this.activeMessageId);
      const index = typeof event.index === 'number' ? event.index : 0;
      if (event.type === 'message_stop') {
        for (const block of message.blocks.values()) this.complete(message, block, updates);
        message.stopped = true;
      } else if (event.type === 'content_block_stop') {
        const block = message.blocks.get(index);
        if (block) this.complete(message, block, updates);
      } else if (event.type === 'content_block_start' || event.type === 'content_block_delta') {
        if (message.stopped) return updates;
        const value = fragment(
          event.type === 'content_block_start' ? event.content_block : event.delta,
        );
        if (!value) return updates;
        const block = message.blocks.get(index) ?? this.block(message, index, value.stream);
        // A completed snapshot or stop boundary is authoritative over late deltas.
        if (block.stopped) return updates;
        block.text += value.text;
        if (block.text.trim()) {
          updates.push(
            this.update(message, block, 'content.delta', block.published ? value.text : block.text),
          );
          block.published = true;
        }
      }
      return updates;
    }
    if (record.type !== 'assistant') return updates;
    const body = asRecord(record.message);
    const message = this.message(
      readString(body, 'id') ?? this.activeMessageId ?? readString(record, 'uuid'),
    );
    const uuid = readString(record, 'uuid');
    if (uuid && message.snapshots.has(uuid)) return updates;
    if (uuid) message.snapshots.add(uuid);
    const content = Array.isArray(body?.content) ? body.content : [];
    const used = new Set<Block>();
    for (const [snapshotIndex, value] of content.entries()) {
      const part = fragment(value);
      if (!part) continue;
      const candidates = [...message.blocks.values()].filter(
        (block) => block.stream === part.stream && !used.has(block),
      );
      // SDK assistant entries can contain only the just-finished block. Their local
      // array offsets are not native content_block indices (e.g. text after thinking).
      const matches = (block: Block) =>
        block.text === part.text || (!block.reconciled && part.text.startsWith(block.text));
      const block =
        candidates.find((block) => !block.reconciled && matches(block)) ??
        candidates.find((block) => (content.length > 1 || !uuid) && block.text === part.text) ??
        candidates.find((block) => !block.reconciled) ??
        this.block(message, Math.max(-1, ...message.blocks.keys()) + 1, part.stream);
      used.add(block);
      const changed = block.text !== part.text;
      // Empty/redacted snapshots must not erase reasoning that was actually streamed.
      if (part.text.trim()) block.text = part.text;
      if (changed && part.text.trim()) block.stopped = false;
      block.reconciled = true;
      const previousLength = updates.length;
      this.complete(message, block, updates);
      if (updates.length > previousLength)
        updates[updates.length - 1]!.snapshotIndex = snapshotIndex;
    }
    return updates;
  }

  private message(id?: string): Message {
    const key = id ?? `claude-message-${++this.sequence}`;
    this.activeMessageId = key;
    let message = this.messages.get(key);
    if (!message) {
      message = { id: key, blocks: new Map(), snapshots: new Set(), stopped: false };
      this.messages.set(key, message);
    }
    return message;
  }

  private block(message: Message, index: number, stream: Stream): Block {
    const block = { index, stream, text: '', published: false, stopped: false, reconciled: false };
    message.blocks.set(index, block);
    return block;
  }

  private complete(message: Message, block: Block, updates: ClaudeContentUpdate[]): void {
    if (block.stopped) return;
    block.stopped = true;
    if (!block.text.trim()) return;
    block.published = true;
    updates.push(this.update(message, block, 'content.completed', block.text));
  }

  private update(
    message: Message,
    block: Block,
    type: ClaudeContentUpdate['type'],
    delta: string,
  ): ClaudeContentUpdate {
    return {
      type,
      itemId: message.id,
      blockId: `${message.id}:${block.index}`,
      stream: block.stream,
      delta,
    };
  }
}
