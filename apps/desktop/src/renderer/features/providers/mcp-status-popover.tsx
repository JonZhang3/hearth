import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { ChatMcpServerStatus, ThreadId } from '@hearth/contracts';
import { Dialog, DialogContent, DialogTitle } from '@hearth/ui/components/dialog';
import { cn } from '@hearth/ui/lib/utils';

/** Small status list for `/mcp`; fetched on open rather than kept live, since it is opened rarely and briefly. */
export function McpStatusPopover({
  threadId,
  open,
  onOpenChange,
}: {
  threadId: ThreadId;
  open: boolean;
  onOpenChange(open: boolean): void;
}) {
  const { t } = useTranslation();
  const [servers, setServers] = useState<ChatMcpServerStatus[]>();
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    if (!open) return;
    let active = true;
    setServers(undefined);
    setFailed(false);
    void window.hearth.chat
      .action(threadId, { action: 'mcp.status' })
      .then((result) => {
        if (active && result.action === 'mcp.status') setServers(result.servers);
      })
      .catch(() => {
        if (active) setFailed(true);
      });
    return () => {
      active = false;
    };
  }, [open, threadId]);

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        closeLabel={t('chatComposer.close')}
        aria-describedby={undefined}
        className="max-w-sm"
      >
        <DialogTitle>{t('chatComposer.mcp')}</DialogTitle>
        <div className="space-y-1.5 text-[length:var(--ui-font-size)]">
          {servers === undefined && !failed ? (
            <p className="text-muted-foreground">{t('chatComposer.searching')}</p>
          ) : failed ? (
            <p className="text-muted-foreground">{t('chatComposer.searchFailed')}</p>
          ) : (servers ?? []).length === 0 ? (
            <p className="text-muted-foreground">{t('chatComposer.mcpEmpty')}</p>
          ) : (
            (servers ?? []).map((server) => (
              <div
                key={server.name}
                className="flex items-center justify-between gap-3 rounded-md border border-border/60 px-2.5 py-1.5"
              >
                <span className="min-w-0 truncate">{server.name}</span>
                <span
                  className={cn(
                    'shrink-0',
                    server.status === 'connected'
                      ? 'text-emerald-600 dark:text-emerald-400'
                      : server.status === 'error'
                        ? 'text-destructive'
                        : 'text-muted-foreground',
                  )}
                >
                  {t(`chatComposer.mcpStatus.${server.status}`, { defaultValue: server.status })}
                </span>
              </div>
            ))
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
