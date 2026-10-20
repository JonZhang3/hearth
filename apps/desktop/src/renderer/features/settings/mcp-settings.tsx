import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  Add01Icon,
  BotIcon,
  Delete02Icon,
  Edit02Icon,
  FileExportIcon,
  Login03Icon,
  Logout03Icon,
  MoreHorizontalIcon,
  Refresh01Icon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  McpAddInputSchema,
  parseMcpImport,
  unsupportedMcpFields,
  DEFAULT_MCP_WORKING_DIRECTORY,
  type McpInventory,
  type McpAddInput,
  type ProviderInstanceId,
  type ProviderSettingsEntry,
  McpServerConfigSchema,
  type McpEditReadInput,
  type McpEditSnapshot,
} from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import {
  ContextMenu,
  ContextMenuContent,
  ContextMenuItem,
  ContextMenuTrigger,
} from '@hearth/ui/components/context-menu';
import { cn } from '@hearth/ui/lib/utils';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@hearth/ui/components/dialog';
import {
  Field,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldDescription,
} from '@hearth/ui/components/field';
import { Input } from '@hearth/ui/components/input';
import { Textarea } from '@hearth/ui/components/textarea';
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@hearth/ui/components/motion/select';
import { ToggleGroup, ToggleGroupItem } from '@hearth/ui/components/toggle-group';
import { Switch } from '@hearth/ui/components/switch';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { ProviderIcon } from '../providers/provider-icons';
import { Skeleton } from '@hearth/ui/components/skeleton';
import { Spinner } from '@hearth/ui/components/spinner';
import { toast } from '@hearth/ui/components/sonner';
import { SettingsPageHeader, SettingsSearchInput, SettingsSectionPanel } from './settings-section';

const ERROR_CODES = [
  'MCP_NAME_EXISTS',
  'MCP_NAME_RESERVED',
  'MCP_CONFIG_INVALID',
  'MCP_PROVIDER_MISSING',
  'MCP_INTERFACE_UNAVAILABLE',
  'MCP_IMPORT_SINGLE',
  'MCP_IMPORT_FIELDS',
  'MCP_FORM_INVALID',
  'MCP_OPERATION_FAILED',
  'MCP_EXECUTABLE_NOT_FOUND',
  'MCP_ASSOCIATION_FAILED',
  'MCP_FIELDS_UNSUPPORTED',
  'MCP_EDIT_CONFLICT',
  'MCP_EDIT_EXPIRED',
  'MCP_TRANSPORT_IMMUTABLE',
  'MCP_SECURE_STORAGE_UNAVAILABLE',
  'MCP_LIMIT_EXCEEDED',
  'MCP_ENV_MISSING',
  'MCP_AUTH_REQUIRED',
] as const;
type ErrorCode = (typeof ERROR_CODES)[number];
function errorKey(error: unknown): ErrorCode {
  const message = error instanceof Error ? error.message : String(error);
  return ERROR_CODES.find((code) => message.includes(code)) ?? 'MCP_OPERATION_FAILED';
}

function isMcpProviderAvailable(entry: ProviderSettingsEntry): boolean {
  return entry.config.enabled && entry.terminalLaunchable;
}

function ProviderSelect({
  entries,
  value,
  onChange,
  all = false,
}: {
  entries: ProviderSettingsEntry[];
  value: string;
  onChange(value: string): void;
  all?: boolean;
}) {
  const { t } = useTranslation();
  const options = entries.map(({ config }) => ({
    value: config.instanceId,
    label: config.displayName,
    icon: (
      <ProviderIcon
        kind={config.kind}
        displayName={config.displayName}
        showTitle={false}
        className="size-3.5"
      />
    ),
  }));
  if (all)
    options.unshift({
      value: 'all' as ProviderInstanceId,
      label: t('settings.skills.filters.allAgents'),
      icon: <HugeiconsIcon icon={BotIcon} className="size-3.5" />,
    });
  return (
    <Select value={value} onValueChange={onChange} disabled={!entries.length}>
      <SelectTrigger
        className="max-w-full rounded-full px-3 font-normal"
        aria-label={t('settings.mcp.provider')}
      >
        <SelectValue className="font-normal" />
      </SelectTrigger>
      <SelectContent className="right-0 left-auto w-64 settings-ui-font-size">
        <SelectGroup>
          {options.map((option) => (
            <SelectItem
              key={option.value}
              value={option.value}
              textValue={option.label}
              label={
                <>
                  {option.icon}
                  <span className="truncate">{option.label}</span>
                </>
              }
              className="font-normal"
            >
              {option.icon}
              <span className="truncate">{option.label}</span>
            </SelectItem>
          ))}
        </SelectGroup>
      </SelectContent>
    </Select>
  );
}

/** User-scoped configuration inventory, separate from a running Chat's MCP connections. */
export function McpSettings({ entries: allEntries }: { entries: ProviderSettingsEntry[] }) {
  // Use the Registry's live CLI availability proof, including Providers awaiting authentication.
  const entries = allEntries.filter(isMcpProviderAvailable);
  const { t } = useTranslation();
  const [selected, setSelected] = useState('all');
  const [filter, setFilter] = useState('');
  const [snapshots, setSnapshots] = useState<
    Record<string, { inventory?: McpInventory; error?: ErrorCode }>
  >({});
  const [loading, setLoading] = useState(false);
  const [pending, setPending] = useState<Record<string, boolean>>({});
  const [adding, setAdding] = useState(false);
  const [editing, setEditing] = useState<McpEditReadInput>();
  const generation = useRef(0);
  const ids = JSON.stringify(entries.map((entry) => entry.config.instanceId));
  const refresh = useCallback(async () => {
    const current = ++generation.current;
    setSnapshots({});
    setLoading(true);
    await Promise.allSettled(
      (JSON.parse(ids) as ProviderInstanceId[]).map(async (id) => {
        try {
          const inventory = await window.hearth.providers.listMcp(id);
          if (current === generation.current)
            setSnapshots((previous) => ({ ...previous, [id]: { inventory } }));
        } catch (error) {
          if (current === generation.current)
            setSnapshots((previous) => ({ ...previous, [id]: { error: errorKey(error) } }));
        }
      }),
    );
    if (current === generation.current) setLoading(false);
  }, [ids]);
  useEffect(() => {
    void refresh();
    return () => {
      generation.current += 1;
    };
  }, [refresh]);
  useEffect(
    () =>
      window.hearth.providers.onMcpChanged?.(({ managedId, state }) => {
        setSnapshots((previous) =>
          Object.fromEntries(
            Object.entries(previous).map(([id, snapshot]) => [
              id,
              {
                ...snapshot,
                inventory: snapshot.inventory
                  ? {
                      ...snapshot.inventory,
                      servers: snapshot.inventory.servers.map((server) =>
                        server.managedId === managedId ? { ...server, authState: state } : server,
                      ),
                    }
                  : undefined,
              },
            ]),
          ),
        );
      }),
    [],
  );
  const providers = entries.filter(
    (entry) => selected === 'all' || entry.config.instanceId === selected,
  );
  useEffect(() => {
    if (selected !== 'all' && !entries.some((entry) => entry.config.instanceId === selected))
      setSelected('all');
  }, [entries, selected]);
  const busy = Object.values(pending).some(Boolean);
  const groups = new Map<string, McpMember[]>();
  for (const provider of providers) {
    const inventory = snapshots[provider.config.instanceId]?.inventory;
    for (const server of inventory?.servers ?? []) {
      const key = server.groupId
        ? `group:${server.groupId}`
        : JSON.stringify([provider.config.instanceId, server.name]);
      const members = groups.get(key) ?? [];
      members.push({ provider, inventory: inventory!, server });
      groups.set(key, members);
    }
  }
  const count = groups.size;
  const visibleGroups = [...groups.entries()].filter(([, members]) =>
    members.some(({ provider, server }) =>
      `${server.name} ${server.endpoint} ${server.transport} ${provider.config.displayName}`
        .toLowerCase()
        .includes(filter.trim().toLowerCase()),
    ),
  );
  async function toggle(id: ProviderInstanceId, name: string, enabled: boolean) {
    const key = JSON.stringify([id, name]);
    const current = generation.current;
    setPending((previous) => ({ ...previous, [key]: true }));
    try {
      const inventory = await window.hearth.providers.setMcpEnabled({
        providerInstanceId: id,
        name,
        enabled,
      });
      if (current === generation.current)
        setSnapshots((previous) => ({ ...previous, [id]: { inventory } }));
    } catch (error) {
      if (current === generation.current) toast.error(t(`settings.mcp.errors.${errorKey(error)}`));
    } finally {
      setPending((previous) => ({ ...previous, [key]: false }));
    }
  }
  return (
    <section id="mcp-overview" className="flex min-w-0 flex-col gap-8">
      <SettingsPageHeader
        title={
          <span className="flex items-baseline gap-3" style={{ fontSize: 'inherit' }}>
            <span style={{ fontSize: 'inherit' }}>MCP</span>
            {!loading && (
              <span className="text-[length:var(--ui-font-size)] font-normal tracking-normal whitespace-nowrap text-muted-foreground tabular-nums">
                {t('settings.mcp.count', { count })}
              </span>
            )}
          </span>
        }
        description={t('settings.mcp.description')}
      />
      <div data-slot="mcp-toolbar" className="flex min-w-0 items-center gap-3">
        <div className="min-w-0 flex-1">
          <SettingsSearchInput
            value={filter}
            onChange={(event) => setFilter(event.target.value)}
            placeholder={t('settings.skills.filterPlaceholder')}
            aria-label={t('settings.skills.filterPlaceholder')}
          />
        </div>
        <div className="ml-auto flex shrink-0 items-center gap-2">
          <Button
            variant="ghost"
            size="icon"
            disabled={!entries.length || loading || busy}
            aria-label={t('settings.mcp.refresh')}
            onClick={() => void refresh()}
          >
            {loading ? <Spinner /> : <HugeiconsIcon icon={Refresh01Icon} />}
          </Button>
          <div className="min-w-0 max-w-48">
            <ProviderSelect entries={entries} value={selected} onChange={setSelected} all />
          </div>
          <Button disabled={!entries.length || loading || busy} onClick={() => setAdding(true)}>
            <HugeiconsIcon icon={Add01Icon} data-icon="inline-start" />
            {t('settings.mcp.add')}
          </Button>
        </div>
      </div>
      {providers.map(
        ({ config }) =>
          (snapshots[config.instanceId]?.error ||
            snapshots[config.instanceId]?.inventory?.nativeError) && (
            <div
              key={config.instanceId}
              role="alert"
              className="flex items-center justify-between gap-3"
            >
              <p className="text-destructive">
                {config.displayName}:{' '}
                {t(
                  `settings.mcp.errors.${snapshots[config.instanceId]!.error ?? errorKey(snapshots[config.instanceId]!.inventory?.nativeError)}`,
                )}
              </p>
              <Button variant="outline" disabled={loading || busy} onClick={() => void refresh()}>
                {t('settings.mcp.retry')}
              </Button>
            </div>
          ),
      )}
      {visibleGroups.length > 0 && (
        <SettingsSectionPanel>
          <div className="px-4 sm:px-5">
            {visibleGroups.map(([key, members]) => (
              <McpRow
                key={key}
                members={members}
                pending={pending}
                disabled={loading || busy}
                onEdit={() =>
                  setEditing({
                    providerInstanceId: members[0]!.provider.config.instanceId,
                    name: members[0]!.server.name,
                  })
                }
                onToggle={toggle}
              />
            ))}
          </div>
        </SettingsSectionPanel>
      )}
      {loading && visibleGroups.length === 0 && (
        <div className="space-y-3" aria-label={t('settings.mcp.loading')}>
          <Skeleton className="h-8" />
          <Skeleton className="h-8" />
        </div>
      )}
      {!loading && !visibleGroups.length && (
        <p className="py-6 text-muted-foreground">
          {t(
            !entries.length
              ? 'settings.mcp.noProviders'
              : filter
                ? 'settings.mcp.noResults'
                : 'settings.mcp.empty',
          )}
        </p>
      )}
      {editing && (
        <EditMcpDialog
          target={editing}
          entries={allEntries}
          onClose={() => setEditing(undefined)}
          onChanged={() => void refresh()}
        />
      )}
      {adding && (
        <AddMcpDialog
          entries={allEntries}
          initialProviderId={selected}
          onClose={() => setAdding(false)}
          onAdded={(inventory) => {
            setSnapshots((previous) => ({
              ...previous,
              [inventory.providerInstanceId]: { inventory },
            }));
          }}
        />
      )}
    </section>
  );
}

type McpMember = {
  provider: ProviderSettingsEntry;
  inventory: McpInventory;
  server: McpInventory['servers'][number];
};
function AgentBadge({ provider }: { provider: ProviderSettingsEntry }) {
  return (
    <span className="settings-provider-badge inline-flex min-w-0 items-center gap-1 rounded-full border px-1.5 py-0.5 leading-normal text-muted-foreground">
      <ProviderIcon
        kind={provider.config.kind}
        displayName={provider.config.displayName}
        showTitle={false}
        className="size-3"
      />
      <span className="truncate">{provider.config.displayName}</span>
    </span>
  );
}
function McpRow({
  members,
  pending,
  disabled,
  onEdit,
  onToggle,
}: {
  members: McpMember[];
  pending: Record<string, boolean>;
  disabled: boolean;
  onEdit(): void;
  onToggle(id: ProviderInstanceId, name: string, enabled: boolean): Promise<void>;
}) {
  const { t } = useTranslation();
  const name = members[0]!.server.name;
  const controls = members.map(({ provider, inventory, server }) => {
    const canToggle = !!server.managedId || inventory.canToggle;
    const saving = !!pending[JSON.stringify([provider.config.instanceId, server.name])];
    return (
      <span
        key={provider.config.instanceId}
        data-slot="mcp-member"
        className="inline-flex items-center gap-2"
      >
        {saving && <Spinner aria-label={t('settings.mcp.saving')} />}
        <Tooltip>
          <TooltipTrigger asChild>
            <span className="inline-flex" tabIndex={canToggle ? undefined : 0}>
              <Switch
                checked={server.enabled}
                disabled={!canToggle || disabled || saving}
                onCheckedChange={(enabled) =>
                  void onToggle(provider.config.instanceId, server.name, enabled)
                }
                aria-label={t('settings.mcp.enable', {
                  name: `${name} · ${provider.config.displayName}`,
                })}
              />
            </span>
          </TooltipTrigger>
          <TooltipContent>
            {t(canToggle ? 'settings.mcp.nextSession' : 'settings.mcp.claudeToggleUnavailable')}
          </TooltipContent>
        </Tooltip>
      </span>
    );
  });
  return (
    <div
      data-slot="mcp-row"
      className="flex min-h-14 items-center justify-between gap-4 border-b border-edge py-3 last:border-b-0"
    >
      <div className="min-w-0 flex flex-col gap-2">
        <span data-slot="mcp-name" className="truncate" title={name}>
          {name}
        </span>
        <div className="flex flex-wrap items-center gap-3">
          {members.map((member, index) => (
            <span
              key={member.provider.config.instanceId}
              className="inline-flex items-center gap-2"
            >
              <AgentBadge provider={member.provider} />
              {members.length > 1 && controls[index]}
            </span>
          ))}
        </div>
        {members.some((m) => m.server.syncPending) && (
          <span className="text-muted-foreground">{t('settings.mcp.syncPending')}</span>
        )}
      </div>
      <div className="flex shrink-0 items-center gap-3">
        {members[0]?.server.managedId && (
          <McpAuthorization
            managedId={members[0].server.managedId}
            initialState={members[0].server.authState}
            compact
          />
        )}
        <Button
          variant="ghost"
          size="icon-sm"
          className="shrink-0 text-muted-foreground"
          disabled={disabled}
          aria-label={t('settings.mcp.editLabel', { name })}
          onClick={onEdit}
        >
          <HugeiconsIcon icon={Edit02Icon} />
        </Button>
        {members.length === 1 && controls[0]}
      </div>
    </div>
  );
}

function McpAuthorization({
  managedId,
  initialState,
  compact = false,
  onExport,
}: {
  managedId: string;
  initialState?: import('@hearth/contracts').McpAuthState;
  compact?: boolean;
  onExport?(): void;
}) {
  const { t } = useTranslation();
  const [state, setState] = useState(initialState ?? 'unauthorized');
  const [menuOpen, setMenuOpen] = useState(false);
  const [pending, setPending] = useState(false);
  const eventRevision = useRef(0);
  useEffect(() => {
    if (initialState) setState(initialState);
  }, [initialState]);
  useEffect(
    () =>
      window.hearth.providers.onMcpChanged?.((value) => {
        if (value.managedId === managedId) {
          eventRevision.current++;
          setState(value.state);
        }
      }),
    [managedId],
  );
  async function run(action: 'start' | 'cancel' | 'revoke') {
    const revision = eventRevision.current;
    setPending(true);
    try {
      const result = await window.hearth.providers.authorizeMcp({ managedId, action });
      if (eventRevision.current === revision) setState(result.state);
    } catch (error) {
      toast.error(t(`settings.mcp.errors.${errorKey(error)}`));
    } finally {
      setPending(false);
    }
  }
  const authenticated = state === 'authorized' || state === 'configured';
  return (
    <div className="flex shrink-0 items-center gap-2">
      <span
        role="status"
        aria-live="polite"
        className={cn(
          'inline-flex items-center gap-1.5 whitespace-nowrap rounded-full px-2 py-1 text-xs font-medium',
          authenticated
            ? 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-400'
            : state === 'failed'
              ? 'bg-destructive/10 text-destructive'
              : state === 'required' || state === 'client_required'
                ? 'bg-warning/10 text-warning-foreground'
                : 'bg-muted text-muted-foreground',
        )}
      >
        {state === 'authorizing' ? (
          <Spinner className="size-3" />
        ) : (
          <span className="size-1.5 rounded-full bg-current" aria-hidden="true" />
        )}
        {t(`settings.mcp.authStates.${state}`)}
      </span>
      {!authenticated && state !== 'client_required' && (
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={pending}
          onClick={() => void run(state === 'authorizing' ? 'cancel' : 'start')}
        >
          {pending && <Spinner />}
          {t(state === 'authorizing' ? 'settings.mcp.cancelAuth' : 'settings.mcp.authorize')}
        </Button>
      )}
      {!compact && (authenticated || onExport) && (
        <ContextMenu open={menuOpen} onOpenChange={setMenuOpen}>
          <ContextMenuTrigger asChild disabled={pending}>
            <Button
              type="button"
              size="icon-sm"
              variant="ghost"
              disabled={pending}
              aria-label={t('settings.mcp.authActions')}
              aria-haspopup="menu"
              aria-expanded={menuOpen}
              onClick={(event) => {
                if (menuOpen) {
                  setMenuOpen(false);
                  return;
                }
                const rect = event.currentTarget.getBoundingClientRect();
                event.currentTarget.dispatchEvent(
                  new MouseEvent('contextmenu', {
                    bubbles: true,
                    cancelable: true,
                    clientX: rect.right - 4,
                    clientY: rect.bottom + 4,
                  }),
                );
              }}
            >
              {pending ? <Spinner /> : <HugeiconsIcon icon={MoreHorizontalIcon} />}
            </Button>
          </ContextMenuTrigger>
          <ContextMenuContent
            side="left"
            align="start"
            className="settings-ui-font-size w-max max-w-[calc(100vw-1rem)]"
          >
            {authenticated && (
              <>
                <ContextMenuItem onSelect={() => void run('start')}>
                  <HugeiconsIcon icon={Login03Icon} />
                  {t('settings.mcp.reauthorize')}
                </ContextMenuItem>
                <ContextMenuItem variant="destructive" onSelect={() => void run('revoke')}>
                  <HugeiconsIcon icon={Logout03Icon} />
                  {t('settings.mcp.revoke')}
                </ContextMenuItem>
              </>
            )}
            {onExport && (
              <ContextMenuItem onSelect={onExport}>
                <HugeiconsIcon icon={FileExportIcon} />
                {t('settings.mcp.exportNative')}
              </ContextMenuItem>
            )}
          </ContextMenuContent>
        </ContextMenu>
      )}
    </div>
  );
}

function McpRemoveButton({
  snapshot,
  onChanged,
  onClose,
  onBusy,
  onStart,
  disabled,
}: {
  snapshot: McpEditSnapshot;
  onChanged(): void;
  onClose(): void;
  onBusy?(busy: boolean): void;
  onStart?(): void;
  disabled?: boolean;
}) {
  const { t } = useTranslation();
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const remove = async () => {
    if (!confirm) {
      setConfirm(true);
      return;
    }
    if (busy) return;
    setBusy(true);
    onBusy?.(true);
    onStart?.();
    try {
      const result = await window.hearth.providers.removeMcp(snapshot.editId);
      if (result.inventories.length) onChanged();
      if (result.complete) {
        toast.success(t('settings.mcp.removed'));
        onClose();
      } else {
        setFailed(true);
        for (const member of result.members.filter((member) => member.status !== 'saved'))
          toast.error(
            `${member.displayName}: ${t(`settings.mcp.errors.${errorKey(member.error)}`)}`,
          );
      }
    } catch (error) {
      toast.error(t(`settings.mcp.errors.${errorKey(error)}`));
    } finally {
      setBusy(false);
      onBusy?.(false);
    }
  };
  return (
    <Button
      type="button"
      variant="destructive"
      className="mr-auto"
      disabled={busy || disabled}
      onClick={() => void remove()}
      title={t('settings.mcp.removeHint')}
    >
      {busy ? (
        <Spinner data-icon="inline-start" />
      ) : (
        <HugeiconsIcon icon={Delete02Icon} data-icon="inline-start" />
      )}
      {t(
        failed
          ? 'settings.mcp.retryRemove'
          : confirm
            ? 'settings.mcp.confirmRemove'
            : 'settings.mcp.remove',
      )}
    </Button>
  );
}

function releaseMcpEdit(editId: string): void {
  // Runtime expiry remains the fallback if the process has already gone away.
  void window.hearth.providers.releaseMcpEdit(editId).catch(() => undefined);
}

function EditMcpDialog({
  target,
  entries,
  onClose,
  onChanged,
}: {
  target: McpEditReadInput;
  entries: ProviderSettingsEntry[];
  onClose(): void;
  onChanged(): void;
}) {
  const { t } = useTranslation();
  const [snapshot, setSnapshot] = useState<McpEditSnapshot>();
  const [error, setError] = useState<ErrorCode>();
  const [loading, setLoading] = useState(true);
  const [removing, setRemoving] = useState(false);
  const [reload, setReload] = useState(0);
  const editId = useRef<string | undefined>(undefined);
  const activeDialog = useRef(false);
  const replaceSnapshot = useCallback((value: McpEditSnapshot) => {
    if (!activeDialog.current) {
      releaseMcpEdit(value.editId);
      return;
    }
    if (editId.current && editId.current !== value.editId) releaseMcpEdit(editId.current);
    editId.current = value.editId;
    setSnapshot(value);
  }, []);
  useEffect(() => {
    let active = true;
    activeDialog.current = true;
    setLoading(true);
    setError(undefined);
    setSnapshot(undefined);
    void window.hearth.providers
      .readMcpEdit(target)
      .then((value) => {
        if (active) replaceSnapshot(value);
        else releaseMcpEdit(value.editId);
      })
      .catch((error) => {
        if (active) setError(errorKey(error));
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
      activeDialog.current = false;
      if (editId.current) releaseMcpEdit(editId.current);
      editId.current = undefined;
    };
  }, [target, reload, replaceSnapshot]);
  if (snapshot?.config)
    return (
      <AddMcpDialog
        entries={entries}
        initialProviderId={target.providerInstanceId}
        edit={snapshot}
        onEditSnapshot={replaceSnapshot}
        onClose={onClose}
        onAdded={() => onChanged()}
        onRemoved={onChanged}
      />
    );
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !removing) onClose();
      }}
    >
      <DialogContent
        className="flex max-h-[85vh] flex-col overflow-hidden sm:max-w-xl"
        closeLabel={t('settings.mcp.cancel')}
        showCloseButton={!removing}
        onEscapeKeyDown={(event) => {
          if (removing) event.preventDefault();
        }}
        onPointerDownOutside={(event) => {
          if (removing) event.preventDefault();
        }}
      >
        <DialogHeader>
          <DialogTitle>{t('settings.mcp.updateTitle', { name: target.name })}</DialogTitle>
          <DialogDescription>{t('settings.mcp.typeHint')}</DialogDescription>
        </DialogHeader>
        <div className="min-h-0 overflow-y-auto">
          {loading ? (
            <div
              role="status"
              className="flex min-h-44 flex-col items-center justify-center gap-3 py-8 text-muted-foreground"
            >
              <Spinner className="size-6" />
              <p>{t('settings.mcp.loading')}</p>
            </div>
          ) : error ? (
            <FieldError role="alert">{t(`settings.mcp.errors.${error}`)}</FieldError>
          ) : (
            <>
              <p>{t('settings.mcp.readOnly')}</p>
              <pre
                className="whitespace-pre-wrap break-all"
                style={{ fontSize: 'var(--code-font-size)' }}
              >
                {snapshot?.readOnlyDetails}
              </pre>
              {snapshot?.members.map((member) => (
                <p key={member.providerInstanceId}>
                  {member.displayName}: {member.target}
                </p>
              ))}
            </>
          )}
        </div>
        <DialogFooter className="shrink-0">
          {snapshot && (
            <McpRemoveButton
              snapshot={snapshot}
              onChanged={onChanged}
              onClose={onClose}
              onBusy={setRemoving}
            />
          )}
          <Button variant="ghost" disabled={removing} onClick={onClose}>
            {t('settings.mcp.cancel')}
          </Button>
          {error && (
            <Button onClick={() => setReload((value) => value + 1)}>
              {t('settings.mcp.retry')}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function McpProviderMultiSelect({
  entries,
  selected,
  disabled,
  onChange,
}: {
  entries: ProviderSettingsEntry[];
  selected: ProviderInstanceId[];
  disabled: boolean;
  onChange(ids: ProviderInstanceId[]): void;
}) {
  const { t } = useTranslation();
  const single = entries.find((entry) => entry.config.instanceId === selected[0]);
  const available = entries.filter(isMcpProviderAvailable);
  const selectedAvailable = available.filter((entry) => selected.includes(entry.config.instanceId));
  const allSelected = available.length > 0 && selectedAvailable.length === available.length;
  return (
    <Select
      multiple
      value={selected}
      onValueChange={(values) => onChange(values as ProviderInstanceId[])}
      disabled={disabled}
      className="w-full"
    >
      <SelectTrigger aria-label={t('settings.mcp.provider')} className="font-normal">
        <SelectValue placeholder={t('settings.mcp.provider')}>
          {selected.length === 1 && single ? (
            <>
              <ProviderIcon
                kind={single.config.kind}
                displayName={single.config.displayName}
                showTitle={false}
                className="size-3.5"
              />
              <span className="truncate">{single.config.displayName}</span>
            </>
          ) : selected.length ? (
            <>
              <HugeiconsIcon icon={BotIcon} className="size-3.5" />
              <span className="truncate tabular-nums">
                {t('settings.mcp.selectedAgents', { count: selected.length })}
              </span>
            </>
          ) : undefined}
        </SelectValue>
      </SelectTrigger>
      <SelectContent className="settings-ui-font-size">
        <SelectGroup>
          <SelectItem
            value="__all__"
            textValue={t('settings.mcp.selectAll')}
            selected={allSelected ? true : selectedAvailable.length ? 'indeterminate' : false}
            disabled={!available.length}
            aria-label={`${t('settings.mcp.selectAll')} (${selectedAvailable.length}/${available.length})`}
            onClick={(event) => {
              event.preventDefault();
              onChange(allSelected ? [] : available.map((entry) => entry.config.instanceId));
            }}
          >
            {t('settings.mcp.selectAll')}
          </SelectItem>
          {entries
            .filter(
              (entry) =>
                isMcpProviderAvailable(entry) || selected.includes(entry.config.instanceId),
            )
            .map(({ config }) => (
              <SelectItem
                key={config.instanceId}
                value={config.instanceId}
                textValue={config.displayName}
                label={config.displayName}
              >
                <ProviderIcon
                  kind={config.kind}
                  displayName={config.displayName}
                  showTitle={false}
                  className="size-3.5"
                />
                <span className="truncate">{config.displayName}</span>
              </SelectItem>
            ))}
        </SelectGroup>
      </SelectContent>
    </Select>
  );
}

function AddMcpDialog({
  entries,
  initialProviderId,
  onClose,
  onAdded,
  edit: initialEdit,
  onEditSnapshot,
  onRemoved,
}: {
  entries: ProviderSettingsEntry[];
  initialProviderId: string;
  onClose(): void;
  onAdded(result: McpInventory): void;
  edit?: McpEditSnapshot;
  onEditSnapshot?(snapshot: McpEditSnapshot): void;
  onRemoved?(): void;
}) {
  const { t } = useTranslation();
  const [edit, setEdit] = useState(initialEdit);
  const [management, setManagement] = useState(
    initialEdit?.managedId ? 'hearth' : initialEdit ? 'native' : 'hearth',
  );
  const [selected, setSelected] = useState<ProviderInstanceId[]>(() => {
    if (edit) return edit.members.map((member) => member.providerInstanceId);
    const available = entries.filter(isMcpProviderAvailable);
    if (initialProviderId === 'all') return available.map((entry) => entry.config.instanceId);
    const initial =
      available.find((entry) => entry.config.instanceId === initialProviderId) ?? available[0];
    return initial ? [initial.config.instanceId] : [];
  });
  const [groupId] = useState(() => crypto.randomUUID());
  const [results, setResults] = useState<
    Record<string, { status: 'added' | 'unrecorded' | 'failed'; error?: ErrorCode }>
  >({});
  const [draft, setDraft] = useState<McpAddInput>();
  const [operationId, setOperationId] = useState(edit?.operationId);
  const locked =
    !!operationId || Object.values(results).some((result) => result.status !== 'failed');
  const [mode, setMode] = useState('form');
  const initial = edit?.config;
  const [transport, setTransport] = useState<string>(initial?.type ?? 'stdio');
  const [name, setName] = useState(edit?.name ?? '');
  const [command, setCommand] = useState(initial?.type === 'stdio' ? initial.command : '');
  const [args, setArgs] = useState<string[]>(initial?.type === 'stdio' ? initial.args : []);
  const [url, setUrl] = useState(initial?.type === 'http' ? initial.url : '');
  const [env, setEnv] = useState<Array<[string, string]>>(
    initial?.type === 'stdio' ? Object.entries(initial.env ?? {}) : [],
  );
  const [headers, setHeaders] = useState<Array<[string, string]>>(
    initial?.type === 'http' ? Object.entries(initial.headers ?? {}) : [],
  );
  const [envVars, setEnvVars] = useState<string[]>(
    initial?.type === 'stdio' ? (initial.envVars ?? []) : [],
  );
  const [cwd, setCwd] = useState(
    edit ? (initial?.type === 'stdio' ? (initial.cwd ?? '') : '') : DEFAULT_MCP_WORKING_DIRECTORY,
  );
  const supportsCwd = selected.every((id) =>
    entries.some(
      (entry) =>
        entry.config.instanceId === id &&
        (entry.config.kind === 'codex' || entry.config.kind === 'pi'),
    ),
  );
  const [bearerTokenEnvVar, setBearerTokenEnvVar] = useState(
    initial?.type === 'http' ? (initial.bearerTokenEnvVar ?? '') : '',
  );
  const [envHeaders, setEnvHeaders] = useState<Array<[string, string]>>(
    initial?.type === 'http' ? Object.entries(initial.envHeaders ?? {}) : [],
  );
  useEffect(() => {
    if (!edit?.managedId) return;
    return window.hearth.providers.onMcpChanged?.(({ managedId, state }) => {
      if (managedId === edit.managedId)
        setEdit((previous) => previous && { ...previous, authState: state });
    });
  }, [edit?.managedId]);

  const [clientId, setClientId] = useState(edit?.oauthClient?.clientId ?? '');
  const [clientSecret, setClientSecret] = useState(edit?.oauthClient?.clientSecret ?? '');
  const [oauthScope, setOAuthScope] = useState(edit?.oauthClient?.scope ?? '');
  const [json, setJson] = useState(initial ? JSON.stringify(initial, null, 2) : '');
  const effectiveTransport = useMemo(() => {
    if (mode !== 'json') return transport;
    try {
      return parseMcpImport(json, name).config.type;
    } catch {
      return transport;
    }
  }, [mode, transport, json, name]);
  const [error, setError] = useState<ErrorCode>();
  const [pending, setPending] = useState(false);
  const [removing, setRemoving] = useState(false);
  const unavailable =
    !edit?.managedId &&
    selected.some(
      (id) =>
        !entries.some((entry) => entry.config.instanceId === id && isMcpProviderAvailable(entry)),
    );
  const mounted = useRef(true);
  const submitting = useRef(false);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  async function submit(event: React.FormEvent) {
    event.preventDefault();
    if (submitting.current) return;
    setError(undefined);
    let input: McpAddInput;
    if (!selected.length) {
      setError('MCP_FORM_INVALID');
      return;
    }
    try {
      function pairs(rows: Array<[string, string]>): Record<string, string> {
        if (
          rows.some(([key]) => !key.trim()) ||
          new Set(rows.map(([key]) => key.trim())).size !== rows.length
        )
          throw new Error('MCP_FORM_INVALID');
        return Object.fromEntries(rows.map(([key, value]) => [key.trim(), value]));
      }
      const entry =
        mode === 'json'
          ? parseMcpImport(json, name.trim())
          : {
              name: name.trim(),
              config:
                transport === 'stdio'
                  ? {
                      type: 'stdio',
                      command,
                      args,
                      env: pairs(env),
                      ...(envVars.length ? { envVars: envVars.map((name) => name.trim()) } : {}),
                      ...(cwd.trim() &&
                      (supportsCwd || cwd.trim() !== DEFAULT_MCP_WORKING_DIRECTORY)
                        ? { cwd: cwd.trim() }
                        : {}),
                    }
                  : {
                      type: 'http',
                      url,
                      headers: pairs(headers),
                      ...(bearerTokenEnvVar.trim()
                        ? { bearerTokenEnvVar: bearerTokenEnvVar.trim() }
                        : {}),
                      ...(envHeaders.length ? { envHeaders: pairs(envHeaders) } : {}),
                    },
            };
      if ((clientSecret || oauthScope.trim()) && !clientId.trim())
        throw new Error('MCP_FORM_INVALID');
      input =
        locked && draft
          ? draft
          : edit
            ? {
                providerInstanceId: selected[0]!,
                name: edit.name,
                config: McpServerConfigSchema.parse(entry.config),
              }
            : McpAddInputSchema.parse({
                providerInstanceId: selected[0],
                groupId,
                ...entry,
                management: entry.config.type === 'http' ? management : 'native',
                ...(entry.config.type === 'http' && management === 'hearth' && clientId.trim()
                  ? {
                      oauthClient: {
                        clientId: clientId.trim(),
                        ...(clientSecret ? { clientSecret } : {}),
                        ...(oauthScope.trim() ? { scope: oauthScope.trim() } : {}),
                      },
                    }
                  : {}),
              });
      if (
        input.management === 'hearth' &&
        selected.some((id) =>
          entries.some(
            (entry) =>
              entry.config.instanceId === id &&
              entry.config.kind === 'opencode' &&
              entry.config.serverUrl,
          ),
        )
      )
        throw new Error('MCP_INTERFACE_UNAVAILABLE');
      if (edit && input.config.type !== edit.config?.type)
        throw new Error('MCP_TRANSPORT_IMMUTABLE');
      if (
        entries.some(
          (entry) =>
            selected.includes(entry.config.instanceId) &&
            unsupportedMcpFields(input.config, entry.config.kind).length,
        )
      )
        throw new Error('MCP_FIELDS_UNSUPPORTED');
    } catch (error) {
      setError(errorKey(error) === 'MCP_OPERATION_FAILED' ? 'MCP_FORM_INVALID' : errorKey(error));
      return;
    }
    submitting.current = true;
    setDraft(input);
    setPending(true);
    if (edit) {
      try {
        const result = operationId
          ? await window.hearth.providers.retryMcpEdit(operationId)
          : await window.hearth.providers.updateMcp({
              editId: edit.editId,
              config: input.config,
              ...(edit.managedId && clientId.trim()
                ? {
                    oauthClient: {
                      clientId: clientId.trim(),
                      ...(clientSecret ? { clientSecret } : {}),
                      ...(oauthScope.trim() ? { scope: oauthScope.trim() } : {}),
                    },
                  }
                : {}),
            });
        setResults(
          Object.fromEntries(
            result.members.map((member) => [
              member.providerInstanceId,
              {
                status: member.status === 'saved' ? 'added' : 'failed',
                error: member.error ? errorKey(member.error) : undefined,
              },
            ]),
          ),
        );
        for (const inventory of result.inventories) onAdded(inventory);
        const remainsPending =
          result.pending ?? (!result.complete && result.members.some((m) => m.status === 'saved'));
        setOperationId(remainsPending ? result.operationId : undefined);
        if (!remainsPending && result.members.some((m) => m.error === 'MCP_EDIT_CONFLICT')) {
          toast.error(t('settings.mcp.errors.MCP_EDIT_CONFLICT'));
          onClose();
        }
        if (result.complete) {
          toast.success(t('settings.mcp.saved'));
          onClose();
        }
      } catch (error) {
        setError(errorKey(error));
      } finally {
        submitting.current = false;
        if (mounted.current) setPending(false);
      }
      return;
    }
    const next = { ...results };
    await Promise.allSettled(
      selected
        .filter((id) => results[id]?.status !== 'added')
        .map(async (id) => {
          try {
            // Availability changes must not discard the draft or repeat successful writes.
            if (
              !entries.some(
                (entry) => entry.config.instanceId === id && isMcpProviderAvailable(entry),
              )
            )
              throw new Error('MCP_PROVIDER_MISSING');
            const result = await window.hearth.providers.addMcp({
              ...input,
              providerInstanceId: id,
              associationOnly: results[id]?.status === 'unrecorded',
            });
            next[id] = { status: result.associationError ? 'unrecorded' : 'added' };
            if (mounted.current) onAdded(result);
          } catch (error) {
            next[id] = {
              status: results[id]?.status === 'unrecorded' ? 'unrecorded' : 'failed',
              error: errorKey(error),
            };
          }
        }),
    );
    submitting.current = false;
    if (!mounted.current) return;
    setResults(next);
    setPending(false);
    if (selected.every((id) => next[id]?.status === 'added')) {
      toast.success(t('settings.mcp.added'));
      onClose();
    }
  }
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !pending) onClose();
      }}
    >
      <DialogContent
        className="flex max-h-[85vh] flex-col overflow-hidden sm:max-w-xl"
        showCloseButton={!pending}
        closeLabel={t('settings.mcp.cancel')}
        onEscapeKeyDown={(event) => {
          if (pending) event.preventDefault();
        }}
        onPointerDownOutside={(event) => {
          if (pending) event.preventDefault();
        }}
      >
        <DialogHeader className="shrink-0">
          <DialogTitle>
            {edit ? t('settings.mcp.updateTitle', { name: edit.name }) : t('settings.mcp.add')}
          </DialogTitle>
          <DialogDescription>
            {t(
              edit
                ? 'settings.mcp.typeHint'
                : effectiveTransport === 'http' && management === 'hearth'
                  ? 'settings.mcp.managedDescription'
                  : 'settings.mcp.multiDescription',
            )}
          </DialogDescription>
        </DialogHeader>
        <form
          onSubmit={(event) => void submit(event)}
          className="flex min-h-0 min-w-0 flex-1 flex-col gap-5"
        >
          <div
            data-slot="mcp-form-scroll"
            className="-mx-4 flex min-h-0 flex-col gap-5 overflow-y-auto px-4"
          >
            <fieldset disabled={pending || locked || removing} className="min-w-0">
              <FieldGroup>
                <Field>
                  <FieldLabel>{t('settings.mcp.provider')}</FieldLabel>
                  {edit ? (
                    <div className="flex flex-col gap-2">
                      <dl className="grid min-w-0 grid-cols-[auto_minmax(0,1fr)] items-start gap-x-4 gap-y-2">
                        {edit.members.map((member) => (
                          <div key={member.providerInstanceId} className="contents">
                            <dt className="inline-flex items-center gap-1.5">
                              <ProviderIcon
                                kind={member.kind}
                                displayName={member.displayName}
                                showTitle={false}
                                className="size-3.5"
                              />
                              {member.displayName}
                            </dt>
                            <dd className="min-w-0 break-all text-muted-foreground">
                              {member.target}
                              {member.error && (
                                <FieldDescription>
                                  {t(`settings.mcp.errors.${errorKey(member.error)}`)}
                                </FieldDescription>
                              )}
                            </dd>
                          </div>
                        ))}
                      </dl>
                      {operationId && (
                        <FieldDescription>{t('settings.mcp.syncPending')}</FieldDescription>
                      )}
                    </div>
                  ) : (
                    <McpProviderMultiSelect
                      entries={entries}
                      selected={selected}
                      disabled={pending || locked}
                      onChange={(ids) => {
                        setSelected(ids);
                        setResults({});
                        setError(undefined);
                      }}
                    />
                  )}
                  {unavailable && (
                    <FieldError>{t('settings.mcp.errors.MCP_PROVIDER_MISSING')}</FieldError>
                  )}
                </Field>
                {effectiveTransport === 'http' && (
                  <Field className="rounded-lg bg-sunken p-4">
                    <FieldLabel>{t('settings.mcp.management')}</FieldLabel>
                    {edit ? (
                      <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-3">
                        <div className="min-w-0 flex-1 basis-56 space-y-1">
                          <p className="flex min-h-8 items-center font-medium">
                            {t(edit.managedId ? 'settings.mcp.managed' : 'settings.mcp.native')}
                          </p>
                        </div>
                        {edit.managedId ? (
                          <McpAuthorization
                            managedId={edit.managedId}
                            initialState={edit.authState}
                            onExport={async () => {
                              setPending(true);
                              try {
                                const exports = await Promise.allSettled(
                                  edit.members.map((member) =>
                                    window.hearth.providers.addMcp({
                                      providerInstanceId: member.providerInstanceId,
                                      name: edit.name,
                                      config: edit.config!,
                                      management: 'native',
                                      allowExisting: true,
                                    }),
                                  ),
                                );
                                const failed = exports.find(
                                  (result) => result.status === 'rejected',
                                );
                                if (failed?.status === 'rejected') throw failed.reason;
                                toast.success(t('settings.mcp.exported'));
                              } catch (error) {
                                setError(errorKey(error));
                              } finally {
                                setPending(false);
                              }
                            }}
                          />
                        ) : (
                          edit.config?.type === 'http' && (
                            <Button
                              type="button"
                              variant="outline"
                              className="shrink-0"
                              onClick={async () => {
                                setPending(true);
                                try {
                                  const snapshot = await window.hearth.providers.adoptMcp({
                                    providerInstanceId: edit.members[0]!.providerInstanceId,
                                    name: edit.name,
                                  });
                                  onEditSnapshot?.(snapshot);
                                  setEdit(snapshot);
                                  setManagement('hearth');
                                  if (snapshot.config?.type === 'http') {
                                    setUrl(snapshot.config.url);
                                    setHeaders(Object.entries(snapshot.config.headers ?? {}));
                                    setBearerTokenEnvVar(snapshot.config.bearerTokenEnvVar ?? '');
                                    setEnvHeaders(Object.entries(snapshot.config.envHeaders ?? {}));
                                    setJson(JSON.stringify(snapshot.config, null, 2));
                                  }
                                  for (const member of snapshot.members)
                                    onAdded(
                                      await window.hearth.providers.listMcp(
                                        member.providerInstanceId,
                                      ),
                                    );
                                } catch (error) {
                                  setError(errorKey(error));
                                } finally {
                                  setPending(false);
                                }
                              }}
                            >
                              {t('settings.mcp.adopt')}
                            </Button>
                          )
                        )}
                      </div>
                    ) : (
                      <ToggleGroup
                        type="single"
                        value={management}
                        onValueChange={(value) => {
                          if (value) setManagement(value);
                        }}
                      >
                        <ToggleGroupItem value="hearth">
                          {t('settings.mcp.managed')}
                        </ToggleGroupItem>
                        <ToggleGroupItem value="native">{t('settings.mcp.native')}</ToggleGroupItem>
                      </ToggleGroup>
                    )}
                    <FieldDescription>
                      {t(
                        edit
                          ? edit.managedId
                            ? 'settings.mcp.managedHint'
                            : 'settings.mcp.nativeEditHint'
                          : management === 'hearth'
                            ? 'settings.mcp.managedHint'
                            : 'settings.mcp.nativeHint',
                      )}
                    </FieldDescription>
                    {!edit &&
                      management === 'hearth' &&
                      selected.some((id) =>
                        entries.some(
                          (e) =>
                            e.config.instanceId === id &&
                            e.config.kind === 'opencode' &&
                            e.config.serverUrl,
                        ),
                      ) && <FieldError>{t('settings.mcp.externalUnavailable')}</FieldError>}
                  </Field>
                )}
                <ToggleGroup
                  type="single"
                  value={mode}
                  onValueChange={(value) => {
                    if (value) {
                      setMode(value);
                      setError(undefined);
                    }
                  }}
                  aria-label={t('settings.mcp.addMethod')}
                >
                  <ToggleGroupItem value="form">{t('settings.mcp.form')}</ToggleGroupItem>
                  <ToggleGroupItem value="json">{t('settings.mcp.json')}</ToggleGroupItem>
                </ToggleGroup>
                {edit?.managedId &&
                  (edit.authState === 'client_required' || !!edit.oauthClient) && (
                    <details
                      className="min-w-0"
                      open={edit.authState === 'client_required' || undefined}
                    >
                      <summary className="cursor-pointer text-muted-foreground focus-visible:outline focus-visible:outline-ring">
                        {t('settings.mcp.oauthAdvanced')}
                      </summary>
                      <div className="mt-4 flex flex-col gap-4">
                        <FieldDescription>{t('settings.mcp.oauthClientHint')}</FieldDescription>
                        <Field>
                          <FieldLabel htmlFor="mcp-client-id">Client ID</FieldLabel>
                          <Input
                            id="mcp-client-id"
                            value={clientId}
                            onChange={(e) => setClientId(e.target.value)}
                            autoComplete="off"
                          />
                        </Field>
                        <Field>
                          <FieldLabel htmlFor="mcp-client-secret">Client secret</FieldLabel>
                          <Input
                            id="mcp-client-secret"
                            type="password"
                            value={clientSecret}
                            onChange={(e) => setClientSecret(e.target.value)}
                            autoComplete="new-password"
                          />
                        </Field>
                        <Field>
                          <FieldLabel htmlFor="mcp-oauth-scope">Scope</FieldLabel>
                          <Input
                            id="mcp-oauth-scope"
                            value={oauthScope}
                            onChange={(e) => setOAuthScope(e.target.value)}
                            autoComplete="off"
                          />
                        </Field>
                      </div>
                    </details>
                  )}
                {!edit && (
                  <Field
                    data-invalid={
                      error === 'MCP_FORM_INVALID' ||
                      error === 'MCP_NAME_EXISTS' ||
                      error === 'MCP_NAME_RESERVED'
                    }
                  >
                    <FieldLabel htmlFor="mcp-name">{t('settings.mcp.name')}</FieldLabel>
                    <Input
                      id="mcp-name"
                      aria-invalid={
                        error === 'MCP_FORM_INVALID' ||
                        error === 'MCP_NAME_EXISTS' ||
                        error === 'MCP_NAME_RESERVED'
                      }
                      autoFocus
                      value={name}
                      onChange={(event) => setName(event.target.value)}
                      placeholder="my-server"
                    />
                    <FieldDescription>{t('settings.mcp.nameHint')}</FieldDescription>
                  </Field>
                )}
                {mode === 'json' ? (
                  <Field data-invalid={!!error}>
                    <FieldLabel htmlFor="mcp-json">{t('settings.mcp.json')}</FieldLabel>
                    <Textarea
                      id="mcp-json"
                      aria-invalid={!!error}
                      value={json}
                      onChange={(event) => setJson(event.target.value)}
                      rows={9}
                      spellCheck={false}
                      style={{ fontSize: 'var(--code-font-size)' }}
                    />
                    <FieldDescription>{t('settings.mcp.jsonHint')}</FieldDescription>
                  </Field>
                ) : (
                  <>
                    {edit ? (
                      <div
                        className="flex items-center justify-between gap-3"
                        data-slot="mcp-edit-transport"
                      >
                        <span className="text-muted-foreground">{t('settings.mcp.transport')}</span>
                        <span className="font-medium">
                          {transport === 'stdio' ? 'STDIO' : 'HTTP'}
                        </span>
                      </div>
                    ) : (
                      <ToggleGroup
                        type="single"
                        value={transport}
                        onValueChange={(value) => value && setTransport(value)}
                        aria-label={t('settings.mcp.transport')}
                      >
                        <ToggleGroupItem value="stdio">stdio</ToggleGroupItem>
                        <ToggleGroupItem value="http">HTTP</ToggleGroupItem>
                      </ToggleGroup>
                    )}
                    {transport === 'stdio' ? (
                      <>
                        <Field>
                          <FieldLabel htmlFor="mcp-command">{t('settings.mcp.command')}</FieldLabel>
                          <Input
                            id="mcp-command"
                            value={command}
                            onChange={(event) => setCommand(event.target.value)}
                            placeholder="npx"
                          />
                        </Field>
                        <Field>
                          <FieldLabel>{t('settings.mcp.args')}</FieldLabel>
                          {args.map((arg, index) => (
                            <div key={index} className="flex gap-2">
                              <Input
                                aria-label={t('settings.mcp.argument', { index: index + 1 })}
                                value={arg}
                                onChange={(event) =>
                                  setArgs(
                                    args.map((value, i) =>
                                      i === index ? event.target.value : value,
                                    ),
                                  )
                                }
                              />
                              <Button
                                type="button"
                                variant="ghost"
                                size="icon"
                                aria-label={t('settings.mcp.remove')}
                                onClick={() => setArgs(args.filter((_, i) => i !== index))}
                              >
                                <HugeiconsIcon icon={Delete02Icon} />
                              </Button>
                            </div>
                          ))}
                          <Button
                            type="button"
                            variant="outline"
                            className="self-start"
                            onClick={() => setArgs([...args, ''])}
                          >
                            {t('settings.mcp.addArgument')}
                          </Button>
                        </Field>
                        <KeyValueFields
                          label={t('settings.mcp.env')}
                          rows={env}
                          onChange={setEnv}
                        />
                        <StringListField
                          label={t('settings.mcp.envVars')}
                          description={t('settings.mcp.envVarsHint')}
                          rows={envVars}
                          onChange={setEnvVars}
                        />
                        <Field>
                          <FieldLabel htmlFor="mcp-cwd">{t('settings.mcp.cwd')}</FieldLabel>
                          <Input
                            id="mcp-cwd"
                            value={cwd}
                            onChange={(event) => setCwd(event.target.value)}
                            placeholder={DEFAULT_MCP_WORKING_DIRECTORY}
                          />
                          <FieldDescription>{t('settings.mcp.cwdHint')}</FieldDescription>
                        </Field>
                      </>
                    ) : (
                      <>
                        <Field>
                          <FieldLabel htmlFor="mcp-url">URL</FieldLabel>
                          <Input
                            id="mcp-url"
                            value={url}
                            onChange={(event) => setUrl(event.target.value)}
                            placeholder="https://example.com/mcp"
                          />
                        </Field>
                        <Field>
                          <FieldLabel htmlFor="mcp-bearer-env">
                            {t('settings.mcp.bearerTokenEnvVar')}
                          </FieldLabel>
                          <Input
                            id="mcp-bearer-env"
                            value={bearerTokenEnvVar}
                            onChange={(event) => setBearerTokenEnvVar(event.target.value)}
                            placeholder="MCP_BEARER_TOKEN"
                            autoComplete="off"
                            spellCheck={false}
                          />
                          <FieldDescription>{t('settings.mcp.bearerHint')}</FieldDescription>
                        </Field>
                        <KeyValueFields
                          label={t('settings.mcp.headers')}
                          rows={headers}
                          onChange={setHeaders}
                        />
                        <KeyValueFields
                          label={t('settings.mcp.envHeaders')}
                          description={t('settings.mcp.envHeadersHint')}
                          rows={envHeaders}
                          onChange={setEnvHeaders}
                          secret={false}
                          valuePlaceholder="MCP_API_KEY"
                        />
                      </>
                    )}
                  </>
                )}
              </FieldGroup>
            </fieldset>
            {error ? (
              <FieldError role="alert">{t(`settings.mcp.errors.${error}`)}</FieldError>
            ) : null}
            {Object.keys(results).length > 0 && (
              <div className="space-y-2" role="status">
                {selected.map((id) => (
                  <p
                    key={id}
                    className={
                      results[id]?.status === 'added' ? 'text-muted-foreground' : 'text-destructive'
                    }
                  >
                    {entries.find((entry) => entry.config.instanceId === id)?.config.displayName ??
                      id}
                    :{' '}
                    {results[id]?.status === 'added'
                      ? t(edit ? 'settings.mcp.saved' : 'settings.mcp.added')
                      : results[id]?.status === 'unrecorded'
                        ? t('settings.mcp.unrecorded')
                        : t(`settings.mcp.errors.${results[id]?.error ?? 'MCP_OPERATION_FAILED'}`)}
                  </p>
                ))}
              </div>
            )}
          </div>
          <DialogFooter className="shrink-0">
            {edit && (
              <McpRemoveButton
                snapshot={edit}
                disabled={pending}
                onClose={onClose}
                onChanged={() => onRemoved?.()}
                onBusy={setPending}
                onStart={() => setRemoving(true)}
              />
            )}
            <Button type="button" variant="ghost" disabled={pending} onClick={onClose}>
              {t('settings.mcp.cancel')}
            </Button>
            <Button type="submit" disabled={pending || removing || !selected.length}>
              {pending ? <Spinner data-icon="inline-start" /> : null}
              {t(
                Object.keys(results).length || operationId
                  ? 'settings.mcp.retryFailed'
                  : edit
                    ? 'settings.mcp.save'
                    : 'settings.mcp.add',
              )}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function KeyValueFields({
  label,
  rows,
  onChange,
  description,
  secret = true,
  valuePlaceholder,
}: {
  label: string;
  rows: Array<[string, string]>;
  onChange(rows: Array<[string, string]>): void;
  description?: string;
  secret?: boolean;
  valuePlaceholder?: string;
}) {
  const { t } = useTranslation();
  return (
    <Field>
      <FieldLabel>{label}</FieldLabel>
      {rows.map(([key, value], index) => (
        <div key={index} className="flex gap-2">
          <Input
            className="min-w-0 flex-1"
            aria-label={`${label} ${t('settings.mcp.key')} ${index + 1}`}
            value={key}
            placeholder={t('settings.mcp.key')}
            onChange={(event) =>
              onChange(rows.map((row, i) => (i === index ? [event.target.value, value] : row)))
            }
          />
          <Input
            className="min-w-0 flex-1"
            type={secret ? 'password' : 'text'}
            autoComplete="off"
            aria-label={`${label} ${t('settings.mcp.value')} ${index + 1}`}
            value={value}
            placeholder={valuePlaceholder ?? t('settings.mcp.value')}
            onChange={(event) =>
              onChange(rows.map((row, i) => (i === index ? [key, event.target.value] : row)))
            }
          />
          <Button
            type="button"
            variant="ghost"
            size="icon"
            aria-label={t('settings.mcp.remove')}
            onClick={() => onChange(rows.filter((_, i) => i !== index))}
          >
            <HugeiconsIcon icon={Delete02Icon} />
          </Button>
        </div>
      ))}
      <Button
        type="button"
        variant="outline"
        className="self-start"
        onClick={() => onChange([...rows, ['', '']])}
      >
        {t('settings.mcp.addEntry')}
      </Button>
      {description && <FieldDescription>{description}</FieldDescription>}
    </Field>
  );
}

function StringListField({
  label,
  description,
  rows,
  onChange,
}: {
  label: string;
  description: string;
  rows: string[];
  onChange(rows: string[]): void;
}) {
  const { t } = useTranslation();
  return (
    <Field>
      <FieldLabel>{label}</FieldLabel>
      {rows.map((value, index) => (
        <div key={index} className="flex gap-2">
          <Input
            aria-label={`${label} ${index + 1}`}
            value={value}
            placeholder="MCP_API_KEY"
            spellCheck={false}
            onChange={(event) =>
              onChange(rows.map((row, i) => (i === index ? event.target.value : row)))
            }
          />
          <Button
            type="button"
            variant="ghost"
            size="icon"
            aria-label={t('settings.mcp.remove')}
            onClick={() => onChange(rows.filter((_, i) => i !== index))}
          >
            <HugeiconsIcon icon={Delete02Icon} />
          </Button>
        </div>
      ))}
      <Button
        type="button"
        variant="outline"
        className="self-start"
        onClick={() => onChange([...rows, ''])}
      >
        {t('settings.mcp.addVariable')}
      </Button>
      <FieldDescription>{description}</FieldDescription>
    </Field>
  );
}
