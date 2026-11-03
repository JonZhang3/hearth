import { HeaderToolbarAction } from '../shell/header-toolbar';
import { navigateWorkspace } from '../detached-tabs/workspace-navigation';
import { userErrorMessage } from '../../user-error-message';
import {
  Add01Icon,
  ComputerTerminal01Icon,
  Delete02Icon,
  Edit02Icon,
  Loading03Icon,
  PlayIcon,
  StopIcon,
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
  MorphPopover,
  MorphPopoverContent,
  MorphPopoverTrigger,
} from '@hearth/ui/components/motion/popover-morph';
import { Separator } from '@hearth/ui/components/separator';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { toast } from '@hearth/ui/components/toast';
import { cn } from '@hearth/ui/lib/utils';
import { useCallback, useEffect, useMemo, useRef, useState, type KeyboardEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { useAppStore } from '../../store/app-store';
import { ScriptCommandDialogs, type ScriptEditorState } from './script-command-dialogs';

const EMPTY_SCRIPTS: ScriptDefinition[] = [];
const SCRIPT_ACTION_CLASS =
  'text-faint-foreground hover:bg-transparent hover:text-foreground active:not-aria-[haspopup]:bg-transparent';

export function ScriptsControl({
  project,
  workspaceId,
  groupId,
  buttonClassName,
  layout = 'toolbar',
}: {
  project: Project;
  workspaceId: WorkspaceId;
  groupId: WorkspaceTabGroupId;
  buttonClassName?: string;
  layout?: 'toolbar' | 'panel';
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
  const triggerRef = useRef<HTMLButtonElement>(null);
  const overflowAnchor = useRef<HTMLButtonElement | null>(null);
  const panelRef = useRef<HTMLDivElement>(null);
  const openingFocus = useRef<'panel' | 'first' | 'last'>('panel');
  const focusPrimary = useCallback((last = false) => {
    const buttons = panelRef.current?.querySelectorAll<HTMLButtonElement>(
      '[data-script-primary]:not(:disabled)',
    );
    (last ? buttons?.[buttons.length - 1] : buttons?.[0])?.focus();
  }, []);

  useEffect(() => {
    void loadScripts(project.id).catch(() => undefined);
  }, [loadScripts, project.id]);

  useEffect(() => {
    if (!menuOpen) return;
    const host = triggerRef.current?.ownerDocument.defaultView;
    if (!host) return;
    const frame = host.requestAnimationFrame(() => {
      if (openingFocus.current === 'panel') panelRef.current?.focus({ preventScroll: true });
      else focusPrimary(openingFocus.current === 'last');
      openingFocus.current = 'panel';
    });
    return () => host.cancelAnimationFrame(frame);
  }, [menuOpen, focusPrimary]);

  const restoreFocus = (): void =>
    (overflowAnchor.current ?? triggerRef.current)?.focus({ preventScroll: true });
  const closeMenu = (): void => {
    setMenuOpen(false);
    // The panel animates out; hand focus to its mounted launcher before opening a dialog.
    restoreFocus();
  };
  const navigateCommands = (event: KeyboardEvent<HTMLDivElement>): void => {
    if (event.altKey || event.ctrlKey || event.metaKey) return;
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return;
    const buttons = Array.from(
      event.currentTarget.querySelectorAll<HTMLButtonElement>(
        '[data-script-primary]:not(:disabled)',
      ),
    );
    if (!buttons.length) return;
    const focused = event.currentTarget.ownerDocument.activeElement;
    const current = buttons.findIndex(
      (button) => button === focused || button.closest('[data-script-row]')?.contains(focused),
    );
    const next =
      event.key === 'Home'
        ? 0
        : event.key === 'End'
          ? buttons.length - 1
          : current < 0
            ? event.key === 'ArrowDown'
              ? 0
              : buttons.length - 1
            : (current + (event.key === 'ArrowDown' ? 1 : -1) + buttons.length) % buttons.length;
    event.preventDefault();
    buttons[next]?.focus();
  };

  const run = async (script: ScriptDefinition): Promise<void> => {
    setBusyId(script.id);
    try {
      await runScript(script.id, groupId, workspaceId);
    } catch (reason) {
      toast.error(userErrorMessage(reason, 'userErrors.scripts'));
    } finally {
      setBusyId(undefined);
    }
  };

  const stop = async (script: ScriptDefinition): Promise<void> => {
    // Keep keyboard events in the panel while Stop is disabled and its run disappears.
    panelRef.current?.focus({ preventScroll: true });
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
      <HeaderToolbarAction
        id="scripts"
        order={1}
        label={t('scripts.title')}
        icon={PlayIcon}
        selected={menuOpen}
        onSelect={() => {
          openingFocus.current = 'first';
          setMenuOpen((value) => !value);
        }}
      >
        {({ anchor }) => {
          overflowAnchor.current = anchor;
          return (
            <MorphPopover open={menuOpen} onOpenChange={setMenuOpen} anchorElement={anchor}>
              <Tooltip>
                <MorphPopoverTrigger>
                  <TooltipTrigger asChild>
                    <Button
                      ref={triggerRef}
                      variant="ghost"
                      size={layout === 'panel' ? 'default' : 'icon-sm'}
                      className={cn(
                        layout === 'panel' &&
                          'h-9 w-full justify-start gap-2 rounded-lg px-2.5 font-normal',
                        buttonClassName,
                      )}
                      aria-label={t('scripts.title')}
                      onPointerDown={() => {
                        openingFocus.current = 'panel';
                      }}
                      onBlur={(event) => {
                        if (event.relatedTarget && !panelRef.current?.contains(event.relatedTarget))
                          setMenuOpen(false);
                      }}
                      onKeyDown={(event) => {
                        if (!menuOpen && (event.key === 'Enter' || event.key === ' '))
                          openingFocus.current = 'first';
                        if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return;
                        event.preventDefault();
                        if (menuOpen) {
                          focusPrimary(event.key === 'ArrowUp');
                          return;
                        }
                        openingFocus.current = event.key === 'ArrowUp' ? 'last' : 'first';
                        setMenuOpen(true);
                      }}
                    >
                      <HugeiconsIcon
                        icon={scripts.length === 0 && layout === 'panel' ? Add01Icon : PlayIcon}
                      />
                      {layout === 'panel' ? (
                        <>
                          <span className="flex-1 text-left">
                            {t(scripts.length ? 'scripts.title' : 'scripts.add')}
                          </span>
                          <span className="text-muted-foreground tabular-nums">
                            {runs.length
                              ? t('chatDetails.running', { count: runs.length })
                              : scripts.length || ''}
                          </span>
                        </>
                      ) : null}
                    </Button>
                  </TooltipTrigger>
                </MorphPopoverTrigger>
                {layout === 'toolbar' && !menuOpen && (
                  <TooltipContent side="bottom">{t('scripts.title')}</TooltipContent>
                )}
              </Tooltip>
              <MorphPopoverContent align="end" sideOffset={6} className="w-80 overflow-y-auto p-1">
                <div
                  ref={panelRef}
                  data-scripts-popover
                  tabIndex={-1}
                  className="group/scripts-popover outline-none"
                  onKeyDown={navigateCommands}
                  onBlur={(event) => {
                    if (
                      event.relatedTarget &&
                      event.relatedTarget !== triggerRef.current &&
                      !event.currentTarget.contains(event.relatedTarget)
                    )
                      setMenuOpen(false);
                  }}
                >
                  <p className="px-2.5 py-1 text-xs font-medium text-muted-foreground">
                    {t('scripts.title')}
                  </p>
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
                      // Pointer hover owns the fill without moving the keyboard's focus target.
                      return (
                        <div
                          key={script.id}
                          data-script-row={script.id}
                          className="flex items-center gap-1 rounded-lg pr-1 hover:bg-state-hover has-[:focus-visible]:bg-state-hover group-hover/scripts-popover:[&:not(:hover)]:bg-transparent"
                        >
                          <button
                            type="button"
                            data-script-primary
                            className="focus-ring-inset flex min-h-12 min-w-0 flex-1 items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-sm disabled:pointer-events-none disabled:opacity-50"
                            disabled={busy}
                            aria-busy={busy || undefined}
                            onClick={() => {
                              closeMenu();
                              void (active
                                ? layout === 'panel'
                                  ? navigateWorkspace(workspaceId, () => activateTab(active.tabId))
                                  : activateTab(active.tabId)
                                : run(script));
                            }}
                          >
                            <HugeiconsIcon
                              icon={
                                busy ? Loading03Icon : active ? ComputerTerminal01Icon : PlayIcon
                              }
                              className={cn(
                                'size-4 shrink-0 text-muted-foreground',
                                busy && 'animate-spin',
                              )}
                              aria-hidden="true"
                            />
                            <span className="min-w-0 flex-1">
                              <span className="block truncate font-medium">{script.name}</span>
                              <span
                                className={cn(
                                  'block truncate text-muted-foreground',
                                  active
                                    ? 'text-xs'
                                    : 'font-mono [font-family:var(--code-font-family)] text-[length:var(--code-font-size)] leading-snug',
                                )}
                              >
                                {active ? t(`scripts.state.${active.state}`) : script.command}
                              </span>
                            </span>
                          </button>
                          <div className="flex shrink-0 items-center gap-0.5">
                            {active ? (
                              <Button
                                variant="ghost"
                                size="icon-sm"
                                className={SCRIPT_ACTION_CLASS}
                                disabled={busy}
                                aria-busy={busy || undefined}
                                aria-label={t('scripts.stop', { name: script.name })}
                                onClick={() => void stop(script)}
                              >
                                <HugeiconsIcon
                                  icon={busy ? Loading03Icon : StopIcon}
                                  className={busy ? 'animate-spin' : undefined}
                                />
                              </Button>
                            ) : null}
                            <Button
                              variant="ghost"
                              size="icon-sm"
                              className={SCRIPT_ACTION_CLASS}
                              disabled={locked || busy}
                              aria-label={t('scripts.edit')}
                              onClick={() => {
                                closeMenu();
                                setEditor({ mode: 'edit', script });
                              }}
                            >
                              <HugeiconsIcon icon={Edit02Icon} />
                            </Button>
                            <Button
                              variant="ghost"
                              size="icon-sm"
                              className={cn(
                                SCRIPT_ACTION_CLASS,
                                'hover:text-destructive focus-visible:text-destructive',
                              )}
                              disabled={locked || busy}
                              aria-label={t('scripts.delete')}
                              onClick={() => {
                                closeMenu();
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
                  <Separator className="my-1 h-px bg-edge" />
                  <Button
                    variant="ghost"
                    data-script-primary
                    className="w-full justify-start gap-2 px-2.5 font-normal"
                    onClick={() => {
                      closeMenu();
                      setEditor({ mode: 'create' });
                    }}
                  >
                    <HugeiconsIcon icon={Add01Icon} data-icon="inline-start" />
                    {t('scripts.add')}
                  </Button>
                </div>
              </MorphPopoverContent>
            </MorphPopover>
          );
        }}
      </HeaderToolbarAction>
      <ScriptCommandDialogs
        project={project}
        workspaceId={workspaceId}
        editor={editor}
        onEditorChange={setEditor}
        deleting={deleting}
        onDeletingChange={setDeleting}
        onCloseAutoFocus={(event) => {
          event.preventDefault();
          restoreFocus();
        }}
      />
    </>
  );
}
