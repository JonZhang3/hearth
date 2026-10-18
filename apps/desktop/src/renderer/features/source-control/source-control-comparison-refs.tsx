import { ArrowRight01Icon, GitCompareIcon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import type { GitBranch } from '@hearth/contracts';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { useEffect, useState, type ReactNode } from 'react';
import { SourceControlTargetPicker } from './source-control-target-picker';
import './source-control-comparison-refs.css';

/** Keeps comparison controls discoverable through hover, keyboard focus, and an open menu. */
export function SourceControlComparisonRefs({
  metrics,
  branchLabel,
  branches,
  currentBranch,
  value,
  loading,
  onOpen,
  onValueChange,
}: {
  metrics?: ReactNode;
  branchLabel: string;
  branches: readonly GitBranch[];
  currentBranch: string | null;
  value: string | null;
  loading?: boolean;
  onOpen?: () => void;
  onValueChange(value: string): void;
}) {
  const [hovered, setHovered] = useState(false);
  const [focused, setFocused] = useState(false);
  const [menuOpen, setMenuOpen] = useState(false);
  const [withoutHover, setWithoutHover] = useState(false);
  useEffect(() => {
    const query = window.matchMedia('(hover: none)');
    const update = () => setWithoutHover(query.matches);
    update();
    query.addEventListener('change', update);
    return () => query.removeEventListener('change', update);
  }, []);
  const revealed = hovered || focused || menuOpen || withoutHover;
  return (
    <div
      className="source-control-comparison-refs grid min-w-0 flex-1 items-center gap-2"
      data-revealed={revealed}
      data-has-metrics={Boolean(metrics)}
      // Portal events bubble through React ancestry even when their DOM is outside this region.
      onPointerOver={(event) => {
        const target = event.target as Node;
        const region = event.currentTarget;
        const metricsRegion = region.querySelector('.source-control-comparison-metrics');
        // The row keeps its hit area while branch labels shrink and the target expands.
        setHovered(region.contains(target) && !metricsRegion?.contains(target));
      }}
      onPointerOut={(event) => {
        if (
          !(event.relatedTarget instanceof Node) ||
          !event.currentTarget.contains(event.relatedTarget)
        )
          setHovered(false);
      }}
      onFocusCapture={(event) => {
        if (
          event.currentTarget
            .querySelector('.source-control-comparison-main')
            ?.contains(event.target)
        )
          setFocused(true);
      }}
      onBlurCapture={(event) => {
        if (
          !event.currentTarget
            .querySelector('.source-control-comparison-main')
            ?.contains(event.relatedTarget)
        )
          setFocused(false);
      }}
    >
      <div className="source-control-comparison-main flex min-w-0 items-center gap-2">
        <HugeiconsIcon
          icon={GitCompareIcon}
          strokeWidth={1.8}
          className="pointer-events-auto size-4 shrink-0 text-muted-foreground"
          aria-hidden="true"
        />
        <div className="flex min-w-0 flex-1 items-center">
          <Tooltip>
            <TooltipTrigger asChild>
              <span
                tabIndex={0}
                className="source-control-current-branch shrink-0 truncate rounded-sm outline-none focus-visible:ring-(length:--focus-ring-width) focus-visible:ring-ring/70"
              >
                {branchLabel}
              </span>
            </TooltipTrigger>
            <TooltipContent side="bottom" sideOffset={6}>
              {branchLabel}
            </TooltipContent>
          </Tooltip>
          <div
            className="source-control-comparison-reveal t-resize"
            aria-hidden={!revealed}
            inert={!revealed}
          >
            <div className="source-control-comparison-content flex min-w-0 items-center gap-2 pl-2">
              <HugeiconsIcon
                icon={ArrowRight01Icon}
                strokeWidth={1.8}
                className="size-3.5 shrink-0 text-muted-foreground"
                aria-hidden="true"
              />
              <SourceControlTargetPicker
                branches={branches}
                currentBranch={currentBranch}
                value={value}
                loading={loading}
                onOpen={onOpen}
                onOpenChange={setMenuOpen}
                onValueChange={onValueChange}
              />
            </div>
          </div>
        </div>
      </div>
      {metrics ? <div className="source-control-comparison-metrics">{metrics}</div> : null}
    </div>
  );
}
