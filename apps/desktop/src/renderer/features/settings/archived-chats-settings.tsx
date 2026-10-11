import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { HugeiconsIcon } from '@hugeicons/react';
import { Delete02Icon, Folder01Icon, MoreHorizontalIcon } from '@hugeicons/core-free-icons';
import type { ArchivedChat, ThreadId } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { SettingsPageHeader, SettingsSearchInput } from './settings-section';
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@hearth/ui/components/motion/select';
import {
  ContextMenu,
  ContextMenuTrigger,
  ContextMenuContent,
  ContextMenuItem,
  ContextMenuGroup,
} from '@hearth/ui/components/context-menu';
import {
  AlertDialog,
  AlertDialogContent,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogCancel,
  AlertDialogAction,
} from '@hearth/ui/components/alert-dialog';
import { ProviderIcon } from '../providers/provider-icons';
import { useAppStore } from '../../store/app-store';
import { withSshAuthentication } from '../../store/ssh-workspace-state';
import { readArchivedChatViewState, writeArchivedChatViewState } from './settings-session-state';

/** Opens a group's action menu from its button while retaining shared Context Menu behavior. */
function ArchivedGroupMenu({ disabled, onDelete }: { disabled: boolean; onDelete(): void }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);

  return (
    <ContextMenu open={open} onOpenChange={setOpen}>
      <ContextMenuTrigger asChild disabled={disabled}>
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          disabled={disabled}
          aria-label={t('settings.archive.actions')}
          aria-haspopup="menu"
          aria-expanded={open}
          onClick={(event) => {
            if (open) {
              setOpen(false);
              return;
            }
            // Match the shared panel menus' invocation point at the button's lower edge.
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
          <HugeiconsIcon icon={MoreHorizontalIcon} className="size-3.5" aria-hidden />
        </Button>
      </ContextMenuTrigger>
      <ContextMenuContent
        side="left"
        align="end"
        className="settings-ui-font-size w-max max-w-[calc(100vw-1rem)]"
      >
        <ContextMenuGroup>
          <ContextMenuItem variant="destructive" disabled={disabled} onSelect={onDelete}>
            <HugeiconsIcon icon={Delete02Icon} className="size-3.5" aria-hidden />
            {t('settings.archive.deleteGroup')}
          </ContextMenuItem>
        </ContextMenuGroup>
      </ContextMenuContent>
    </ContextMenu>
  );
}

/** Resolves only the hosts involved in the requested archive operation from current bindings. */
function archiveHostIds(workspaceIds?: readonly string[]): string[] {
  const hosts = new Set<string>();
  for (const project of useAppStore.getState().projects) {
    for (const binding of project.hostBindings ?? []) {
      if (binding.host.kind !== 'ssh') continue;
      if (
        workspaceIds &&
        !project.workspaces.some(
          (workspace) => workspace.bindingId === binding.id && workspaceIds.includes(workspace.id),
        )
      )
        continue;
      hosts.add(binding.host.connectionProfileId);
    }
  }
  return [...hosts];
}

/** Manages archive records while keeping native restoration inside Runtime. */
export function ArchivedChatsSettings() {
  const { t, i18n } = useTranslation();
  const restore = useAppStore((state) => state.restoreArchivedChat);
  const [rows, setRows] = useState<ArchivedChat[]>([]);
  const restoredView = readArchivedChatViewState();
  const [query, setQuery] = useState(restoredView.query);
  const [project, setProject] = useState<string | undefined>(restoredView.project);
  const [provider, setProvider] = useState<string | undefined>(restoredView.provider);
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [deletion, setDeletion] = useState<{ label: string; ids: ThreadId[] }>();
  const generation = useRef(0);
  useEffect(() => {
    writeArchivedChatViewState({ project, provider, query });
  }, [project, provider, query]);
  const load = useCallback(async () => {
    const request = ++generation.current;
    setLoading(true);
    try {
      const result = await withSshAuthentication(archiveHostIds(), () =>
        window.hearth.chat.listArchived(),
      );
      if (request === generation.current) {
        setRows(result);
        // Reset filters whose last entry was restored or deleted so their selected labels remain valid.
        setProject((current) =>
          result.some((row) => row.projectId === current) ? current : undefined,
        );
        setProvider((current) =>
          result.some((row) => (row.thread.providerInstanceId ?? '') === current)
            ? current
            : undefined,
        );
      }
    } catch (reason) {
      if (request === generation.current) setError(String(reason));
    } finally {
      if (request === generation.current) setLoading(false);
    }
  }, []);
  useEffect(() => {
    void load();
    return () => {
      generation.current += 1;
    };
  }, [load]);
  const projects = useMemo(
    () => [...new Map(rows.map((row) => [row.projectId, row.projectName])).entries()],
    [rows],
  );
  const providers = useMemo(
    () => [
      ...new Map(
        rows.map((row) => [
          row.thread.providerInstanceId ?? '',
          { name: row.providerName, kind: row.providerKind },
        ]),
      ).entries(),
    ],
    [rows],
  );
  const filtered = rows.filter(
    (row) =>
      (!project || row.projectId === project) &&
      (provider === undefined || (row.thread.providerInstanceId ?? '') === provider) &&
      row.thread.title.toLocaleLowerCase().includes(query.trim().toLocaleLowerCase()),
  );
  const grouped = [...new Set(filtered.map((row) => row.projectId))].map((id) => ({
    id,
    name: rows.find((row) => row.projectId === id)!.projectName,
    entries: filtered.filter((row) => row.projectId === id),
  }));

  /** Resolves deletion scopes against all archive rows, independently of the active search. */
  const requestDelete = (label: string, entries: ArchivedChat[]) =>
    setDeletion({ label, ids: entries.map((entry) => entry.thread.id) });
  const deleteButton = (label: string, entries: ArchivedChat[]) => (
    <ArchivedGroupMenu disabled={busy} onDelete={() => requestDelete(label, entries)} />
  );

  return (
    <section id="archived-chats" className="flex flex-col gap-8 text-[length:var(--ui-font-size)]">
      <SettingsPageHeader
        title={t('settings.archive.title')}
        actions={
          <Button
            variant="destructive"
            size="sm"
            disabled={busy || !rows.length}
            onClick={() => requestDelete(t('settings.archive.allChats'), rows)}
          >
            <HugeiconsIcon icon={Delete02Icon} className="size-3.5" />
            {t('settings.archive.deleteAll')}
          </Button>
        }
      />
      <SettingsSearchInput
        aria-label={t('settings.archive.search')}
        placeholder={t('settings.archive.search')}
        value={query}
        onChange={(event) => setQuery(event.target.value)}
      />
      <div className="flex flex-wrap gap-2">
        <Select
          className="w-full min-w-0 sm:w-48"
          value={project === undefined ? 'all' : `id:${project}`}
          onValueChange={(value) => setProject(value === 'all' ? undefined : value.slice(3))}
        >
          <SelectTrigger className="w-full" aria-label={t('settings.archive.allProjects')}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent className="settings-ui-font-size w-full">
            <SelectGroup>
              <SelectItem value="all">{t('settings.archive.allProjects')}</SelectItem>
              {projects.map(([id, name]) => (
                <SelectItem
                  key={id}
                  value={`id:${id}`}
                  className="min-w-0 [&>span:first-child]:block [&>span:first-child]:truncate"
                >
                  {name || t('settings.archive.unknownProject')}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
        <Select
          className="w-full min-w-0 sm:w-48"
          value={provider === undefined ? 'all' : `id:${provider}`}
          onValueChange={(value) => setProvider(value === 'all' ? undefined : value.slice(3))}
        >
          <SelectTrigger className="w-full" aria-label={t('settings.archive.allProviders')}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent className="settings-ui-font-size w-full">
            <SelectGroup>
              <SelectItem value="all">{t('settings.archive.allProviders')}</SelectItem>
              {providers.map(([id, { name, kind }]) => {
                const displayName = name || t('navigation.agentProviderUnknown');
                // Share the same identity in the option and the selected value.
                const label = (
                  <span className="flex min-w-0 items-center gap-2">
                    {kind ? (
                      <ProviderIcon
                        kind={kind}
                        displayName={displayName}
                        className="size-3.5 shrink-0"
                        showTitle={false}
                      />
                    ) : null}
                    <span className="truncate">{displayName}</span>
                  </span>
                );
                return (
                  <SelectItem key={id} value={`id:${id}`} label={label} textValue={displayName}>
                    {label}
                  </SelectItem>
                );
              })}
            </SelectGroup>
          </SelectContent>
        </Select>
      </div>
      {error ? (
        <div role="alert" className="flex items-center gap-2 text-destructive">
          <span className="min-w-0 flex-1 break-words">{error}</span>
          <Button
            variant="ghost"
            onClick={() => {
              setError(undefined);
              void load();
            }}
          >
            {t('common.refresh')}
          </Button>
        </div>
      ) : null}
      {loading ? (
        <p role="status" className="text-muted-foreground">
          {t('settings.archive.loading')}
        </p>
      ) : null}
      {!loading && !filtered.length ? (
        <p className="text-muted-foreground">
          {rows.length ? t('settings.archive.noResults') : t('settings.archive.empty')}
        </p>
      ) : null}
      {grouped.map((group) => (
        <section key={group.id} className="flex flex-col gap-3">
          <header className="flex items-center gap-2">
            <HugeiconsIcon icon={Folder01Icon} className="size-3.5" />
            <h2 className="min-w-0 flex-1 truncate font-medium">
              {group.name || t('settings.archive.unknownProject')}
            </h2>
            <span className="text-muted-foreground">{group.entries.length}</span>
            {deleteButton(
              group.name,
              rows.filter((row) => row.projectId === group.id),
            )}
          </header>
          {[...new Set(group.entries.map((row) => row.thread.providerInstanceId))].map(
            (instanceId) => {
              const entries = group.entries.filter(
                (row) => row.thread.providerInstanceId === instanceId,
              );
              const identity = entries[0]!;
              return (
                <div key={instanceId ?? 'unknown'} className="rounded-lg border bg-card px-4">
                  <header className="flex items-center gap-2 py-2">
                    {identity.providerKind ? (
                      <ProviderIcon
                        kind={identity.providerKind}
                        displayName={identity.providerName}
                        className="size-3.5"
                        showTitle={false}
                      />
                    ) : null}
                    <h3 className="min-w-0 flex-1 truncate font-normal text-muted-foreground">
                      {identity.providerName || t('navigation.agentProviderUnknown')}
                    </h3>
                    {deleteButton(
                      `${group.name} / ${identity.providerName}`,
                      rows.filter(
                        (row) =>
                          row.projectId === group.id &&
                          row.thread.providerInstanceId === instanceId,
                      ),
                    )}
                  </header>
                  <ul className="divide-y">
                    {entries.map(({ thread, workspaceName }) => (
                      <li key={thread.id} className="flex items-center gap-3 py-3">
                        <div className="min-w-0 flex-1">
                          <p className="truncate">{thread.title}</p>
                          <p className="text-[calc(var(--ui-font-size)-2px)] text-muted-foreground">
                            {workspaceName} ·{' '}
                            {thread.archivedAt
                              ? new Date(thread.archivedAt).toLocaleString(i18n.resolvedLanguage)
                              : ''}
                          </p>
                        </div>
                        <Button
                          variant="ghost"
                          size="icon"
                          aria-label={t('settings.archive.deleteOne')}
                          disabled={busy}
                          onClick={() =>
                            requestDelete(
                              thread.title,
                              rows.filter((row) => row.thread.id === thread.id),
                            )
                          }
                        >
                          <HugeiconsIcon icon={Delete02Icon} className="size-3.5" />
                        </Button>
                        <Button
                          variant="secondary"
                          size="sm"
                          disabled={busy}
                          onClick={async () => {
                            setBusy(true);
                            setError(undefined);
                            try {
                              await withSshAuthentication(
                                archiveHostIds([thread.workspaceId]),
                                () => restore(thread.id),
                              );
                              await load();
                            } catch (reason) {
                              setError(String(reason));
                            } finally {
                              setBusy(false);
                            }
                          }}
                        >
                          {t('settings.archive.restore')}
                        </Button>
                      </li>
                    ))}
                  </ul>
                </div>
              );
            },
          )}
        </section>
      ))}
      <AlertDialog
        open={Boolean(deletion)}
        onOpenChange={(open) => {
          if (!open && !busy) setDeletion(undefined);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('settings.archive.deleteTitle')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('settings.archive.deleteDescription', {
                label: deletion?.label ?? '',
                count: deletion?.ids.length ?? 0,
              })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy}>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              disabled={busy}
              onClick={async (event) => {
                event.preventDefault();
                if (!deletion) return;
                setBusy(true);
                setError(undefined);
                try {
                  const result = await withSshAuthentication(
                    archiveHostIds(
                      rows
                        .filter((row) => deletion.ids.includes(row.thread.id))
                        .map((row) => row.thread.workspaceId),
                    ),
                    () => window.hearth.chat.deleteArchived({ threadIds: deletion.ids }),
                  );
                  setDeletion(undefined);
                  if (result.failures.length)
                    setError(
                      t('settings.archive.partialFailure', { count: result.failures.length }) +
                        ' ' +
                        result.failures.map((item) => item.message).join('; '),
                    );
                  await load();
                } catch (reason) {
                  setDeletion(undefined);
                  setError(String(reason));
                } finally {
                  setBusy(false);
                }
              }}
            >
              {t('settings.archive.deleteOne')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </section>
  );
}
