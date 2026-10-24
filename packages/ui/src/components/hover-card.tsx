import { useHostEnvironment } from '@hearth/ui/lib/host-environment';
import {
  preventRestoredOverlayFocus,
  useTransientOverlay,
} from '@hearth/ui/hooks/use-transient-overlay';
import * as React from 'react';
import * as HoverCardPrimitive from '@radix-ui/react-hover-card';
import { cn } from '@hearth/ui/lib/utils';

function HoverCard({ ...props }: React.ComponentProps<typeof HoverCardPrimitive.Root>) {
  const state = useTransientOverlay(props);
  return <HoverCardPrimitive.Root data-slot="hover-card" {...props} {...state} />;
}

function HoverCardTrigger({ ...props }: React.ComponentProps<typeof HoverCardPrimitive.Trigger>) {
  return (
    <HoverCardPrimitive.Trigger
      data-slot="hover-card-trigger"
      {...props}
      onFocus={(event) => {
        props.onFocus?.(event);
        preventRestoredOverlayFocus(event);
      }}
    />
  );
}

function HoverCardContent({
  className,
  align = 'center',
  sideOffset = 4,
  ...props
}: React.ComponentProps<typeof HoverCardPrimitive.Content>) {
  return (
    <HoverCardPrimitive.Portal
      container={useHostEnvironment().overlayContainer}
      data-slot="hover-card-portal"
    >
      <HoverCardPrimitive.Content
        data-slot="hover-card-content"
        align={align}
        sideOffset={sideOffset}
        className={cn(
          'z-50 w-64 origin-(--radix-hover-card-content-transform-origin) rounded-card bg-popover p-2.5 text-[var(--ui-font-size)] text-popover-foreground shadow-overlay ring-1 ring-edge outline-hidden duration-100 data-[side=bottom]:slide-in-from-top-2 data-[side=left]:slide-in-from-right-2 data-[side=right]:slide-in-from-left-2 data-[side=top]:slide-in-from-bottom-2 data-open:animate-in data-open:fade-in-0 data-open:zoom-in-95 data-closed:animate-out data-closed:fade-out-0 data-closed:zoom-out-95',
          className,
        )}
        {...props}
      />
    </HoverCardPrimitive.Portal>
  );
}

export { HoverCard, HoverCardContent, HoverCardTrigger };
