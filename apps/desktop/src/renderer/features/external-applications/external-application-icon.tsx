import type { AvailableExternalApplication } from '@hearth/contracts';
import { cn } from '@hearth/ui/lib/utils';

/** Displays a native application icon while preserving alignment when no icon is available. */
export function ExternalApplicationIcon({
  application,
  className,
}: {
  application: AvailableExternalApplication;
  className?: string;
}) {
  const resolvedClassName = cn('size-4 shrink-0 rounded-[3px] object-contain', className);
  return application.iconDataUrl ? (
    <img
      src={application.iconDataUrl}
      alt=""
      aria-hidden="true"
      draggable={false}
      className={resolvedClassName}
    />
  ) : (
    <span className={resolvedClassName} aria-hidden="true" />
  );
}
