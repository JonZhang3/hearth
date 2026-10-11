import { z } from 'zod';

export const REMOTE_RELAY_PROTOCOL_VERSION = 1 as const;
/** Login may take ten minutes; leave room for the host to return its final result. */
export const REMOTE_PROVIDER_LOGIN_TIMEOUT_MS = 620_000;
export const REMOTE_REQUEST_MAX_TIMEOUT_MS = REMOTE_PROVIDER_LOGIN_TIMEOUT_MS;
export const RemoteRelayHelloSchema = z.object({
  kind: z.literal('relay.hello'),
  protocolVersion: z.literal(REMOTE_RELAY_PROTOCOL_VERSION),
  buildId: z.string().min(1).max(128),
  incarnation: z.string().uuid(),
  platform: z.enum(['linux', 'darwin', 'win32']),
  arch: z.enum(['x64', 'arm64']),
  homePath: z.string().min(1).max(4096),
  capabilities: z.array(z.string().min(1).max(128)).max(128),
});
export type RemoteRelayHello = z.infer<typeof RemoteRelayHelloSchema>;

export const RemoteRelayControlSchema = z.discriminatedUnion('kind', [
  z.object({ kind: z.literal('relay.unavailable'), reason: z.enum(['absent', 'unresponsive']) }),
  z.object({ kind: z.literal('relay.ping'), id: z.string().uuid() }),
  z.object({ kind: z.literal('relay.pong'), id: z.string().uuid() }),
  z.object({
    kind: z.literal('relay.resume'),
    incarnation: z.string().uuid(),
    sequence: z.number().int().nonnegative(),
  }),
  z.object({ kind: z.literal('relay.ack'), sequence: z.number().int().nonnegative() }),
  z.object({ kind: z.literal('relay.gap'), sequence: z.number().int().nonnegative() }),
  z.object({ kind: z.literal('relay.cancel'), id: z.string().min(1).max(128) }),
]);

/** Reports volatile blockers before an atomic, non-destructive relay upgrade. */
export const RemoteRelayStatusSchema = z.object({
  buildId: z.string(),
  incarnation: z.string().uuid(),
  blockers: z.array(z.string()),
  activeRequests: z.number().int().nonnegative(),
});
