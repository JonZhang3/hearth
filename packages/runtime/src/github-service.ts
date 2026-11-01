import { randomUUID } from 'node:crypto';
import { z } from 'zod';
import { buildGitHubQuery, gitHubRepositoryFromRemote } from '@hearth/core';
import {
  GitHubMappingSchema,
  GitHubRepositorySchema,
  GitHubItemSchema,
  type GitHubCommand,
  type GitHubResult,
  type GitHubRepository,
  type GitHubMapping,
  type GitHubItem,
  type WorkspaceId,
  type GitRemote,
  type GitStatusResult,
  type GitRemoteActionInput,
} from '@hearth/contracts';

interface Vault {
  encrypt(value: string): Promise<string>;
  decrypt(value: string): Promise<string>;
  openAuthorization(url: string): Promise<void>;
}
interface Dependencies {
  read(): unknown;
  save(value: unknown): void;
  remotes(id: WorkspaceId): Promise<GitRemote[]>;
  status(id: WorkspaceId): Promise<GitStatusResult>;
  remote(input: GitRemoteActionInput): Promise<unknown>;
  exists(id: WorkspaceId): boolean;
  identity(id: WorkspaceId): string;
}
const State = z.object({
  enabled: z.boolean().default(false),
  token: z.string().optional(),
  login: z.string().optional(),
  avatarUrl: z.string().optional(),
  email: z.string().optional(),
  expiresAt: z.number().optional(),
  connectedAt: z.number().optional(),
  mappings: z.record(z.string(), GitHubMappingSchema).default({}),
  links: z.record(z.string(), z.array(GitHubItemSchema)).default({}),
});
interface Repo {
  id: number;
  full_name: string;
  default_branch: string;
  fork: boolean;
  parent?: Repo;
  source?: Repo;
  permissions?: { push?: boolean };
  private: boolean;
}
interface Item {
  id: number;
  number: number;
  title: string;
  body?: string | null;
  html_url: string;
  state: string;
  user?: { login: string };
  updated_at: string;
  labels?: Array<{ name: string }>;
  draft?: boolean;
  pull_request?: { merged_at?: string | null };
  head?: { sha: string };
  merged?: boolean;
}
interface Comment {
  user?: { login: string };
  body?: string | null;
  state?: string;
}
interface File {
  filename: string;
  status: string;
  patch?: string;
  additions: number;
  deletions: number;
}
/** Owns GitHub credentials, authorization and bounded project-scoped requests in the local Runtime. */
export class GitHubService {
  private state: z.infer<typeof State>;
  private vault?: Vault;
  private generation = 0;
  private session?: {
    id: string;
    code: string;
    expiresAt: number;
    interval: number;
    nextPoll: number;
    generation: number;
  };
  private pollPending?: { id: string; promise: Promise<GitHubResult> };
  private readonly writes = new Set<string>();
  private readonly reads = new Map<string, { expiresAt: number; value: unknown }>();
  private blockedUntil = 0;
  private readonly publicRepositories = new Set<string>();
  constructor(
    private readonly deps: Dependencies,
    private readonly fetcher: typeof fetch = fetch,
    private readonly clientId = process.env.HEARTH_GITHUB_CLIENT_ID ?? '',
    private readonly installationUrl = process.env.HEARTH_GITHUB_INSTALLATION_URL ?? '',
  ) {
    this.state = State.parse(deps.read() ?? {});
  }
  setVault(vault: Vault) {
    this.vault = vault;
  }
  private save() {
    this.deps.save(this.state);
  }
  private avatarUrl(value?: string): string | undefined {
    if (!value) return undefined;
    try {
      const url = new URL(value);
      return url.protocol === 'https:' &&
        url.hostname === 'avatars.githubusercontent.com' &&
        !url.username &&
        !url.password
        ? url.href
        : undefined;
    } catch {
      return undefined;
    }
  }
  private connection(): GitHubResult {
    return {
      connection: {
        id: 'github',
        kind: 'native',
        configured: Boolean(this.clientId),
        enabled: this.state.enabled,
        login: this.state.login ?? null,
        avatarUrl: this.state.avatarUrl ?? null,
        email: this.state.email ?? null,
        expiresAt: this.state.expiresAt ?? null,
        connectedAt: this.state.connectedAt ?? null,
        installationUrl: /^https:\/\/github\.com\/apps\/[\w-]+\/installations\/new$/.test(
          this.installationUrl,
        )
          ? this.installationUrl
          : null,
      },
    };
  }
  private async token() {
    if (!this.state.enabled) throw new Error('GITHUB_DISABLED');
    if (
      !this.vault ||
      !this.state.token ||
      (this.state.expiresAt && this.state.expiresAt <= Date.now())
    )
      throw new Error('GITHUB_REAUTHORIZE');
    return this.vault.decrypt(this.state.token);
  }
  private async api<T>(path: string, method = 'GET', body?: unknown, token?: string): Promise<T> {
    const generation = this.generation;
    const access = token ?? (await this.token());
    if (generation !== this.generation) throw new Error('GITHUB_CANCELLED');
    if (Date.now() < this.blockedUntil) throw new Error('GITHUB_RATE_LIMIT');
    const cacheKey = `${generation}:${path}`;
    const cached = this.reads.get(cacheKey);
    if (method === 'GET' && !token && cached && cached.expiresAt > Date.now())
      return cached.value as T;
    let response = await this.fetcher(`https://api.github.com${path}`, {
      method,
      headers: {
        Accept: 'application/vnd.github+json',
        Authorization: `Bearer ${access}`,
        'Content-Type': 'application/json',
        'X-GitHub-Api-Version': '2022-11-28',
      },
      body: body === undefined ? undefined : JSON.stringify(body),
      signal: AbortSignal.timeout(30_000),
      redirect: 'error',
    });
    if (generation !== this.generation) throw new Error('GITHUB_CANCELLED');
    if (
      response.status === 429 ||
      (response.status === 403 &&
        (response.headers.get('x-ratelimit-remaining') === '0' ||
          response.headers.has('retry-after')))
    ) {
      const retry = Number(response.headers.get('retry-after') ?? '60');
      const reset = Number(response.headers.get('x-ratelimit-reset') ?? '0') * 1000;
      this.blockedUntil = Math.max(Date.now() + Math.min(Math.max(retry, 1), 3600) * 1000, reset);
      throw new Error('GITHUB_RATE_LIMIT');
    }
    const repositoryPath = path.match(/^\/repos\/([^/]+\/[^/?]+)(?:[/?]|$)/)?.[1];
    // Only retry known public repository reads; never retry private data anonymously.
    if (
      method === 'GET' &&
      [403, 404].includes(response.status) &&
      repositoryPath &&
      this.publicRepositories.has(repositoryPath)
    ) {
      response = await this.fetcher(`https://api.github.com${path}`, {
        headers: { Accept: 'application/vnd.github+json', 'X-GitHub-Api-Version': '2022-11-28' },
        signal: AbortSignal.timeout(30_000),
        redirect: 'error',
      });
      if (generation !== this.generation) throw new Error('GITHUB_CANCELLED');
    }
    if (!response.ok)
      throw new Error(
        response.status === 401
          ? 'GITHUB_REAUTHORIZE'
          : response.status === 403 || response.status === 429
            ? 'GITHUB_PERMISSION_OR_RATE_LIMIT'
            : response.status === 404
              ? 'GITHUB_NOT_ACCESSIBLE'
              : response.status === 422
                ? 'GITHUB_VALIDATION_FAILED'
                : 'GITHUB_REQUEST_FAILED',
      );
    const value = (await response.json()) as T;
    if (generation !== this.generation) throw new Error('GITHUB_CANCELLED');
    if (method === 'GET' && !token) {
      if (this.reads.size >= 100) this.reads.delete(this.reads.keys().next().value!);
      this.reads.set(cacheKey, { expiresAt: Date.now() + 30_000, value });
    } else if (method !== 'GET') this.reads.clear();
    return value;
  }
  private async oauth(
    path: string,
    body: Record<string, string>,
  ): Promise<Record<string, unknown>> {
    const response = await this.fetcher(`https://github.com/login/${path}`, {
      method: 'POST',
      headers: { Accept: 'application/json', 'Content-Type': 'application/x-www-form-urlencoded' },
      body: new URLSearchParams(body),
      signal: AbortSignal.timeout(30_000),
      redirect: 'error',
    });
    if (!response.ok) throw new Error('GITHUB_AUTH_FAILED');
    return z.record(z.string(), z.unknown()).parse(await response.json());
  }
  private repo(value: Repo): GitHubRepository {
    for (const repo of [value, value.parent, value.source])
      if (repo?.private === false) this.publicRepositories.add(repo.full_name);
    return GitHubRepositorySchema.parse({
      id: value.id,
      fullName: value.full_name,
      defaultBranch: value.default_branch,
      fork: value.fork,
      parent: value.parent?.full_name ?? null,
      source: value.source?.full_name ?? null,
      canPush: value.permissions?.push ?? false,
      private: value.private,
    });
  }
  private async repository(name: string) {
    return this.repo(await this.api<Repo>(`/repos/${name}`));
  }
  private item(value: Item, repository: string, kind: 'issue' | 'pr'): GitHubItem {
    return GitHubItemSchema.parse({
      id: value.id,
      number: value.number,
      repository,
      title: value.title,
      body: value.body ?? '',
      url: value.html_url,
      state: value.merged || value.pull_request?.merged_at ? 'merged' : value.state,
      author: value.user?.login ?? '',
      updatedAt: value.updated_at,
      labels: value.labels?.map((x) => x.name) ?? [],
      draft: value.draft ?? false,
      kind,
    });
  }
  private mapping(id: WorkspaceId) {
    if (!this.deps.exists(id)) throw new Error('GITHUB_WORKSPACE_MISSING');
    const mapping = this.state.mappings[this.deps.identity(id)];
    if (!mapping) throw new Error('GITHUB_SELECT_REPOSITORY');
    return { ...mapping, workspaceId: id };
  }
  private requireRepository(name: string) {
    if (
      !Object.values(this.state.mappings).some(
        (m) =>
          this.deps.exists(m.workspaceId) &&
          [m.repository.fullName, m.target, m.pushRepository].includes(name),
      )
    )
      throw new Error('GITHUB_QUERY_OUTSIDE_PROJECT');
  }
  private link(id: WorkspaceId, item: GitHubItem) {
    const mapping = this.mapping(id);
    if (
      ![mapping.target, mapping.repository.fullName, mapping.pushRepository].includes(
        item.repository,
      )
    )
      throw new Error('GITHUB_QUERY_OUTSIDE_PROJECT');
    const links = this.state.links[id] ?? [];
    this.state.links[id] = [
      ...links.filter((x) => !(x.repository === item.repository && x.number === item.number)),
      item,
    ];
    this.save();
  }
  async execute(command: GitHubCommand): Promise<GitHubResult> {
    if (['disconnect', 'enable', 'authorize', 'cancel'].includes(command.action))
      this.reads.clear();
    switch (command.action) {
      case 'refresh':
        this.reads.clear();
        return {};
      case 'profile': {
        const generation = this.generation;
        const user = await this.api<{ login: string; avatar_url?: string; email?: string | null }>(
          '/user',
        );
        let email = user.email ?? undefined;
        if (!email) {
          try {
            const emails =
              await this.api<{ email: string; primary: boolean; verified: boolean }[]>(
                '/user/emails',
              );
            email = emails.find((entry) => entry.primary && entry.verified)?.email;
          } catch (error) {
            // Email access is optional and must not prevent displaying the connected account.
            if (
              !(error instanceof Error) ||
              !['GITHUB_NOT_ACCESSIBLE', 'GITHUB_PERMISSION_OR_RATE_LIMIT'].includes(error.message)
            )
              throw error;
          }
        }
        if (generation !== this.generation) throw new Error('GITHUB_CANCELLED');
        this.state.avatarUrl = this.avatarUrl(user.avatar_url);
        this.state.email = email;
        this.save();
        return this.connection();
      }
      case 'status':
        return this.connection();
      case 'enable':
        this.state.enabled = command.enabled;
        this.generation++;
        this.session = undefined;
        this.save();
        return this.connection();
      case 'disconnect':
        this.blockedUntil = 0;
        this.generation++;
        this.session = undefined;
        this.state.links = Object.fromEntries(
          Object.entries(this.state.links).map(([id, items]) => [
            id,
            items.map((item) => ({ ...item, title: '', body: '', author: '', labels: [] })),
          ]),
        );
        delete this.state.token;
        delete this.state.login;
        delete this.state.avatarUrl;
        delete this.state.email;
        delete this.state.expiresAt;
        delete this.state.connectedAt;
        this.save();
        return this.connection();
      case 'cancel':
        this.generation++;
        this.session = undefined;
        return this.connection();
      case 'authorize': {
        if (!this.clientId || !this.vault) throw new Error('GITHUB_NOT_CONFIGURED');
        const generation = ++this.generation;
        this.session = undefined;
        // Verify secure storage before asking the user to authorize.
        await this.vault.encrypt('github-storage-probe');
        const result = await this.oauth('device/code', { client_id: this.clientId });
        if (generation !== this.generation) throw new Error('GITHUB_CANCELLED');
        const data = z
          .object({
            device_code: z.string(),
            user_code: z.string(),
            verification_uri: z.literal('https://github.com/login/device'),
            expires_in: z.number().positive(),
            interval: z.number().positive().default(5),
          })
          .parse(result);
        this.session = {
          id: randomUUID(),
          code: data.device_code,
          expiresAt: Date.now() + data.expires_in * 1000,
          interval: data.interval * 1000,
          nextPoll: Date.now() + data.interval * 1000,
          generation,
        };
        await this.vault.openAuthorization(data.verification_uri);
        if (generation !== this.generation || !this.session) throw new Error('GITHUB_CANCELLED');
        return {
          authorization: {
            sessionId: this.session.id,
            userCode: data.user_code,
            verificationUrl: data.verification_uri,
            expiresAt: this.session.expiresAt,
            interval: this.session.interval,
          },
        };
      }
      case 'poll': {
        const session = this.session;
        if (!session || session.id !== command.sessionId || session.expiresAt <= Date.now())
          throw new Error('GITHUB_AUTH_EXPIRED');
        if (this.pollPending?.id === session.id) return this.pollPending.promise;
        if (Date.now() < session.nextPoll) return { pending: true };
        const operation = (async (): Promise<GitHubResult> => {
          session.nextPoll = Date.now() + session.interval;
          const result = await this.oauth('oauth/access_token', {
            client_id: this.clientId,
            device_code: session.code,
            grant_type: 'urn:ietf:params:oauth:grant-type:device_code',
          });
          if (session.generation !== this.generation) throw new Error('GITHUB_CANCELLED');
          if (result.error === 'authorization_pending') return { pending: true };
          if (result.error === 'slow_down') {
            session.interval += 5000;
            session.nextPoll = Date.now() + session.interval;
            return { pending: true };
          }
          if (typeof result.access_token !== 'string') throw new Error('GITHUB_AUTH_FAILED');
          const user = await this.api<{
            login: string;
            avatar_url?: string;
            email?: string | null;
          }>('/user', 'GET', undefined, result.access_token);
          const encrypted = await this.vault!.encrypt(result.access_token);
          if (session.generation !== this.generation) throw new Error('GITHUB_CANCELLED');
          if (this.state.login && this.state.login !== user.login) this.state.links = {};
          if (this.state.login !== user.login || !this.state.connectedAt)
            this.state.connectedAt = Date.now();
          this.state.token = encrypted;
          this.state.login = user.login;
          this.state.avatarUrl = this.avatarUrl(user.avatar_url);
          this.state.email = user.email ?? undefined;
          this.state.enabled = true;
          this.state.expiresAt =
            typeof result.expires_in === 'number'
              ? Date.now() + result.expires_in * 1000
              : undefined;
          this.session = undefined;
          this.save();
          return this.connection();
        })();
        this.pollPending = { id: session.id, promise: operation };
        try {
          return await operation;
        } finally {
          if (this.pollPending?.promise === operation) this.pollPending = undefined;
        }
      }
      case 'discover': {
        if (!this.deps.exists(command.workspaceId)) throw new Error('GITHUB_WORKSPACE_MISSING');
        const remotes = await this.deps.remotes(command.workspaceId);
        const candidates = [
          ...new Set(
            remotes
              .flatMap((r) => [
                gitHubRepositoryFromRemote(r.fetchUrl),
                gitHubRepositoryFromRemote(r.pushUrl),
              ])
              .filter((x): x is string => Boolean(x)),
          ),
        ];
        const existing = this.state.mappings[this.deps.identity(command.workspaceId)];
        const name =
          command.repository ??
          (existing && candidates.includes(existing.repository.fullName)
            ? existing.repository.fullName
            : candidates.length === 1
              ? candidates[0]
              : undefined);
        if (!name) return { candidates };
        if (!candidates.includes(name)) throw new Error('GITHUB_QUERY_OUTSIDE_PROJECT');
        const repo = await this.repository(name);
        const mapping: GitHubMapping = {
          workspaceId: command.workspaceId,
          repository: repo,
          target:
            existing?.repository.id === repo.id ? existing.target : (repo.parent ?? repo.fullName),
          pushRepository:
            existing?.repository.id === repo.id
              ? existing.pushRepository
              : repo.canPush
                ? repo.fullName
                : null,
        };
        this.state.mappings[this.deps.identity(command.workspaceId)] = mapping;
        this.save();
        return { mapping, candidates };
      }
      case 'mapping': {
        const current = this.mapping(command.workspaceId);
        const target = await this.repository(command.target);
        const root = current.repository.source ?? current.repository.fullName;
        if ((target.source ?? target.fullName) !== root)
          throw new Error('GITHUB_UNRELATED_REPOSITORY');
        if (command.pushRepository) {
          const push = await this.repository(command.pushRepository);
          if (!push.canPush || (push.source ?? push.fullName) !== root)
            throw new Error('GITHUB_PUSH_NOT_ALLOWED');
        }
        const mapping = {
          ...current,
          target: command.target,
          pushRepository: command.pushRepository,
        };
        this.state.mappings[this.deps.identity(command.workspaceId)] = mapping;
        this.save();
        return { mapping };
      }
      case 'search': {
        const repos = command.workspaceIds.map((id) => {
          const m = this.mapping(id);
          return command.scope === 'target' ? m.target : m.repository.fullName;
        });
        const query = buildGitHubQuery(command.query, command.kind, repos, this.state.login ?? '');
        let tokens: string[] = query.match(/(?:[^\s"]|"[^"]*")+/g) ?? [];
        const requested = [...new Set(repos)].filter((repo) =>
          tokens.includes(`repo:${repo.toLowerCase()}`),
        );
        const unavailableRepositories: string[] = [];
        for (const repo of requested) {
          try {
            await this.repository(repo);
          } catch (error) {
            if (error instanceof Error && error.message === 'GITHUB_NOT_ACCESSIBLE') {
              unavailableRepositories.push(repo);
              tokens = tokens.filter((token) => token !== `repo:${repo.toLowerCase()}`);
            } else throw error;
          }
        }
        if (unavailableRepositories.length === requested.length)
          return { items: [], total: 0, incomplete: true, unavailableRepositories };
        const data = await this.api<{
          items: Item[];
          total_count: number;
          incomplete_results: boolean;
        }>(
          `/search/issues?q=${encodeURIComponent(tokens.join(' '))}&sort=updated&order=desc&per_page=100&page=${command.page}`,
        );
        const scope = new Set(repos.map((x) => x.toLowerCase()));
        const items = data.items.map((value) => {
          const url = new URL(value.html_url);
          const repository = url.pathname.split('/').slice(1, 3).join('/');
          if (url.hostname !== 'github.com' || !scope.has(repository.toLowerCase()))
            throw new Error('GITHUB_QUERY_OUTSIDE_PROJECT');
          return this.item(value, repository, command.kind);
        });
        return {
          items,
          total: data.total_count,
          incomplete:
            data.incomplete_results ||
            data.total_count > 1000 ||
            unavailableRepositories.length > 0,
          unavailableRepositories,
        };
      }
      case 'detail': {
        this.requireRepository(command.repository);
        const base = `/repos/${command.repository}`;
        const value = await this.api<Item>(
          `${base}/${command.kind === 'pr' ? 'pulls' : 'issues'}/${command.number}`,
        );
        const comments = await this.api<Comment[]>(
          `${base}/issues/${command.number}/comments?per_page=100`,
        );
        const result: GitHubResult = {
          item: this.item(value, command.repository, command.kind),
          comments: comments.map((x) => ({ author: x.user?.login ?? '', body: x.body ?? '' })),
        };
        if (command.kind === 'pr') {
          const responses = await Promise.allSettled([
            this.api<File[]>(`${base}/pulls/${command.number}/files?per_page=100`),
            this.api<Comment[]>(`${base}/pulls/${command.number}/reviews?per_page=100`),
            this.api<{
              check_runs: Array<{
                name: string;
                status: string;
                conclusion: string | null;
                html_url: string | null;
              }>;
            }>(`${base}/commits/${value.head!.sha}/check-runs?per_page=100`),
            this.api<{
              statuses: Array<{ context: string; state: string; target_url: string | null }>;
            }>(`${base}/commits/${value.head!.sha}/status?per_page=100`),
          ]);
          const files = responses[0].status === 'fulfilled' ? responses[0].value : [];
          const reviews = responses[1].status === 'fulfilled' ? responses[1].value : [];
          const checks = responses[2].status === 'fulfilled' ? responses[2].value.check_runs : [];
          const statuses = responses[3].status === 'fulfilled' ? responses[3].value.statuses : [];
          result.files = files.map((file) => ({
            path: file.filename,
            status: file.status,
            patch: file.patch,
            additions: file.additions,
            deletions: file.deletions,
          }));
          result.comments!.push(
            ...reviews.map((review) => ({
              author: review.user?.login ?? '',
              body: review.body ?? '',
              state: review.state,
            })),
          );
          result.checks = [
            ...checks.map((check) => ({
              name: check.name,
              state: check.conclusion ?? check.status,
              url: check.html_url,
            })),
            ...statuses.map((check) => ({
              name: check.context,
              state: check.state,
              url: check.target_url,
            })),
          ];
          result.incomplete =
            responses.some((response) => response.status === 'rejected') ||
            [files, reviews, checks, statuses, comments].some((list) => list.length === 100);
        } else result.incomplete = comments.length === 100;
        return result;
      }
      case 'createIssue': {
        this.requireRepository(command.repository);
        const item = this.item(
          await this.api<Item>(`/repos/${command.repository}/issues`, 'POST', {
            title: command.title,
            body: command.body,
            labels: command.labels,
            assignees: command.assignees,
          }),
          command.repository,
          'issue',
        );
        return { item };
      }
      case 'forks': {
        const mapping = this.mapping(command.workspaceId);
        const repositories: GitHubRepository[] = [];
        for (let page = 1; page <= 10; page++) {
          const repos = await this.api<Repo[]>(
            `/user/repos?affiliation=owner&per_page=100&page=${page}`,
          );
          for (const repo of repos.filter((r) => r.fork)) {
            const detail = await this.repository(repo.full_name);
            if (
              (detail.source ?? detail.fullName) ===
                (mapping.repository.source ?? mapping.repository.fullName) &&
              detail.canPush
            )
              repositories.push(detail);
          }
          if (repos.length < 100) return { repositories };
        }
        return { repositories, incomplete: true };
      }
      case 'link': {
        const mapping = this.mapping(command.workspaceId);
        if (
          ![mapping.target, mapping.repository.fullName, mapping.pushRepository].includes(
            command.item.repository,
          )
        )
          throw new Error('GITHUB_QUERY_OUTSIDE_PROJECT');
        const fresh = await this.api<Item>(
          `/repos/${command.item.repository}/${command.item.kind === 'pr' ? 'pulls' : 'issues'}/${command.item.number}`,
        );
        this.link(
          command.workspaceId,
          this.item(fresh, command.item.repository, command.item.kind),
        );
        return { items: this.state.links[command.workspaceId] };
      }
      case 'links':
        this.mapping(command.workspaceId);
        return { items: this.state.links[command.workspaceId] ?? [] };
      case 'preparePull': {
        this.reads.clear();
        const mapping = this.mapping(command.workspaceId);
        const status = await this.deps.status(command.workspaceId);
        const target = await this.repository(mapping.target);
        let item: GitHubItem | undefined;
        if (status.branch && mapping.pushRepository) {
          const push = await this.repository(mapping.pushRepository);
          const existing = await this.api<Array<Item & { head: { repo?: { id: number } } }>>(
            `/repos/${mapping.target}/pulls?state=open&head=${encodeURIComponent(`${push.fullName.split('/')[0]}:${status.branch}`)}`,
          );
          const found = existing.find((value) => value.head.repo?.id === push.id);
          if (found) item = this.item(found, mapping.target, 'pr');
        }
        return {
          mapping,
          item,
          items: this.state.links[command.workspaceId] ?? [],
          pull: {
            head: status.branch,
            headSha: status.head,
            base: target.defaultBranch,
            target: mapping.target,
            pushRepository: mapping.pushRepository ?? mapping.repository.fullName,
            dirty: status.entries.length > 0,
            ahead: status.ahead,
          },
        };
      }
      case 'createPull': {
        const generation = this.generation;
        this.reads.clear();
        const id = command.workspaceId;
        if (this.writes.has(id)) throw new Error('GITHUB_OPERATION_PENDING');
        this.writes.add(id);
        try {
          const mapping = this.mapping(id);
          if (!mapping.pushRepository) throw new Error('GITHUB_SELECT_FORK');
          const status = await this.deps.status(id);
          if (status.branch !== command.expectedBranch || status.head !== command.expectedHead)
            throw new Error('GITHUB_BRANCH_CHANGED');
          if (!status.branch || !status.head || status.operation !== 'none')
            throw new Error('GITHUB_INVALID_BRANCH');
          const push = await this.repository(mapping.pushRepository);
          if (!push.canPush) throw new Error('GITHUB_PUSH_NOT_ALLOWED');
          const owner = push.fullName.split('/')[0]!;
          const head = `${owner}:${status.branch}`;
          const existing = await this.api<Array<Item & { head: { repo?: { id: number } } }>>(
            `/repos/${mapping.target}/pulls?state=open&head=${encodeURIComponent(head)}&base=${encodeURIComponent(command.base)}`,
          );
          const found = existing.find((p) => p.head.repo?.id === push.id);
          if (found) {
            const item = this.item(found, mapping.target, 'pr');
            this.link(id, item);
            return { item };
          }
          if (generation !== this.generation) throw new Error('GITHUB_CANCELLED');
          if (command.push) {
            const fresh = await this.deps.status(id);
            if (fresh.branch !== command.expectedBranch || fresh.head !== command.expectedHead)
              throw new Error('GITHUB_BRANCH_CHANGED');
            const remotes = await this.deps.remotes(id);
            let remote = remotes.find(
              (r) => gitHubRepositoryFromRemote(r.pushUrl) === push.fullName,
            )?.name;
            if (!remote) {
              remote = 'hearth-fork';
              let suffix = 2;
              while (remotes.some((r) => r.name === remote)) remote = `hearth-fork-${suffix++}`;
              await this.deps.remote({
                workspaceId: id,
                action: 'add',
                remote,
                url: `https://github.com/${push.fullName}.git`,
                fetch: false,
              });
            }
            if (generation !== this.generation) throw new Error('GITHUB_CANCELLED');
            await this.deps.remote({
              workspaceId: id,
              action: 'push-to',
              remote,
              branch: status.branch,
              setUpstream: true,
              expectedSource: { branch: status.branch, head: status.head },
            });
          }
          if (generation !== this.generation) throw new Error('GITHUB_CANCELLED');
          this.reads.clear();
          const comparison = await this.api<{ ahead_by: number }>(
            `/repos/${mapping.target}/compare/${encodeURIComponent(command.base)}...${encodeURIComponent(head)}`,
          );
          if (comparison.ahead_by === 0) throw new Error('GITHUB_NO_COMMITS');
          const value = await this.api<Item>(`/repos/${mapping.target}/pulls`, 'POST', {
            title: command.title,
            body: command.body,
            head,
            head_repo: push.fullName.split('/')[1],
            base: command.base,
            draft: command.draft,
          });
          const item = this.item(value, mapping.target, 'pr');
          this.link(id, item);
          return { item };
        } finally {
          this.writes.delete(id);
        }
      }
    }
  }
}
