import { ArrowUpDoubleIcon, Loading03Icon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { Button } from '@hearth/ui/components/button';
import { cn } from '@hearth/ui/lib/utils';
import { useTranslation } from 'react-i18next';

function replayArrowHint(button: HTMLButtonElement) {
  // Replay only the directional hint, leaving the button's press feedback intact.
  for (const animation of button.getAnimations({ subtree: true })) {
    if (
      animation instanceof CSSAnimation &&
      animation.animationName === 'chat-load-earlier-arrow'
    ) {
      animation.currentTime = 0;
    }
  }
}

export function ChatLoadEarlierButton({
  loading,
  onClick,
}: {
  loading: boolean;
  onClick: () => void;
}) {
  const { t } = useTranslation();

  return (
    <Button
      type="button"
      variant="ghost"
      size="sm"
      className="gap-1.5 font-normal"
      disabled={loading}
      aria-busy={loading}
      onPointerEnter={(event) => replayArrowHint(event.currentTarget)}
      onFocus={(event) => replayArrowHint(event.currentTarget)}
      onClick={onClick}
    >
      <HugeiconsIcon
        icon={loading ? Loading03Icon : ArrowUpDoubleIcon}
        className={cn(
          'size-4',
          loading ? 'animate-spin motion-reduce:animate-none' : 'chat-load-earlier-arrows',
        )}
        data-icon="inline-start"
        aria-hidden="true"
      />
      {t('chat.loadEarlier')}
    </Button>
  );
}
