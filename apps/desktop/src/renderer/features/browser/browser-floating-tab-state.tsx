import type { BrowserTab } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { PictureInPictureIcon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { useTranslation } from 'react-i18next';
import { useBrowserWorkspaceState } from './browser-workspace-state';

function useTabFloating(tab: BrowserTab) {
  return useBrowserWorkspaceState(
    (state) => state.floatingByWorkspace[tab.workspaceId]?.tabId === tab.id,
  );
}

/** Marks the original Tab without replacing its page identity. */
export function BrowserFloatingTabIndicator({ tab }: { tab: BrowserTab }) {
  const floating = useTabFloating(tab);
  const { t } = useTranslation();
  if (!floating) return null;
  return (
    <span
      data-browser-floating-tab-indicator
      className="absolute -right-1 -bottom-1 rounded-sm bg-raised text-muted-foreground"
      role="img"
      aria-label={t('browser.pageIsFloating')}
    >
      <HugeiconsIcon icon={PictureInPictureIcon} className="size-2.5" />
    </span>
  );
}

/** Keeps a return action in the original pane while the guest paints in the floating surface. */
export function BrowserFloatingTabPlaceholder({ tab }: { tab: BrowserTab }) {
  const floating = useTabFloating(tab);
  const { t } = useTranslation();
  if (!floating) return null;
  return (
    <div
      data-browser-floating-tab-placeholder
      className="flex size-full min-h-0 min-w-0 flex-1 flex-col items-center justify-center gap-3 p-6 text-muted-foreground"
    >
      <HugeiconsIcon icon={PictureInPictureIcon} className="size-6" aria-hidden="true" />
      <p>{t('browser.pageIsFloating')}</p>
      <Button
        variant="outline"
        size="sm"
        onClick={() => useBrowserWorkspaceState.getState().closeFloating(tab.workspaceId)}
      >
        {t('browser.returnHere')}
      </Button>
    </div>
  );
}
