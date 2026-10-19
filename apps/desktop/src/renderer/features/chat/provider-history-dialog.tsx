import { userErrorMessage } from '../../user-error-message';
import { useCallback, useDeferredValue, useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowRight01Icon,
  Chat01Icon,
  Loading03Icon,
  PlayIcon,
  Refresh01Icon,
  Search01Icon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import type {
  ProviderHistoryPreviewResult,
  ProviderHistorySession,
  ProviderInstanceId,
  WorkspaceId,
  WorkspaceTabGroupId,
} from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@hearth/ui/components/dialog';
import { Input } from '@hearth/ui/components/input';
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@hearth/ui/components/motion/select';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { cn } from '@hearth/ui/lib/utils';
import { useTranslation } from 'react-i18next';
import { ProviderIcon } from '../providers/provider-icons';

interface ProviderHistoryDialogProps {
  open: boolean;
  workspaceId?: WorkspaceId;
  targetGroupId?: WorkspaceTabGroupId;
  onOpenChange(open: boolean): void;
  onImport(
    providerInstanceId: ProviderInstanceId,
    sessionKey: string,
    targetGroupId: WorkspaceTabGroupId,
  ): Promise<void>;
}

type PreviewState =
  | { status: 'loading' }
  | { status: 'ready'; value: ProviderHistoryPreviewResult }
  | { status: 'error'; message: string };

function historySessionKey(
  session: Pick<ProviderHistorySession, 'providerInstanceId' | 'sessionKey'>,
): string {
  return `${session.providerInstanceId}:${session.sessionKey}`;
}

/** Formats a compact relative timestamp while retaining the precise local time in a tooltip. */
function ProviderHistoryTime({ value }: { value: string }) {
  const { i18n } = useTranslation();
  const date = new Date(value);
  const delta = date.getTime() - Date.now();
  const absolute = Math.abs(delta);
  const [amount, unit] =
    absolute < 60_000
      ? [Math.round(delta / 1_000), 'second']
      : absolute < 3_600_000
        ? [Math.round(delta / 60_000), 'minute']
        : absolute < 86_400_000
          ? [Math.round(delta / 3_600_000), 'hour']
          : absolute < 2_592_000_000
            ? [Math.round(delta / 86_400_000), 'day']
            : [Math.round(delta / 2_592_000_000), 'month'];
  const locale = i18n.resolvedLanguage;
  const relative = new Intl.RelativeTimeFormat(locale, { numeric: 'auto' }).format(
    amount,
    unit as Intl.RelativeTimeFormatUnit,
  );
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <time dateTime={value} className="shrink-0 tabular-nums">
          {relative}
        </time>
      </TooltipTrigger>
      <TooltipContent>{date.toLocaleString(locale)}</TooltipContent>
    </Tooltip>
  );
}

interface ProviderHistoryRowProps {
  session: ProviderHistorySession;
  expanded: boolean;
  preview?: PreviewState;
  importing: boolean;
  importDisabled: boolean;
  onToggle(): void;
  onRetry(): void;
  onImport(): void;
}

/** Renders independent disclosure and restore controls for one native session. */
function ProviderHistoryRow({
  session,
  expanded,
  preview,
  importing,
  importDisabled,
  onToggle,
  onRetry,
  onImport,
}: ProviderHistoryRowProps) {
  const { t } = useTranslation();
  const resolved = preview?.status === 'ready' ? preview.value : undefined;
  const messageCount = resolved?.messageCount ?? session.messageCount;
  const modelId = resolved?.modelId ?? session.modelId;

  return (
    <div className="border-edge border-b last:border-b-0">
      <div
        className={cn(
          'hover:bg-state-hover focus-within:bg-state-hover flex min-w-0 items-center rounded-lg transition-colors',
          expanded && 'bg-state-selected',
        )}
      >
        <button
          type="button"
          onClick={onToggle}
          aria-expanded={expanded}
          className="flex min-w-0 flex-1 items-center gap-3 rounded-lg px-3 py-3 text-left outline-none"
        >
          <ProviderIcon
            kind={session.providerKind}
            displayName={session.providerName}
            className="size-4 shrink-0"
          />
          <span className="min-w-0 flex-1">
            <span className="block truncate text-sm font-medium">{session.title}</span>
            <span className="text-muted-foreground mt-0.5 flex min-w-0 items-center gap-1.5 text-xs">
              <span className="shrink-0">{session.providerName}</span>
              {messageCount !== undefined ? (
                <>
                  <span aria-hidden="true">·</span>
                  <span className="shrink-0 tabular-nums">
                    {t('providerHistory.messageCount', { count: messageCount })}
                  </span>
                </>
              ) : null}
              <span aria-hidden="true">·</span>
              <ProviderHistoryTime value={session.updatedAt} />
              {modelId ? (
                <>
                  <span aria-hidden="true">·</span>
                  <span className="truncate" title={modelId}>
                    {modelId}
                  </span>
                </>
              ) : null}
            </span>
          </span>
          <HugeiconsIcon
            icon={ArrowRight01Icon}
            className={cn(
              'text-muted-foreground size-4 shrink-0 transition-transform',
              expanded && 'rotate-90',
            )}
            aria-hidden="true"
          />
        </button>
        <Tooltip>
          <TooltipTrigger asChild>
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              className="mr-2"
              disabled={importDisabled}
              aria-label={t('providerHistory.restore')}
              onClick={onImport}
            >
              <HugeiconsIcon
                icon={importing ? Loading03Icon : PlayIcon}
                className={cn('size-4', importing && 'animate-spin')}
                aria-hidden="true"
              />
            </Button>
          </TooltipTrigger>
          <TooltipContent side="left">{t('providerHistory.restore')}</TooltipContent>
        </Tooltip>
      </div>
      {expanded ? (
        <div className="border-edge mx-10 mb-3 border-t pt-3">
          {preview?.status === 'loading' || !preview ? (
            <div className="text-muted-foreground flex min-h-20 items-center justify-center gap-2 text-xs">
              <HugeiconsIcon icon={Loading03Icon} className="size-3.5 animate-spin" />
              {t('providerHistory.previewLoading')}
            </div>
          ) : preview.status === 'error' ? (
            <div className="flex min-h-20 flex-col items-center justify-center gap-2 text-center text-xs">
              <span className="text-destructive">
                {userErrorMessage(preview.message, 'userErrors.chat', t)}
              </span>
              <Button type="button" variant="outline" size="xs" onClick={onRetry}>
                {t('providerHistory.retry')}
              </Button>
            </div>
          ) : (
            <div className="space-y-4">
              {preview.value.firstPrompt ? (
                <PreviewSection
                  label={t('providerHistory.firstPrompt')}
                  messages={[preview.value.firstPrompt]}
                />
              ) : null}
              {preview.value.recentMessages.length > 0 ? (
                <PreviewSection
                  label={t('providerHistory.recentMessages')}
                  messages={preview.value.recentMessages}
                />
              ) : (
                <p className="text-muted-foreground text-xs">{t('providerHistory.noPreview')}</p>
              )}
              <div className="border-edge flex justify-end border-t pt-3">
                <Button
                  type="button"
                  variant="secondary"
                  size="sm"
                  disabled={importDisabled}
                  onClick={onImport}
                >
                  {importing ? (
                    <HugeiconsIcon icon={Loading03Icon} className="animate-spin" />
                  ) : (
                    <HugeiconsIcon icon={PlayIcon} />
                  )}
                  {t('providerHistory.restore')}
                </Button>
              </div>
            </div>
          )}
        </div>
      ) : null}
    </div>
  );
}

/** Displays a bounded set of transcript messages without rendering Provider-native markup. */
function PreviewSection({
  label,
  messages,
}: {
  label: string;
  messages: ProviderHistoryPreviewResult['recentMessages'];
}) {
  const { t } = useTranslation();
  return (
    <section>
      <h3 className="text-muted-foreground mb-1 text-xs font-medium">{label}</h3>
      <div className="divide-y divide-edge">
        {messages.map((message, index) => (
          <div
            key={`${message.createdAt}:${message.role}:${index}`}
            className="py-2 first:pt-1 last:pb-0"
          >
            <div className="text-muted-foreground mb-0.5 text-[length:calc(var(--ui-font-size)-3px)] font-medium">
              {message.role === 'user'
                ? t('providerHistory.userRole')
                : t('providerHistory.agentRole')}
            </div>
            <p className="text-foreground line-clamp-4 whitespace-pre-wrap break-words text-xs leading-relaxed">
              {message.content}
            </p>
          </div>
        ))}
      </div>
    </section>
  );
}

/** Lists current-Workspace Agent sessions and imports only the selected transcript. */
export function ProviderHistoryDialog({
  open,
  workspaceId,
  targetGroupId,
  onOpenChange,
  onImport,
}: ProviderHistoryDialogProps) {
  const { t } = useTranslation();
  const [sessions, setSessions] = useState<ProviderHistorySession[]>([]);
  const [failures, setFailures] = useState<string[]>([]);
  const [query, setQuery] = useState('');
  const [agentFilter, setAgentFilter] = useState('all');
  const [loading, setLoading] = useState(false);
  const [expandedKey, setExpandedKey] = useState<string>();
  const [previews, setPreviews] = useState<Record<string, PreviewState>>({});
  const [importingKey, setImportingKey] = useState<string>();
  const deferredQuery = useDeferredValue(query);
  const listGeneration = useRef(0);
  const previewGeneration = useRef(0);
  const previewRequests = useRef(new Map<string, number>());

  /** Loads the lightweight session index and ignores completions from obsolete Dialog lifecycles. */
  const loadSessions = useCallback(
    async (resetFilters: boolean): Promise<void> => {
      if (!workspaceId) return;
      const generation = ++listGeneration.current;
      previewGeneration.current += 1;
      previewRequests.current.clear();
      setExpandedKey(undefined);
      setPreviews({});
      if (resetFilters) {
        setQuery('');
        setAgentFilter('all');
      }
      setLoading(true);
      setFailures([]);
      try {
        const result = await window.hearth.chat.listProviderHistory({ workspaceId });
        if (generation !== listGeneration.current) return;
        setSessions(result.sessions);
        setFailures(
          result.failures.map(
            (failure) =>
              `${failure.providerName}: ${userErrorMessage(failure.message, 'userErrors.chat')}`,
          ),
        );
      } catch (error) {
        if (generation === listGeneration.current)
          setFailures([userErrorMessage(error, 'userErrors.chat')]);
      } finally {
        if (generation === listGeneration.current) setLoading(false);
      }
    },
    [workspaceId],
  );

  useEffect(() => {
    if (!open || !workspaceId) return;
    void loadSessions(true);
    return () => {
      listGeneration.current += 1;
      previewGeneration.current += 1;
    };
  }, [loadSessions, open, workspaceId]);

  const resumableSessions = useMemo(
    () => sessions.filter((session) => !session.importedThreadId),
    [sessions],
  );

  const agents = useMemo(() => {
    const entries = new Map<
      string,
      Pick<ProviderHistorySession, 'providerInstanceId' | 'providerKind' | 'providerName'>
    >();
    for (const session of resumableSessions) entries.set(session.providerInstanceId, session);
    return [...entries.values()];
  }, [resumableSessions]);

  const visibleSessions = useMemo(() => {
    const normalized = deferredQuery.trim().toLocaleLowerCase();
    return resumableSessions.filter(
      (session) =>
        (agentFilter === 'all' || session.providerInstanceId === agentFilter) &&
        (!normalized ||
          `${session.title} ${session.providerName} ${session.modelId ?? ''}`
            .toLocaleLowerCase()
            .includes(normalized)),
    );
  }, [agentFilter, deferredQuery, resumableSessions]);

  /** Loads one transcript preview once per Dialog lifecycle, with retry-safe request ordering. */
  const loadPreview = useCallback(
    async (session: ProviderHistorySession): Promise<void> => {
      if (!workspaceId) return;
      const key = historySessionKey(session);
      const generation = previewGeneration.current;
      const request = (previewRequests.current.get(key) ?? 0) + 1;
      previewRequests.current.set(key, request);
      setPreviews((current) => ({ ...current, [key]: { status: 'loading' } }));
      try {
        const value = await window.hearth.chat.previewProviderHistory({
          workspaceId,
          providerInstanceId: session.providerInstanceId,
          sessionKey: session.sessionKey,
        });
        if (
          generation !== previewGeneration.current ||
          previewRequests.current.get(key) !== request
        )
          return;
        setPreviews((current) => ({ ...current, [key]: { status: 'ready', value } }));
        setSessions((current) =>
          current.map((item) =>
            historySessionKey(item) === key
              ? {
                  ...item,
                  messageCount: value.messageCount,
                  ...(value.modelId ? { modelId: value.modelId } : {}),
                }
              : item,
          ),
        );
      } catch (error) {
        if (
          generation !== previewGeneration.current ||
          previewRequests.current.get(key) !== request
        )
          return;
        setPreviews((current) => ({
          ...current,
          [key]: {
            status: 'error',
            message: userErrorMessage(error, 'userErrors.chat'),
          },
        }));
      }
    },
    [workspaceId],
  );

  /** Toggles inline details and defers transcript I/O until the first expansion. */
  const toggleSession = (session: ProviderHistorySession): void => {
    const key = historySessionKey(session);
    if (expandedKey === key) {
      setExpandedKey(undefined);
      return;
    }
    setExpandedKey(key);
    if (!previews[key]) void loadPreview(session);
  };

  /** Imports and opens one native session while preventing duplicate selection requests. */
  const selectSession = async (session: ProviderHistorySession): Promise<void> => {
    if (!targetGroupId || importingKey) return;
    const key = historySessionKey(session);
    setImportingKey(key);
    try {
      await onImport(session.providerInstanceId, session.sessionKey, targetGroupId);
      onOpenChange(false);
    } catch (error) {
      setFailures([userErrorMessage(error, 'userErrors.chat')]);
    } finally {
      setImportingKey(undefined);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="overflow-hidden p-0 sm:max-w-3xl" closeLabel={t('common.close')}>
        <DialogHeader className="px-5 pt-5 pr-12">
          <DialogTitle>{t('providerHistory.title')}</DialogTitle>
          <DialogDescription>{t('providerHistory.description')}</DialogDescription>
        </DialogHeader>
        <div className="flex gap-2 px-5">
          <div className="relative min-w-0 flex-1">
            <HugeiconsIcon
              icon={Search01Icon}
              className="text-muted-foreground absolute left-3 top-1/2 size-4 -translate-y-1/2"
              aria-hidden="true"
            />
            <Input
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder={t('providerHistory.search')}
              className="pl-9"
              autoFocus
            />
          </div>
          <Select value={agentFilter} onValueChange={setAgentFilter}>
            <SelectTrigger className="w-44" aria-label={t('providerHistory.agentFilter')}>
              <SelectValue placeholder={t('providerHistory.allAgents')} />
            </SelectTrigger>
            <SelectContent className="w-full min-w-0">
              <SelectGroup>
                <SelectItem value="all">{t('providerHistory.allAgents')}</SelectItem>
                {agents.map((agent) => (
                  <SelectItem
                    key={agent.providerInstanceId}
                    value={agent.providerInstanceId}
                    label={agent.providerName}
                  >
                    <ProviderIcon
                      kind={agent.providerKind}
                      displayName={agent.providerName}
                      className="size-4 shrink-0"
                    />
                    <span className="truncate">{agent.providerName}</span>
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
          <Tooltip>
            <TooltipTrigger asChild>
              <Button
                type="button"
                variant="outline"
                size="icon"
                className="shrink-0"
                disabled={loading || Boolean(importingKey)}
                aria-label={t('providerHistory.refresh')}
                onClick={() => void loadSessions(false)}
              >
                <HugeiconsIcon
                  icon={Refresh01Icon}
                  className={cn('size-4', loading && 'animate-spin')}
                />
              </Button>
            </TooltipTrigger>
            <TooltipContent>{t('providerHistory.refresh')}</TooltipContent>
          </Tooltip>
        </div>
        <div className="max-h-[520px] min-h-48 overflow-y-auto px-2 pb-3">
          {loading ? (
            <div className="text-muted-foreground flex h-40 items-center justify-center gap-2 text-sm">
              <HugeiconsIcon icon={Loading03Icon} className="size-4 animate-spin" />
              {t('providerHistory.loading')}
            </div>
          ) : null}
          {!loading && visibleSessions.length === 0 ? (
            <div className="text-muted-foreground flex h-40 flex-col items-center justify-center gap-2 text-sm">
              <HugeiconsIcon icon={Chat01Icon} className="size-5" />
              {t('providerHistory.empty')}
            </div>
          ) : null}
          {!loading &&
            visibleSessions.map((session) => {
              const key = historySessionKey(session);
              return (
                <ProviderHistoryRow
                  key={key}
                  session={session}
                  expanded={expandedKey === key}
                  preview={previews[key]}
                  importing={importingKey === key}
                  importDisabled={!targetGroupId || Boolean(importingKey)}
                  onToggle={() => toggleSession(session)}
                  onRetry={() => void loadPreview(session)}
                  onImport={() => void selectSession(session)}
                />
              );
            })}
          {failures.length > 0 ? (
            <div className="border-destructive/30 bg-destructive/5 text-destructive mx-3 mt-2 whitespace-pre-line rounded-md border px-3 py-2 text-xs">
              {failures.join('\n')}
            </div>
          ) : null}
        </div>
      </DialogContent>
    </Dialog>
  );
}
