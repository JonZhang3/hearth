import { userErrorMessage } from '../user-error-message';
import { Copy01Icon, Tick02Icon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { Button } from '@hearth/ui/components/button';
import { toast } from '@hearth/ui/components/sonner';
import { cn } from '@hearth/ui/lib/utils';
import { useEffect, useRef, useState, type ComponentProps } from 'react';

type Props = Omit<ComponentProps<typeof Button>, 'children'> & {
  onCopy: () => Promise<unknown>;
  iconClassName?: string;
  onCopyError?: (error: unknown) => void;
};

/** Shows clipboard success on the control that initiated the write. */
export function CopyFeedbackButton({
  onCopy,
  iconClassName = 'size-3.5',
  onCopyError,
  onClick,
  ...props
}: Props) {
  const [copied, setCopied] = useState(false);
  const timer = useRef<number | undefined>(undefined);
  const requestId = useRef(0);

  useEffect(
    () => () => {
      requestId.current += 1;
      window.clearTimeout(timer.current);
    },
    [],
  );

  return (
    <Button
      {...props}
      onClick={(event) => {
        onClick?.(event);
        if (event.defaultPrevented) return;
        const currentRequest = ++requestId.current;
        window.clearTimeout(timer.current);
        setCopied(false);
        void onCopy()
          .then(() => {
            if (currentRequest !== requestId.current) return;
            setCopied(true);
            timer.current = window.setTimeout(() => setCopied(false), 1600);
          })
          .catch((error: unknown) => {
            if (currentRequest !== requestId.current) return;
            setCopied(false);
            if (onCopyError) onCopyError(error);
            else toast.error(userErrorMessage(error, 'userErrors.copy'));
          });
      }}
    >
      <HugeiconsIcon
        icon={copied ? Tick02Icon : Copy01Icon}
        className={cn(iconClassName, copied && 'text-emerald-600 dark:text-emerald-400')}
        aria-hidden="true"
      />
    </Button>
  );
}
