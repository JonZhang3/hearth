import { userErrorMessage } from '../../user-error-message';
import { Delete02Icon, ReloadIcon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AlertDialog,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@hearth/ui/components/alert-dialog';
import { Button } from '@hearth/ui/components/button';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { toast } from '@hearth/ui/components/sonner';
import { useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useAppStore } from '../../store/app-store';
import { applyTerminatedTerminalTabs } from './terminated-terminal-tabs';

export function ResourceManagementActions({ onSettled }: { onSettled(): void }) {
  const { t } = useTranslation();
  const [pending, setPending] = useState<'restart' | 'terminate'>();
  const [busy, setBusy] = useState(false);
  const running = useRef(false);
  const run = async () => {
    if (!pending || running.current) return;
    running.current = true;
    setBusy(true);
    try {
      if (pending === 'restart') {
        await window.hearth.resources.restart();
        toast.success(t('resources.actions.restarted'));
      } else {
        const result = await window.hearth.resources.terminateAll();
        useAppStore.setState((state) => applyTerminatedTerminalTabs(state, result.closedTabs));
        const count = result.sessions.filter((session) => session.state === 'exited').length;
        if (result.remainingTabs)
          toast.error(t('resources.actions.partial', { count, remaining: result.remainingTabs }));
        else toast.success(t('resources.actions.terminated', { count }));
      }
      setPending(undefined);
    } catch (error) {
      toast.error(t('resources.actions.failed'), {
        description: userErrorMessage(error),
      });
    } finally {
      running.current = false;
      setBusy(false);
      onSettled();
    }
  };
  return (
    <>
      <div className="flex shrink-0 items-center gap-0.5">
        {(['restart', 'terminate'] as const).map((action) => (
          <Tooltip key={action}>
            <TooltipTrigger asChild>
              <Button
                variant="ghost"
                size="icon-sm"
                disabled={busy}
                className={
                  action === 'terminate'
                    ? 'text-muted-foreground hover:text-destructive'
                    : 'text-muted-foreground'
                }
                aria-label={t(`resources.actions.${action}`)}
                onClick={() => setPending(action)}
              >
                <HugeiconsIcon
                  icon={action === 'restart' ? ReloadIcon : Delete02Icon}
                  aria-hidden="true"
                />
              </Button>
            </TooltipTrigger>
            <TooltipContent>{t(`resources.actions.${action}`)}</TooltipContent>
          </Tooltip>
        ))}
      </div>
      <AlertDialog
        open={Boolean(pending)}
        onOpenChange={(open) => {
          if (!open && !running.current) setPending(undefined);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{pending ? t(`resources.actions.${pending}`) : ''}</AlertDialogTitle>
            <AlertDialogDescription>
              {pending ? t(`resources.actions.${pending}Description`) : ''}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <Button variant="outline" disabled={busy} onClick={() => setPending(undefined)}>
              {t('resources.actions.cancel')}
            </Button>
            <Button variant="destructive" disabled={busy} onClick={() => void run()}>
              {t(busy ? 'resources.actions.working' : 'resources.actions.confirm')}
            </Button>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}
