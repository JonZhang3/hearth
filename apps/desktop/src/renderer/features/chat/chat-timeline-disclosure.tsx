import type { ReactNode } from 'react';

/** Animates Timeline disclosure content without measuring an arbitrary content height. */
export function ChatTimelineDisclosure({ open, children, className = '' }: { open: boolean; children: ReactNode; className?: string }) {
  return <div className="t-acc" data-open={open}>
    <div className="t-acc-panel" aria-hidden={!open} inert={open ? undefined : true}>
      <div className="t-acc-panel-inner">
        <div className={className}>{children}</div>
      </div>
    </div>
  </div>;
}
