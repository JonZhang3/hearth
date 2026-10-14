import {
  createServer,
  request as httpRequest,
  Agent as HttpAgent,
  type Server,
  type IncomingMessage,
  type ServerResponse,
} from 'node:http';
import { request as httpsRequest, Agent as HttpsAgent } from 'node:https';
import { randomUUID, randomBytes, timingSafeEqual } from 'node:crypto';
import { Transform } from 'node:stream';
import { createGunzip, createBrotliDecompress, createInflate } from 'node:zlib';
import { pipeline } from 'node:stream/promises';
import { providerEnvironment } from './providers/shared.ts';
import type { ProviderInstanceConfig } from '@hearth/contracts';
import type {
  OAuthClientProvider,
  OAuthDiscoveryState,
} from '@modelcontextprotocol/sdk/client/auth.js';
import type {
  OAuthTokens,
  OAuthClientInformationMixed,
} from '@modelcontextprotocol/sdk/shared/auth.js';
import {
  ManagedMcp,
  managedMcpError,
  managedMcpAlias,
  type ManagedMcpRecord,
  type SessionMcpBinding,
} from './managed-mcp.ts';

const MAX_BYTES = 8 * 1024 * 1024;
const IDLE_MS = 5 * 60_000;
interface Binding {
  record: ManagedMcpRecord;
  sessionId: string;
  enabled: boolean;
  initializationChecked?: boolean;
  token: string;
  env: NodeJS.ProcessEnv;
  upstreamSessions: Set<string>;
  active: Set<AbortController>;
  requests: number;
  controls: number;
}
interface Login {
  record: ManagedMcpRecord;
  state: string;
  verifier: string;
  callback: string;
  controller: AbortController;
  timer: NodeJS.Timeout;
  finishing: boolean;
  committed: boolean;
  previousState: import('@hearth/contracts').McpAuthState;
  provider: OAuthClientProvider;
}

/** Streams the original MCP protocol, preserving capabilities and bidirectional SSE without buffering responses. */
export class ManagedMcpProxy {
  private server?: Server;
  private origin = '';
  private readonly bindings = new Map<string, Binding>();
  private readonly logins = new Map<string, Login>();
  private readonly refreshes = new Map<string, Promise<void>>();
  private closed = false;
  private inFlight = 0;
  private controls = 0;
  private bodyReaders = 0;
  private bufferedBytes = 0;
  private eventStreams = 0;
  private readonly httpAgent = new HttpAgent({
    keepAlive: true,
    // Leave socket capacity for control replies beside tool and event streams.
    maxSockets: 40,
    maxTotalSockets: 64,
    maxFreeSockets: 1,
    timeout: 5000,
  });
  private readonly httpsAgent = new HttpsAgent({
    keepAlive: true,
    // Leave socket capacity for control replies beside tool and event streams.
    maxSockets: 40,
    maxTotalSockets: 64,
    maxFreeSockets: 1,
    timeout: 5000,
    maxCachedSessions: 8,
  });
  private readonly waiting: Array<{ resolve(): void; reject(): void }> = [];
  private readonly refreshControllers = new Set<AbortController>();
  constructor(private readonly service: ManagedMcp) {}
  async start() {
    const server = createServer((req, res) => {
      void this.handle(req, res).catch(() => {
        if (!res.headersSent) res.writeHead(502);
        res.end();
      });
    });
    server.keepAliveTimeout = 5000;
    server.maxHeadersCount = 64;
    server.headersTimeout = 15_000;
    server.requestTimeout = 30_000;
    await new Promise<void>((resolve, reject) => {
      server.once('error', reject);
      server.listen(0, '127.0.0.1', () => {
        server.off('error', reject);
        resolve();
      });
    });
    this.server = server;
    const address = server.address();
    if (!address || typeof address === 'string') throw managedMcpError('MCP_OPERATION_FAILED');
    this.origin = `http://127.0.0.1:${address.port}`;
  }
  /** Allocate a batch atomically; failed starts must not retain partial bindings. */
  bindAll(
    records: ManagedMcpRecord[],
    sessionId: string,
    provider: ProviderInstanceConfig,
  ): SessionMcpBinding[] {
    const previous = new Set(this.bindings.keys());
    try {
      return records.map((record) => this.bind(record, sessionId, provider));
    } catch (error) {
      // bind is synchronous: no request can observe these newly allocated routes yet.
      for (const id of this.bindings.keys()) if (!previous.has(id)) this.bindings.delete(id);
      throw error;
    }
  }
  bind(
    record: ManagedMcpRecord,
    sessionId: string,
    provider: ProviderInstanceConfig,
  ): SessionMcpBinding {
    if (this.closed || !this.origin) throw managedMcpError('MCP_CLOSED');
    const existing = [...this.bindings.entries()].find(
      ([, b]) => b.sessionId === sessionId && b.record.id === record.id,
    );
    if (existing)
      return {
        name: record.name,
        alias: managedMcpAlias(record.name),
        enabled: record.providers[provider.instanceId] === true,
        url: `${this.origin}/mcp/${existing[0]}`,
        headers: { Authorization: `Bearer ${existing[1].token}` },
      };
    if (
      this.bindings.size >= 128 ||
      (new Set([...this.bindings.values()].map((b) => b.sessionId)).size >= 32 &&
        ![...this.bindings.values()].some((b) => b.sessionId === sessionId))
    )
      throw managedMcpError('MCP_LIMIT_EXCEEDED');
    const id = randomUUID();
    const token = randomBytes(32).toString('base64url');
    this.bindings.set(id, {
      record: {
        ...record,
        oauth: record.oauth
          ? { tokens: record.oauth.tokens, expiresAt: record.oauth.expiresAt }
          : undefined,
      },
      sessionId,
      enabled: record.providers[provider.instanceId] === true,
      token,
      env: providerEnvironment(provider),
      upstreamSessions: new Set(),
      active: new Set(),
      requests: 0,
      controls: 0,
    });
    return {
      name: record.name,
      alias: managedMcpAlias(record.name),
      enabled: record.providers[provider.instanceId] === true,
      url: `${this.origin}/mcp/${id}`,
      headers: { Authorization: `Bearer ${token}` },
    };
  }
  release(sessionId: string) {
    for (const [id, binding] of this.bindings)
      if (binding.sessionId === sessionId) {
        this.bindings.delete(id);
        void this.disposeBinding(binding);
      }
  }
  private async disposeBinding(binding: Binding) {
    for (const controller of binding.active) controller.abort();
    const ids = [...binding.upstreamSessions];
    binding.upstreamSessions.clear();
    // Best effort termination, bounded and never replayed. Closing a client must not retain timers.
    await Promise.allSettled(
      ids.map(async (id) => {
        const headers = await this.headers(binding, false);
        headers.set('mcp-session-id', id);
        await fetch(binding.record.config.url, {
          method: 'DELETE',
          headers,
          signal: AbortSignal.timeout(2000),
          redirect: 'error',
        }).then((r) => r.body?.cancel());
      }),
    );
  }
  private async headers(binding: Binding, refreshTokens = true) {
    const config = binding.record.config;
    const headers = new Headers(config.headers);
    for (const [key, variable] of Object.entries(config.envHeaders ?? {})) {
      const value = binding.env[variable];
      if (value === undefined) throw managedMcpError('MCP_ENV_MISSING');
      headers.set(key, value);
    }
    if (config.bearerTokenEnvVar) {
      const value = binding.env[config.bearerTokenEnvVar];
      if (!value) throw managedMcpError('MCP_ENV_MISSING');
      headers.set('Authorization', `Bearer ${value}`);
    }
    if (!headers.has('authorization')) {
      const current = await this.service.get(binding.record.id).catch(() => binding.record);
      // Never use new credentials for an old resource after an edit.
      if (
        JSON.stringify(current.config) === JSON.stringify(binding.record.config) &&
        JSON.stringify(current.oauthClient) === JSON.stringify(binding.record.oauthClient) &&
        current.oauth?.tokens
      ) {
        if (
          refreshTokens &&
          current.oauth.expiresAt &&
          current.oauth.expiresAt <= Date.now() + 30_000
        )
          await this.refresh(current);
        const tokens = (await this.service.get(current.id)).oauth?.tokens;
        if (!tokens?.access_token) throw managedMcpError('MCP_AUTH_REQUIRED');
        headers.set('Authorization', `Bearer ${tokens.access_token}`);
      } else if (binding.record.oauth?.tokens)
        headers.set('Authorization', `Bearer ${binding.record.oauth.tokens.access_token}`);
    }
    return headers;
  }
  private acquire(signal: AbortSignal): Promise<void> {
    if (signal.aborted) return Promise.reject(managedMcpError('MCP_CLOSED'));
    if (this.inFlight < 4) {
      this.inFlight++;
      return Promise.resolve();
    }
    if (this.waiting.length >= 32) return Promise.reject(managedMcpError('MCP_LIMIT_EXCEEDED'));
    return new Promise((resolve, reject) => {
      const abort = () => {
        const index = this.waiting.indexOf(waiter);
        if (index >= 0) this.waiting.splice(index, 1);
        reject(managedMcpError('MCP_CLOSED'));
      };
      const waiter = {
        resolve: () => {
          signal.removeEventListener('abort', abort);
          this.inFlight++;
          resolve();
        },
        reject: abort,
      };
      this.waiting.push(waiter);
      signal.addEventListener('abort', abort, { once: true });
    });
  }
  private releaseRequest() {
    this.inFlight--;
    this.waiting.shift()?.resolve();
  }
  private upstream(
    url: string,
    method: string,
    headers: Headers,
    body: Buffer | undefined,
    signal: AbortSignal,
  ): Promise<IncomingMessage> {
    const target = new URL(url);
    const outgoingHeaders: Record<string, string> = {};
    headers.forEach((value, name) => {
      outgoingHeaders[name] = value;
    });
    return new Promise((resolve, reject) => {
      const request = (target.protocol === 'https:' ? httpsRequest : httpRequest)(
        target,
        {
          method,
          headers: outgoingHeaders,
          signal,
          agent: target.protocol === 'https:' ? this.httpsAgent : this.httpAgent,
        },
        (response) => {
          if ((response.statusCode ?? 502) >= 300 && (response.statusCode ?? 502) < 400) {
            response.destroy();
            reject(managedMcpError('MCP_OPERATION_FAILED'));
          } else resolve(response);
        },
      );
      request.once('error', reject);
      request.end(body);
    });
  }
  private async handle(req: IncomingMessage, res: ServerResponse) {
    if (
      this.closed ||
      req.headers.host !== new URL(this.origin).host ||
      (req.headers.origin && req.headers.origin !== this.origin)
    ) {
      res.writeHead(403).end();
      return;
    }
    const url = new URL(req.url ?? '/', this.origin);
    if (url.pathname.startsWith('/oauth/')) {
      await this.callback(url, req, res);
      return;
    }
    const id = url.pathname.match(/^\/mcp\/([a-f0-9-]+)$/)?.[1];
    const binding = id ? this.bindings.get(id) : undefined;
    const supplied = Buffer.from(req.headers.authorization ?? '');
    const expected = Buffer.from(`Bearer ${binding?.token ?? ''}`);
    if (
      !binding ||
      !binding.enabled ||
      supplied.length !== expected.length ||
      !timingSafeEqual(supplied, expected)
    ) {
      res.writeHead(403).end();
      return;
    }
    if (!['GET', 'POST', 'DELETE'].includes(req.method ?? '')) {
      res.writeHead(405).end();
      return;
    }
    if (binding.active.size >= 8 || (req.method === 'GET' && this.eventStreams >= 32)) {
      res.writeHead(503, { 'Retry-After': '1' }).end();
      return;
    }
    const upstreamId = req.headers['mcp-session-id'];
    if (
      upstreamId &&
      (typeof upstreamId !== 'string' || !binding.upstreamSessions.has(upstreamId))
    ) {
      res.writeHead(404).end();
      return;
    }
    const controller = new AbortController();
    binding.active.add(controller);
    let ownsSlot = false;
    let ownsControl = false;
    let ownsRequest = false;
    let readingBody = false;
    let bufferedBytes = 0;
    if (req.method === 'GET') this.eventStreams++;
    const abort = () => {
      controller.abort();
      if (!req.complete) req.destroy();
    };
    res.once('close', abort);
    const timeout = setTimeout(abort, 30_000);
    timeout.unref();
    try {
      let body: Buffer | undefined;
      if (req.method === 'POST') {
        if (this.bodyReaders >= 40) throw managedMcpError('MCP_LIMIT_EXCEEDED');
        this.bodyReaders++;
        readingBody = true;
        const chunks: Buffer[] = [];
        let size = 0;
        for await (const chunk of req as unknown as AsyncIterable<Buffer>) {
          size += chunk.length;
          if (size > MAX_BYTES) {
            res.writeHead(413).end();
            return;
          }
          // Queued requests now retain their bodies for envelope classification. Bound
          // aggregate buffering as well as individual messages, including slow uploads.
          if (this.bufferedBytes + chunk.length > 4 * MAX_BYTES)
            throw managedMcpError('MCP_LIMIT_EXCEEDED');
          this.bufferedBytes += chunk.length;
          bufferedBytes += chunk.length;
          chunks.push(chunk);
        }
        body = chunks.length === 1 ? chunks[0] : Buffer.concat(chunks);
        chunks.length = 0;
        this.bodyReaders--;
        readingBody = false;
      }
      let initialization = false;
      let control = req.method === 'DELETE';
      if (body) {
        try {
          const message = JSON.parse(body.toString('utf8'));
          if (message && !Array.isArray(message) && message.jsonrpc === '2.0') {
            initialization = !binding.initializationChecked && message.method === 'initialize';
            const hasId = Object.hasOwn(message, 'id');
            control =
              (typeof message.method === 'string' &&
                !hasId &&
                message.method.startsWith('notifications/')) ||
              (!Object.hasOwn(message, 'method') &&
                hasId &&
                (typeof message.id === 'string' || typeof message.id === 'number') &&
                Object.hasOwn(message, 'result') !== Object.hasOwn(message, 'error'));
          }
        } catch {
          /* The upstream MCP implementation validates malformed messages. */
        }
      }
      // Sampling/elicitation responses and cancellation notifications must reach the
      // server even while every tool slot is waiting on those very messages.
      if (control) {
        if (this.controls >= 4 || binding.controls >= 4)
          throw managedMcpError('MCP_LIMIT_EXCEEDED');
        this.controls++;
        binding.controls++;
        ownsControl = true;
      } else {
        if (binding.requests >= 4) throw managedMcpError('MCP_LIMIT_EXCEEDED');
        binding.requests++;
        ownsRequest = true;
        if (req.method !== 'GET') {
          await this.acquire(controller.signal);
          ownsSlot = true;
        }
      }
      const headers = await this.headers(binding);
      for (const name of [
        'accept',
        'content-type',
        'mcp-session-id',
        'mcp-protocol-version',
        'last-event-id',
      ]) {
        const value = req.headers[name];
        if (typeof value === 'string') headers.set(name, value);
      }
      headers.set('Accept-Encoding', 'identity');
      const upstream = await this.upstream(
        binding.record.config.url,
        req.method!,
        headers,
        body,
        controller.signal,
      );
      body = undefined;
      this.bufferedBytes -= bufferedBytes;
      bufferedBytes = 0;
      const status = upstream.statusCode ?? 502;
      const responseHeader = (name: string) =>
        typeof upstream.headers[name] === 'string' ? (upstream.headers[name] as string) : undefined;
      clearTimeout(timeout);
      if (status === 401 || status === 403) {
        upstream.destroy();
        this.service.setState(binding.record.id, 'required');
        res.writeHead(403).end('MCP_AUTH_REQUIRED');
        return;
      }
      if (initialization && status >= 200 && status < 300) {
        binding.initializationChecked = true;
        if (this.service.state(binding.record) === 'unauthorized')
          void this.service
            .markConnectionVerified(binding.record, () => !this.closed)
            .then(() => this.service.setState(binding.record.id, 'configured'))
            .catch(() => undefined);
      }
      const session = responseHeader('mcp-session-id');
      if (session) {
        if (binding.upstreamSessions.size >= 32 && !binding.upstreamSessions.has(session)) {
          upstream.destroy();
          res.writeHead(503).end();
          return;
        }
        binding.upstreamSessions.add(session);
      }
      if (
        req.method === 'DELETE' &&
        typeof upstreamId === 'string' &&
        status >= 200 &&
        status < 300
      )
        binding.upstreamSessions.delete(upstreamId);
      const responseHeaders: Record<string, string> = { 'Cache-Control': 'no-store' };
      for (const name of ['content-type', 'mcp-session-id', 'mcp-protocol-version']) {
        const value = responseHeader(name);
        if (value) responseHeaders[name] = value;
      }
      const encoding = responseHeader('content-encoding');
      const decoder =
        !encoding || encoding === 'identity'
          ? undefined
          : encoding === 'gzip'
            ? createGunzip()
            : encoding === 'br'
              ? createBrotliDecompress()
              : encoding === 'deflate'
                ? createInflate()
                : undefined;
      if (encoding && encoding !== 'identity' && !decoder) {
        upstream.destroy();
        throw managedMcpError('MCP_INTERFACE_UNAVAILABLE');
      }
      const length = Number(responseHeader('content-length'));
      const sse = responseHeader('content-type')?.includes('text/event-stream');
      res.writeHead(status, responseHeaders);
      // A declared JSON body is already bounded by Node's HTTP parser. Avoid allocating
      // an extra transform for the common small-response path.
      if (!decoder && !sse && Number.isSafeInteger(length) && length >= 0 && length <= MAX_BYTES)
        await pipeline(upstream as any, res as any);
      else {
        // SSE is unbounded in duration, but individual events/messages remain bounded.
        let messageBytes = 0;
        let previousNewline = false;
        const bound = new Transform({
          transform(chunk: Buffer, _encoding, next) {
            if (sse) {
              for (const byte of chunk) {
                messageBytes++;
                if (byte === 10 && previousNewline) messageBytes = 0;
                if (byte !== 13) previousNewline = byte === 10;
                if (messageBytes > MAX_BYTES) {
                  next(new Error('MCP_LIMIT_EXCEEDED'));
                  return;
                }
              }
            } else {
              messageBytes += chunk.length;
              if (messageBytes > MAX_BYTES) {
                next(new Error('MCP_LIMIT_EXCEEDED'));
                return;
              }
            }
            next(null, chunk);
          },
        });
        if (decoder) await pipeline(upstream as any, decoder as any, bound as any, res as any);
        else await pipeline(upstream as any, bound as any, res as any);
      }
    } catch (error) {
      const code =
        error instanceof Error && 'code' in error ? String(error.code) : 'MCP_OPERATION_FAILED';
      if (!controller.signal.aborted && code !== 'MCP_LIMIT_EXCEEDED')
        this.service.setState(
          binding.record.id,
          code === 'MCP_AUTH_REQUIRED' ? 'required' : 'failed',
        );
      if (!res.headersSent)
        res.writeHead(
          code === 'MCP_AUTH_REQUIRED' ? 403 : code === 'MCP_LIMIT_EXCEEDED' ? 503 : 502,
        );
      res.end(code.startsWith('MCP_') ? code : 'MCP_OPERATION_FAILED');
    } finally {
      clearTimeout(timeout);
      res.off('close', abort);
      controller.abort();
      binding.active.delete(controller);
      if (readingBody) this.bodyReaders--;
      this.bufferedBytes -= bufferedBytes;
      if (ownsControl) {
        this.controls--;
        binding.controls--;
      }
      if (ownsRequest) binding.requests--;
      if (ownsSlot) this.releaseRequest();
      if (req.method === 'GET') this.eventStreams--;
      // A live client keeps its logical MCP session. Expiring it here would break the
      // next tool call; fetch owns idle socket pooling, and teardown sends DELETE.
    }
  }
  private provider(record: ManagedMcpRecord, login?: Login): OAuthClientProvider {
    const self = this;
    let oauth = structuredClone(record.oauth ?? {});
    const persist = async () => {
      await self.service.saveOAuth(
        record,
        oauth,
        () => !self.closed && (!login || !login.controller.signal.aborted),
      );
    };
    return {
      get redirectUrl() {
        return login?.callback ?? `${self.origin}/oauth/${record.id}`;
      },
      get clientMetadata() {
        return {
          client_name: 'Hearth',
          redirect_uris: login ? [login.callback] : [],
          grant_types: ['authorization_code', 'refresh_token'],
          response_types: ['code'],
          token_endpoint_auth_method: record.oauthClient?.clientSecret
            ? 'client_secret_post'
            : 'none',
        };
      },
      state: () => login?.state ?? '',
      clientInformation: () =>
        record.oauthClient
          ? {
              client_id: record.oauthClient.clientId,
              ...(record.oauthClient.clientSecret
                ? { client_secret: record.oauthClient.clientSecret }
                : {}),
            }
          : login &&
              Array.isArray(oauth.client?.redirect_uris) &&
              !oauth.client.redirect_uris.includes(login.callback)
            ? undefined
            : (oauth.client as OAuthClientInformationMixed | undefined),
      saveClientInformation: async (client) => {
        if (oauth.client?.client_id !== client.client_id) {
          oauth.tokens = undefined;
          oauth.expiresAt = undefined;
        }
        oauth.client = client as unknown as Record<string, unknown>;
        await persist();
      },
      tokens: () => oauth.tokens as OAuthTokens | undefined,
      saveTokens: async (tokens) => {
        oauth.tokens = tokens as unknown as Record<string, unknown>;
        oauth.expiresAt = tokens.expires_in ? Date.now() + tokens.expires_in * 1000 : undefined;
        await persist();
        if (login) login.committed = true;
        self.service.setState(record.id, 'authorized');
      },
      saveCodeVerifier: (verifier) => {
        if (!login) throw managedMcpError('MCP_AUTH_REQUIRED');
        login.verifier = verifier;
      },
      codeVerifier: () => {
        if (!login?.verifier) throw managedMcpError('MCP_AUTH_REQUIRED');
        return login.verifier;
      },
      redirectToAuthorization: async (url) => {
        if (!login) throw managedMcpError('MCP_AUTH_REQUIRED');
        await self.service.requireVault().openAuthorization(url.href);
      },
      saveDiscoveryState: async (discovery) => {
        oauth.discovery = discovery;
        await persist();
      },
      discoveryState: () => oauth.discovery as OAuthDiscoveryState | undefined,
      invalidateCredentials: async (scope) => {
        if (scope === 'all' || scope === 'tokens') {
          oauth.tokens = undefined;
          oauth.expiresAt = undefined;
        }
        if (scope === 'all' || scope === 'client') oauth.client = undefined;
        if (scope === 'all' || scope === 'discovery') oauth.discovery = undefined;
        if (scope === 'all' || scope === 'verifier') {
          if (login) login.verifier = '';
        }
        await persist();
      },
    };
  }
  private oauthFetch(signal: AbortSignal): typeof fetch {
    return (async (url, options) => {
      const target = new URL(url instanceof Request ? url.url : String(url));
      if (
        target.protocol !== 'https:' &&
        !(
          target.protocol === 'http:' &&
          ['127.0.0.1', 'localhost', '[::1]'].includes(target.hostname)
        )
      )
        throw managedMcpError('MCP_CONFIG_INVALID');
      const response = await fetch(url, {
        ...options,
        redirect: 'error',
        signal: AbortSignal.any([signal, AbortSignal.timeout(30_000)]),
      });
      // Discovery and token documents are small. Bound malicious/chunked responses before SDK parsing.
      const bytes = await this.readBounded(response);
      return new Response(new Uint8Array(bytes).buffer as ArrayBuffer, {
        status: response.status,
        headers: response.headers,
      });
    }) as typeof fetch;
  }
  private async readBounded(response: Response): Promise<Uint8Array> {
    const reader = response.body?.getReader();
    if (!reader) return new Uint8Array();
    const chunks: Uint8Array[] = [];
    let size = 0;
    try {
      while (true) {
        const { done, value } = await reader.read();
        if (done) break;
        size += value.length;
        if (size > MAX_BYTES) throw managedMcpError('MCP_LIMIT_EXCEEDED');
        chunks.push(value);
      }
      return Buffer.concat(chunks);
    } finally {
      await reader.cancel().catch(() => undefined);
    }
  }
  async authorize(id: string) {
    if (this.logins.has(id)) return;
    const record = await this.service.get(id);
    const state = randomBytes(32).toString('base64url');
    const login: Login = {
      record,
      state,
      verifier: '',
      callback: `${this.origin}/oauth/${id}`,
      controller: new AbortController(),
      finishing: false,
      committed: false,
      previousState: this.service.state(record),
      timer: setTimeout(() => {
        if (this.logins.get(id) === login)
          void this.service.authorize(id, 'cancel').catch(() => undefined);
      }, IDLE_MS),
      provider: undefined!,
    };
    login.timer.unref();
    login.provider = this.provider(record, login);
    this.logins.set(id, login);
    this.service.setState(id, 'authorizing');
    // Return immediately; dialog closure does not cancel an in-progress browser login.
    void (async () => {
      try {
        const { auth, extractWWWAuthenticateParams } =
          await import('@modelcontextprotocol/sdk/client/auth.js');
        const probe = await fetch(record.config.url, {
          method: 'POST',
          headers: {
            Accept: 'application/json, text/event-stream',
            'Content-Type': 'application/json',
            ...record.config.headers,
          },
          body: JSON.stringify({
            jsonrpc: '2.0',
            id: 1,
            method: 'initialize',
            params: {
              protocolVersion: '2025-03-26',
              capabilities: {},
              clientInfo: { name: 'Hearth', version: '1' },
            },
          }),
          signal: AbortSignal.any([login.controller.signal, AbortSignal.timeout(15_000)]),
          redirect: 'error',
        });
        const challenge = extractWWWAuthenticateParams(probe);
        await probe.body?.cancel();
        const probeSession = probe.headers.get('mcp-session-id');
        if (probeSession && probe.ok)
          await fetch(record.config.url, {
            method: 'DELETE',
            headers: { ...record.config.headers, 'mcp-session-id': probeSession },
            signal: AbortSignal.timeout(2000),
            redirect: 'error',
          })
            .then((r) => r.body?.cancel())
            .catch(() => undefined);
        if (probe.status !== 401 && probe.status !== 403) {
          if (!probe.ok) throw managedMcpError('MCP_OPERATION_FAILED');
          await this.service.markConnectionVerified(record, () => !login.controller.signal.aborted);
          login.committed = true;
          this.service.setState(id, 'configured');
          await this.finish(id, false, login);
          return;
        }
        const result = await auth(login.provider, {
          serverUrl: record.config.url,
          ...challenge,
          ...(record.oauthClient?.scope ? { scope: record.oauthClient.scope } : {}),
          fetchFn: this.oauthFetch(login.controller.signal),
        });
        if (result === 'AUTHORIZED') await this.finish(id, false, login);
      } catch (error) {
        if (this.logins.get(id) === login) {
          // Only the SDK's explicit lack of dynamic registration requires a manual client.
          // Network errors, canceled logins and generic OAuth failures must not expose setup.
          const needsClient =
            error instanceof Error &&
            error.message ===
              'Incompatible auth server: does not support dynamic client registration';
          this.service.setState(id, needsClient ? 'client_required' : 'failed');
          await this.finish(id, true, login);
        }
      }
    })();
  }
  private async callback(url: URL, req: IncomingMessage, res: ServerResponse) {
    const id = url.pathname.slice('/oauth/'.length);
    const login = this.logins.get(id);
    const state = url.searchParams.get('state');
    if (req.method !== 'GET' || !login || login.finishing || state !== login.state) {
      res.writeHead(400).end('Invalid authorization callback.');
      return;
    }
    login.finishing = true;
    try {
      const code = url.searchParams.get('code');
      if (!code || url.searchParams.has('error')) throw managedMcpError('MCP_AUTH_REQUIRED');
      const { auth } = await import('@modelcontextprotocol/sdk/client/auth.js');
      await auth(login.provider, {
        serverUrl: login.record.config.url,
        authorizationCode: code,
        ...(login.record.oauthClient?.scope ? { scope: login.record.oauthClient.scope } : {}),
        fetchFn: this.oauthFetch(login.controller.signal),
      });
      res
        .writeHead(200, {
          'Content-Type': 'text/plain; charset=utf-8',
          'Cache-Control': 'no-store',
          'Content-Security-Policy': "default-src 'none'",
        })
        .end('Authorization complete. You can return to Hearth.');
    } catch {
      if (this.logins.get(id) === login) this.service.setState(id, 'failed');
      res.writeHead(400).end('Authorization failed. Return to Hearth to try again.');
    } finally {
      await this.finish(id, true, login);
    }
  }
  private async refresh(record: ManagedMcpRecord) {
    if (this.logins.has(record.id)) throw managedMcpError('MCP_AUTH_REQUIRED');
    let task = this.refreshes.get(record.id);
    if (!task) {
      const controller = new AbortController();
      this.refreshControllers.add(controller);
      task = (async () => {
        try {
          const { auth } = await import('@modelcontextprotocol/sdk/client/auth.js');
          if (
            (await auth(this.provider(record), {
              serverUrl: record.config.url,
              fetchFn: this.oauthFetch(controller.signal),
            })) !== 'AUTHORIZED'
          )
            throw managedMcpError('MCP_AUTH_REQUIRED');
        } catch {
          this.service.setState(record.id, 'required');
          throw managedMcpError('MCP_AUTH_REQUIRED');
        }
      })().finally(() => {
        this.refreshes.delete(record.id);
        this.refreshControllers.delete(controller);
      });
      this.refreshes.set(record.id, task);
    }
    await task;
  }
  private async finish(id: string, restore = false, expected?: Login) {
    const login = this.logins.get(id);
    if (!login || (expected && expected !== login)) return;
    this.logins.delete(id);
    clearTimeout(login.timer);
    login.controller.abort();
    login.verifier = '';
    // A new registration may replace the client ID after a port change. A canceled or
    // failed attempt must preserve the previously usable client/token pair.
    if (restore && !login.committed)
      await this.service.saveOAuth(login.record, login.record.oauth).catch(() => undefined);
  }
  async cancel(id: string, restore = true) {
    const login = this.logins.get(id);
    if (!login) return;
    await this.finish(id, restore, login);
    this.service.setState(id, login.previousState);
  }
  async revoke(id: string) {
    await this.finish(id);
    await Promise.all(
      [...this.bindings.entries()]
        .filter(([, b]) => b.record.id === id)
        .map(async ([key, b]) => {
          this.bindings.delete(key);
          await this.disposeBinding(b);
        }),
    );
  }
  async close() {
    this.closed = true;
    for (const controller of this.refreshControllers) controller.abort();
    await Promise.allSettled(this.refreshes.values());
    await Promise.all([...this.logins.keys()].map((id) => this.finish(id)));
    const bindings = [...this.bindings.values()];
    this.bindings.clear();
    await Promise.allSettled(bindings.map((b) => this.disposeBinding(b)));
    this.httpAgent.destroy();
    this.httpsAgent.destroy();
    if (this.server) {
      this.server.closeAllConnections();
      await new Promise<void>((resolve) => this.server!.close(() => resolve()));
    }
  }
}
