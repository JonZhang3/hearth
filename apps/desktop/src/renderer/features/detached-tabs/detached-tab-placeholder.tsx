import type { ReactNode } from 'react';
import type { WorkspaceId } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { toast } from '@hearth/ui/components/sonner';
import { useTranslation } from 'react-i18next';
import { HugeiconsIcon } from '@hugeicons/react';
import { ArrowUpRight01Icon } from '@hugeicons/core-free-icons';
import { presentationMoved, useDetachedTabs } from './detached-tab-state';

type Props = { workspaceId: WorkspaceId; tabId: string; children?: ReactNode };
export function DetachedTabPlaceholder({ workspaceId, tabId, children }: Props) {
  const moved = useDetachedTabs((state) => presentationMoved(state.states, workspaceId, tabId));
  const { t } = useTranslation();
  if (!moved) return children;
  const target = { workspaceId, tabId };
  const run = (operation: Promise<unknown>) =>
    void operation.catch((error) => toast.error(String(error)));
  return (
    <div className="pointer-events-auto absolute inset-0 flex flex-col items-center justify-center gap-3 text-muted-foreground">
      <HugeiconsIcon icon={ArrowUpRight01Icon} size={24} />
      <p>{t('detached.floating')}</p>
      <div className="flex gap-2">
        <Button
          variant="ghost"
          size="sm"
          onClick={() => run(window.hearth.detachedTabs.focus(target))}
        >
          {t('detached.focus')}
        </Button>
        <Button
          variant="secondary"
          size="sm"
          onClick={() => run(window.hearth.detachedTabs.restore(target, true))}
        >
          {t('detached.returnToTab')}
        </Button>
      </div>
    </div>
  );
}
export function DetachedTabIcon({ workspaceId, tabId, children }: Props) {
  const moved = useDetachedTabs((state) => presentationMoved(state.states, workspaceId, tabId));
  return (
    <span className="relative inline-flex">
      {children}
      {moved ? (
        <HugeiconsIcon
          className="bg-canvas absolute -right-1 -bottom-1 rounded-full"
          icon={ArrowUpRight01Icon}
          size={10}
        />
      ) : null}
    </span>
  );
}
