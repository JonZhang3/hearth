import { ArrowDown01Icon, Tick02Icon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import type { GitBranch } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { Spinner } from '@hearth/ui/components/spinner';
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from '@hearth/ui/components/command';
import {
  MorphPopover,
  MorphPopoverContent,
  MorphPopoverTrigger,
} from '@hearth/ui/components/motion/popover-morph';
import { cn } from '@hearth/ui/lib/utils';
import {
  memo,
  useDeferredValue,
  useEffect,
  useMemo,
  useRef,
  useState,
  type RefObject,
} from 'react';
import { useTranslation } from 'react-i18next';

const TARGET_RESULT_LIMIT = 200;

interface SourceControlTargetPickerProps {
  branches: readonly GitBranch[];
  currentBranch: string | null;
  value: string | null;
  loading?: boolean;
  onOpen?: () => void;
  onOpenChange?: (open: boolean) => void;
  onValueChange: (value: string) => void;
}

/** Returns a bounded, deduplicated target list while retaining the current selection. */
export function filterComparisonTargets(
  branches: readonly GitBranch[],
  currentBranch: string | null,
  selectedTarget: string | null,
  query: string,
  limit = TARGET_RESULT_LIMIT,
): GitBranch[] {
  const normalized = query.trim().toLocaleLowerCase();
  const unique = new Map<string, GitBranch>();
  for (const branch of branches) {
    if (
      branch.kind === 'remote' &&
      (branch.name === currentBranch || branch.fullName.endsWith('/HEAD'))
    )
      continue;
    if (normalized && !`${branch.name} ${branch.fullName}`.toLocaleLowerCase().includes(normalized))
      continue;
    if (!unique.has(branch.name)) unique.set(branch.name, branch);
  }
  const targets = [...unique.values()];
  if (targets.length <= limit) return targets;
  const selected = selectedTarget ? unique.get(selectedTarget) : undefined;
  if (!selected) return targets.slice(0, limit);
  return [
    selected,
    ...targets.filter((branch) => branch !== selected).slice(0, Math.max(0, limit - 1)),
  ];
}

/** Filters and constructs menu rows only while the popover's presence actually mounts them. */
function ComparisonTargetMenu({
  branches,
  currentBranch,
  value,
  loading,
  query,
  onQueryChange,
  searchInputRef,
  onValueChange,
}: SourceControlTargetPickerProps & {
  query: string;
  onQueryChange: (value: string) => void;
  searchInputRef: RefObject<HTMLInputElement | null>;
}) {
  const { t } = useTranslation();
  const deferredQuery = useDeferredValue(query);
  const visibleTargets = useMemo(
    () => filterComparisonTargets(branches, currentBranch, value, deferredQuery),
    [branches, currentBranch, deferredQuery, value],
  );
  const groupedTargets = useMemo(
    () => ({
      local: visibleTargets.filter((branch) => branch.kind === 'local'),
      remote: visibleTargets.filter((branch) => branch.kind === 'remote'),
    }),
    [visibleTargets],
  );

  return (
    <Command shouldFilter={false} loop>
      <CommandInput
        ref={searchInputRef}
        value={query}
        aria-label={t('sourceControl.historyRefSearch')}
        placeholder={t('sourceControl.historyRefSearch')}
        onValueChange={onQueryChange}
      />
      <CommandList className="max-h-80">
        {loading && branches.length === 0 ? (
          <div className="grid h-20 place-items-center">
            <Spinner />
          </div>
        ) : null}
        {!loading ? <CommandEmpty>{t('sourceControl.historyNoRefs')}</CommandEmpty> : null}
        {(['local', 'remote'] as const).map((kind) =>
          groupedTargets[kind].length ? (
            <CommandGroup
              key={kind}
              heading={t(
                kind === 'local' ? 'sourceControl.localBranches' : 'sourceControl.remoteBranches',
              )}
            >
              {groupedTargets[kind].map((branch) => (
                <CommandItem
                  key={branch.fullName}
                  value={branch.fullName}
                  onSelect={() => onValueChange(branch.name)}
                >
                  <span className="min-w-0 flex-1 truncate">{branch.name}</span>
                  <HugeiconsIcon
                    icon={Tick02Icon}
                    className={cn('size-3.5 shrink-0', branch.name !== value && 'opacity-0')}
                    aria-hidden="true"
                  />
                </CommandItem>
              ))}
            </CommandGroup>
          ) : null,
        )}
      </CommandList>
    </Command>
  );
}

/** Renders a searchable comparison target menu without mounting every repository branch. */
export const SourceControlTargetPicker = memo(function SourceControlTargetPicker({
  branches,
  currentBranch,
  value,
  loading,
  onOpen,
  onOpenChange,
  onValueChange,
}: SourceControlTargetPickerProps) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const searchInputRef = useRef<HTMLInputElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!open) return;
    const frame = window.requestAnimationFrame(() => searchInputRef.current?.focus());
    return () => window.cancelAnimationFrame(frame);
  }, [open]);

  const changeOpen = (nextOpen: boolean): void => {
    setOpen(nextOpen);
    onOpenChange?.(nextOpen);
    if (nextOpen) onOpen?.();
    else setQuery('');
  };

  /** Applies the selected comparison target and resets transient picker state. */
  const chooseTarget = (nextValue: string): void => {
    onValueChange(nextValue);
    changeOpen(false);
    triggerRef.current?.focus({ preventScroll: true });
  };

  return (
    <MorphPopover className="min-w-0 max-w-full" open={open} onOpenChange={changeOpen}>
      <MorphPopoverTrigger>
        <Button
          ref={triggerRef}
          type="button"
          variant="ghost"
          size="sm"
          className="h-7 min-w-0 max-w-full justify-start gap-1.5 border-0 bg-transparent px-1.5 font-normal shadow-none"
          aria-label={
            value ? `${t('sourceControl.selectTarget')}: ${value}` : t('sourceControl.selectTarget')
          }
          title={value ?? t('sourceControl.selectTarget')}
        >
          <span className="min-w-0 flex-1 truncate">
            {value ?? t('sourceControl.selectTarget')}
          </span>
          <HugeiconsIcon
            icon={ArrowDown01Icon}
            className="size-3.5 shrink-0 text-muted-foreground"
            aria-hidden="true"
          />
        </Button>
      </MorphPopoverTrigger>
      <MorphPopoverContent
        side="bottom"
        align="end"
        sideOffset={4}
        collisionPadding={8}
        radius={12}
        className="w-[min(24rem,calc(100vw-1rem))] bg-popover text-popover-foreground"
      >
        <ComparisonTargetMenu
          branches={branches}
          currentBranch={currentBranch}
          value={value}
          loading={loading}
          query={query}
          onQueryChange={setQuery}
          searchInputRef={searchInputRef}
          onValueChange={chooseTarget}
        />
      </MorphPopoverContent>
    </MorphPopover>
  );
});
