import { userErrorMessage } from '../../user-error-message';
import {
  Add01Icon,
  Cancel01Icon,
  ComputerTerminal01Icon,
  Delete02Icon,
  Edit02Icon,
  Loading03Icon,
  PlayIcon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import type {
  Project,
  ScriptDefinition,
  WorkspaceId,
  WorkspaceTabGroupId,
} from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@hearth/ui/components/dropdown-menu';
import { toast } from '@hearth/ui/components/sonner';
import { useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useAppStore } from '../../store/app-store';
import { ScriptCommandDialogs, type ScriptEditorState } from './script-command-dialogs';

const EMPTY_SCRIPTS: ScriptDefinition[] = [];

export function ScriptsControl({
  project,
  workspaceId,
  groupId,
  buttonClassName,
}: {
  project: Project;
  workspaceId: WorkspaceId;
  groupId: WorkspaceTabGroupId;
  buttonClassName?: string;
}) {
  const { t } = useTranslation();
  const storedScripts = useAppStore((state) => state.scriptsByProject[project.id]);
  const scriptRuns = useAppStore((state) => state.scriptRuns);
  const scripts = storedScripts ?? EMPTY_SCRIPTS;
  const runs = useMemo(
    () => scriptRuns.filter((run) => run.workspaceId === workspaceId),
    [scriptRuns, workspaceId],
  );
  const loadScripts = useAppStore((state) => state.loadScripts);
  const runScript = useAppStore((state) => state.runScript);
  const stopScript = useAppStore((state) => state.stopScript);
  const activateTab = useAppStore((state) => state.activateTab);
  const [menuOpen, setMenuOpen] = useState(false);
  const [editor, setEditor] = useState<ScriptEditorState>(null);
  const [deleting, setDeleting] = useState<ScriptDefinition>();
  const [busyId, setBusyId] = useState<string>();

  useEffect(() => {
    void loadScripts(project.id).catch(() => undefined);
  }, [loadScripts, project.id]);

  const run = async (script: ScriptDefinition): Promise<void> => {
    setBusyId(script.id);
    try {
      await runScript(script.id, groupId);
    } catch (reason) {
      toast.error(userErrorMessage(reason, 'userErrors.scripts'));
    } finally {
      setBusyId(undefined);
    }
  };

  const stop = async (script: ScriptDefinition): Promise<void> => {
    setBusyId(script.id);
    try {
      const result = await stopScript(script.id, workspaceId);
      if (result.status === 'still-running') toast.error(t('scripts.stopTimeout'));
    } catch (reason) {
      toast.error(userErrorMessage(reason, 'userErrors.scripts'));
    } finally {
      setBusyId(undefined);
    }
  };

  return (
    <>
      <DropdownMenu open={menuOpen} onOpenChange={setMenuOpen}>
        <DropdownMenuTrigger asChild>
          <Button
            variant="ghost"
            size="icon-sm"
            className={buttonClassName}
            aria-label={t('scripts.title')}
            title={t('scripts.title')}
          >
            <HugeiconsIcon icon={PlayIcon} strokeWidth={1.75} />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" sideOffset={6} className="w-80">
          <DropdownMenuGroup>
            <DropdownMenuLabel>{t('scripts.title')}</DropdownMenuLabel>
            {scripts.length === 0 ? (
              <div className="px-2 py-5 text-center">
                <p className="text-sm font-medium">{t('scripts.emptyTitle')}</p>
                <p className="mt-1 text-xs text-muted-foreground">
                  {t('scripts.emptyMenuDescription')}
                </p>
              </div>
            ) : (
              scripts.map((script) => {
                const active = runs.find((run) => run.scriptId === script.id);
                const locked = scriptRuns.some((run) => run.scriptId === script.id);
                const busy = busyId === script.id || active?.state === 'stopping';
                return (
                  <div
                    key={script.id}
                    className="flex items-center gap-1 rounded-md focus-within:bg-state-hover"
                  >
                    <DropdownMenuItem
                      className="min-w-0 flex-1"
                      disabled={busy}
                      onSelect={() => void (active ? activateTab(active.tabId) : run(script))}
                    >
                      <HugeiconsIcon
                        icon={busy ? Loading03Icon : active ? ComputerTerminal01Icon : PlayIcon}
                        className={busy ? 'animate-spin' : undefined}
                      />
                      <span className="min-w-0 flex-1">
                        <span className="block truncate">{script.name}</span>
                        <span className="block truncate text-[11px] text-muted-foreground">
                          {active ? t(`scripts.state.${active.state}`) : script.command}
                        </span>
                      </span>
                    </DropdownMenuItem>
                    <div className="flex items-center gap-0.5 pr-1">
                      {active ? (
                        <Button
                          variant="ghost"
                          size="icon-sm"
                          disabled={busy}
                          aria-label={t('scripts.stop', { name: script.name })}
                          onClick={() => void stop(script)}
                        >
                          <HugeiconsIcon
                            icon={busy ? Loading03Icon : Cancel01Icon}
                            className={busy ? 'animate-spin' : undefined}
                          />
                        </Button>
                      ) : null}
                      <Button
                        variant="ghost"
                        size="icon-sm"
                        disabled={locked || busy}
                        aria-label={t('scripts.edit')}
                        onClick={() => {
                          setMenuOpen(false);
                          setEditor({ mode: 'edit', script });
                        }}
                      >
                        <HugeiconsIcon icon={Edit02Icon} />
                      </Button>
                      <Button
                        variant="destructive-ghost"
                        size="icon-sm"
                        disabled={locked || busy}
                        aria-label={t('scripts.delete')}
                        onClick={() => {
                          setMenuOpen(false);
                          setDeleting(script);
                        }}
                      >
                        <HugeiconsIcon icon={Delete02Icon} />
                      </Button>
                    </div>
                  </div>
                );
              })
            )}
          </DropdownMenuGroup>
          <DropdownMenuSeparator />
          <DropdownMenuGroup>
            <DropdownMenuItem onSelect={() => setEditor({ mode: 'create' })}>
              <HugeiconsIcon icon={Add01Icon} />
              {t('scripts.add')}
            </DropdownMenuItem>
          </DropdownMenuGroup>
        </DropdownMenuContent>
      </DropdownMenu>
      <ScriptCommandDialogs
        project={project}
        editor={editor}
        onEditorChange={setEditor}
        deleting={deleting}
        onDeletingChange={setDeleting}
      />
    </>
  );
}
