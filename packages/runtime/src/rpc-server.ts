import {
  RuntimeRequestSchema,
  type RuntimeEventEnvelope,
  type RuntimeResponse,
} from '@hearth/contracts';
import { toRuntimeError } from './errors';
import type { RuntimeHost } from './host';

export interface RuntimeMessagePort {
  postMessage(message: unknown): void;
  on(event: 'message' | 'close', listener: (value: any) => void): unknown;
  start?(): void;
  close?(): void;
}

export class RuntimeRpcServer {
  private eventTask?: Promise<void>;

  constructor(
    private readonly host: RuntimeHost,
    private readonly port: RuntimeMessagePort,
  ) {}

  start(): void {
    this.port.on('message', (messageEvent: unknown) => {
      const value =
        messageEvent && typeof messageEvent === 'object' && 'data' in messageEvent
          ? (messageEvent as { data: unknown }).data
          : messageEvent;
      void this.respond(value);
    });
    this.port.start?.();
    this.eventTask = this.forwardEvents();
  }

  private async respond(value: unknown): Promise<void> {
    const parsed = RuntimeRequestSchema.safeParse(value);
    if (!parsed.success) {
      const id =
        value &&
        typeof value === 'object' &&
        'id' in value &&
        typeof (value as { id: unknown }).id === 'string'
          ? (value as { id: string }).id
          : 'invalid';
      this.port.postMessage({
        kind: 'response',
        id,
        ok: false,
        error: { code: 'INVALID_REQUEST', message: parsed.error.message, retryable: false },
      } satisfies RuntimeResponse);
      return;
    }
    try {
      const result = await this.host.handle(parsed.data);
      this.port.postMessage({
        kind: 'response',
        id: parsed.data.id,
        ok: true,
        result,
      } satisfies RuntimeResponse);
    } catch (error) {
      this.port.postMessage({
        kind: 'response',
        id: parsed.data.id,
        ok: false,
        error: toRuntimeError(error),
      } satisfies RuntimeResponse);
    }
  }

  private async forwardEvents(): Promise<void> {
    for await (const event of this.host.events.subscribe())
      this.port.postMessage(event satisfies RuntimeEventEnvelope);
  }

  close(): void {
    this.port.close?.();
  }
}
