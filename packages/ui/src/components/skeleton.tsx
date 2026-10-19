import { cn } from '@hearth/ui/lib/utils';

function Skeleton({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="skeleton"
      className={cn('animate-pulse rounded-lg bg-state-selected', className)}
      {...props}
    />
  );
}

export { Skeleton };
