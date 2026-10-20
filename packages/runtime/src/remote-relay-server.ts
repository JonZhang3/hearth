import type { Duplex } from 'node:stream';
import { homedir } from 'node:os';
import {
  RuntimeRequestSchema,
  parseRuntimeResult,
  type RuntimeRequest,
  type RuntimeResponse,
  type RemoteRelayHello,
  RemoteRelayControlSchema,
} from '@hearth/contracts';
import type { RuntimeEventBus } from './event-bus.ts';
import { encodeRemoteFrame, RemoteFrameDecoder } from './remote-frame.ts';
import { RemoteOperationStore } from './remote-operation-store.ts';
import { toRuntimeError, HearthRuntimeError } from './errors.ts';

export interface RemoteRelayHost {
  events: Pick<RuntimeEventBus, 'on'>;
  handle(request: RuntimeRequest): Promise<unknown>;
}

/** Restricts the SSH relay to host-owned services; desktop native APIs stay outside this boundary. */
export function isRemoteRelayMethod(method: string): boolean {
  if (method === 'plugins.sync') return true;
  if (['sshRelay.stop', 'sshRelay.status', 'sshRelay.stopIfIdle'].includes(method)) return true;
  return (
    /^(project\.(list|add|clone|create|sync|directory\.(?:list|resolve)|icon\.read|remove\.inspect)|workspace\.(createOptions|references\.search|create|update|remove(?:\.inspect)?|detach\.inspect)|workspaceSession\.(get|update|listAgentSummaries|agentSnapshot|agentHistory)|files\.(listDirectory|read|writeText|writeTextConditional|createEntry|renameEntry|copyEntry|search|watch|unwatch|resolveReference|resolveReferences)|git\.|chat\.|provider\.|terminal\.|browser\.localServers\.list|script\.)$/.test(
      method,
    ) ||
    /^files\.preview\.(open|read|close|closeOwner)$/.test(method) ||
    /^files\.external\.(inspect|open|preview|close)$/.test(method) ||
    /^(git|chat|provider|terminal|script)\./.test(method)
  );
}

/** Detaching a channel never shuts down the host or its owned processes. */
export class RemoteRelayServer {
  private readonly host: RemoteRelayHost;
  private readonly receipts: RemoteOperationStore;
  private readonly hello: RemoteRelayHello;
  private active = 0;
  private draining = false;
  private readonly blockers: () => string[];
  private readonly eventPumps = new Set<() => void>();
  private readonly onShutdown?: () => Promise<void>;
  constructor(
    host: RemoteRelayHost,
    receipts: RemoteOperationStore,
    hello: Pick<RemoteRelayHello, 'buildId' | 'incarnation' | 'capabilities'>,
    onShutdown?: () => Promise<void>,
    blockers: () => string[] = () => [],
  ) {
    this.host = host;
    this.receipts = receipts;
    this.onShutdown = onShutdown;
    this.blockers = blockers;
    host.events.on((event) => {
      this.receipts.appendEvent(event);
      for (const pump of this.eventPumps) pump();
    });
    this.hello = {
      ...hello,
      kind: 'relay.hello',
      protocolVersion: 1,
      platform: process.platform as RemoteRelayHello['platform'],
      arch: process.arch as RemoteRelayHello['arch'],
      homePath: homedir(),
    };
  }
  attach(channel: Duplex): void {
    let closed = false;
    let active = 0;
    const send = (value: unknown): void => {
      if (closed) return;
      const frame = encodeRemoteFrame(value);
      if (channel.writableLength + frame.length > 16 * 1024 * 1024) {
        channel.destroy(new Error('Remote relay channel exceeded its write budget.'));
        return;
      }
      channel.write(frame, (error?: Error | null) => {
        if (error) channel.destroy();
      });
    };
    let subscribed = false;
    let sent = 0;
    const outstanding = new Set<number>();
    const pump = () => {
      if (!subscribed || closed || outstanding.size >= 32) return;
      for (const event of this.receipts.readEvents(this.hello.incarnation, sent)) {
        if (outstanding.size >= 32 || channel.writableLength > 8 * 1024 * 1024) break;
        if (event.sequence > sent + 1) send({ kind: 'relay.gap', sequence: event.sequence - 1 });
        send(event);
        sent = event.sequence;
        outstanding.add(sent);
      }
    };
    this.eventPumps.add(pump);
    channel.on('drain', pump);
    const stop = () => this.eventPumps.delete(pump);
    const detach = (): void => {
      if (closed) return;
      closed = true;
      stop();
    };
    channel.once('close', detach);
    channel.once('error', detach);
    channel.once('end', () => {
      detach();
      channel.destroy();
    });
    const decoder = new RemoteFrameDecoder((value) => {
      const control = RemoteRelayControlSchema.safeParse(value);
      if (control.success) {
        if (control.data.kind === 'relay.ping') send({ kind: 'relay.pong', id: control.data.id });
        if (control.data.kind === 'relay.resume') {
          if (subscribed) throw new Error('Relay events are already subscribed.');
          subscribed = true;
          sent = control.data.incarnation === this.hello.incarnation ? control.data.sequence : 0;
          pump();
        }
        if (control.data.kind === 'relay.ack') {
          if (control.data.sequence > sent) throw new Error('Invalid relay event acknowledgement.');
          for (const sequence of outstanding)
            if (sequence <= control.data.sequence) outstanding.delete(sequence);
          pump();
        }
        return;
      }
      const request = RuntimeRequestSchema.parse(value);
      if (!isRemoteRelayMethod(request.method))
        throw new HearthRuntimeError(
          'REMOTE_METHOD_FORBIDDEN',
          'This service is not available through the SSH relay.',
        );
      if (this.draining || this.active >= 128 || active >= 64) {
        send({
          kind: 'response',
          id: request.id,
          ok: false,
          error: {
            code: 'REMOTE_BUSY',
            message: 'The SSH relay request limit has been reached.',
            retryable: true,
          },
        });
        return;
      }
      this.active++;
      active++;
      void (async () => {
        let response: RuntimeResponse;
        let began = false;
        try {
          const ephemeral =
            [
              'provider.accounts.loginProgress',
              'provider.accounts.loginInput',
              'terminal.ackData',
              'terminal.ready',
              'project.directory.resolve',
              'script.discover',
              'sshRelay.status',
              'sshRelay.stopIfIdle',
              // High-frequency channel updates must not consume durable mutation receipts.
              'terminal.write',
              'terminal.resize',
              'terminal.setVisibility',
            ].includes(request.method) ||
            /(?:\.list|\.get|\.read|\.getSnapshot|\.agentSnapshot|\.agentHistory|\.createOptions|\.search|\.inspect|\.inspectClose|\.status|\.resolveReference|\.resolveReferences)$/.test(
              request.method,
            );
          const receipt = ephemeral ? undefined : this.receipts.begin(request);
          if (receipt) {
            send(receipt);
            return;
          }
          began = !ephemeral;
          if (request.method === 'sshRelay.stop' && !this.onShutdown)
            throw new HearthRuntimeError(
              'REMOTE_SHUTDOWN_UNAVAILABLE',
              'The remote service cannot shut down through this channel.',
            );
          let result: unknown;
          if (request.method === 'sshRelay.status' || request.method === 'sshRelay.stopIfIdle') {
            const status = {
              buildId: this.hello.buildId,
              incarnation: this.hello.incarnation,
              blockers: this.blockers(),
              activeRequests: Math.max(0, this.active - 1),
            };
            let stopped = false;
            if (
              request.method === 'sshRelay.stopIfIdle' &&
              !status.blockers.length &&
              status.activeRequests === 0 &&
              this.onShutdown
            ) {
              // No await separates the idle check and gate; other channels cannot start new work.
              this.draining = true;
              try {
                await this.onShutdown();
                stopped = true;
              } catch (error) {
                this.draining = false;
                throw error;
              }
            }
            result = request.method === 'sshRelay.status' ? status : { ...status, stopped };
          } else {
            if (request.method === 'sshRelay.stop') {
              this.draining = true;
              try {
                await this.onShutdown!();
              } catch (error) {
                this.draining = false;
                throw error;
              }
            }
            result = request.method === 'sshRelay.stop' ? null : await this.host.handle(request);
          }
          result = parseRuntimeResult(request.method, result);
          response = { kind: 'response', id: request.id, ok: true, result };
        } catch (error) {
          response = { kind: 'response', id: request.id, ok: false, error: toRuntimeError(error) };
        }
        if (began) this.receipts.complete(response);
        send(response);
      })()
        .catch(() => channel.destroy())
        .finally(() => {
          this.active--;
          active--;
        });
    });
    channel.on('data', (bytes: Buffer) => {
      try {
        decoder.feed(bytes);
      } catch {
        channel.destroy();
      }
    });
    send(this.hello);
  }
}
