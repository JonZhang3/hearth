import { SourceControlTooltip } from './source-control-tooltip';
import { GitBranchIcon, Search01Icon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import type { GitHistoryReference } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import {
  ContextMenu,
  ContextMenuCheckboxItem,
  ContextMenuContent,
  ContextMenuGroup,
  ContextMenuItem,
  ContextMenuLabel,
  ContextMenuRadioGroup,
  ContextMenuRadioItem,
  ContextMenuSeparator,
  ContextMenuTrigger,
} from '@hearth/ui/components/context-menu';
import { InputGroup, InputGroupAddon, InputGroupInput } from '@hearth/ui/components/input-group';
import {
  type KeyboardEvent,
  type MouseEvent as ReactMouseEvent,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { useTranslation } from 'react-i18next';

export type HistoryRefFilter = { mode: 'auto' | 'all' } | { mode: 'custom'; refs: string[] };

interface SourceControlHistoryScopeProps {
  disabled: boolean;
  filter: HistoryRefFilter;
  refs: readonly GitHistoryReference[];
  onChange: (filter: HistoryRefFilter) => void;
}

const HISTORY_REF_RESULT_LIMIT = 200;

/** Builds bounded ref rows only when the context menu mounts its content. */
function HistoryScopeRefRows({
  refs,
  query,
  selectedRefs,
  onToggle,
}: {
  refs: readonly GitHistoryReference[];
  query: string;
  selectedRefs: ReadonlySet<string>;
  onToggle: (fullName: string) => void;
}) {
  const { t } = useTranslation();
  const visibleRefs = useMemo(() => {
    const normalized = query.trim().toLocaleLowerCase();
    return refs
      .filter(
        (ref) =>
          !normalized || `${ref.name} ${ref.fullName}`.toLocaleLowerCase().includes(normalized),
      )
      .slice(0, HISTORY_REF_RESULT_LIMIT);
  }, [query, refs]);
  const groupedRefs = useMemo(
    () => ({
      local: visibleRefs.filter((ref) => ref.kind === 'local'),
      remote: visibleRefs.filter((ref) => ref.kind === 'remote'),
      tag: visibleRefs.filter((ref) => ref.kind === 'tag'),
    }),
    [visibleRefs],
  );

  return (
    <>
      {visibleRefs.length === 0 ? (
        <ContextMenuItem disabled>{t('sourceControl.historyNoRefs')}</ContextMenuItem>
      ) : null}
      {(['local', 'remote', 'tag'] as const).map((kind) =>
        groupedRefs[kind].length ? (
          <ContextMenuGroup key={kind}>
            <ContextMenuLabel>{t(`sourceControl.historyRefGroup.${kind}`)}</ContextMenuLabel>
            {groupedRefs[kind].map((ref) => (
              <ContextMenuCheckboxItem
                key={ref.fullName}
                checked={selectedRefs.has(ref.fullName)}
                onCheckedChange={() => onToggle(ref.fullName)}
                onSelect={(event) => event.preventDefault()}
              >
                <span className="min-w-0 flex-1 truncate">{ref.name}</span>
              </ContextMenuCheckboxItem>
            ))}
          </ContextMenuGroup>
        ) : null,
      )}
    </>
  );
}

/** Renders a bounded searchable history range picker without mounting every repository ref. */
export function SourceControlHistoryScope({
  disabled,
  filter,
  refs,
  onChange,
}: SourceControlHistoryScopeProps) {
  const { t } = useTranslation();
  const [menuOpen, setMenuOpen] = useState(false);
  const [query, setQuery] = useState('');
  const contentRef = useRef<HTMLDivElement>(null);
  const searchInputRef = useRef<HTMLInputElement>(null);
  const selectedRefs = useMemo(
    () => new Set(filter.mode === 'custom' ? filter.refs : []),
    [filter],
  );
  useEffect(() => {
    if (!menuOpen) return;
    const frame = requestAnimationFrame(() => searchInputRef.current?.focus());
    return () => cancelAnimationFrame(frame);
  }, [menuOpen]);

  /** Switches one ref while preserving an explicit non-empty custom selection. */
  const toggleRef = (fullName: string): void => {
    const next = new Set(selectedRefs);
    if (next.has(fullName)) next.delete(fullName);
    else next.add(fullName);
    onChange(next.size ? { mode: 'custom', refs: [...next] } : { mode: 'auto' });
  };

  /** Opens the history range Context Menu at the lower edge of its icon button. */
  const toggleMenu = useCallback(
    (event: ReactMouseEvent<HTMLButtonElement>): void => {
      if (menuOpen) {
        setMenuOpen(false);
        return;
      }
      const rect = event.currentTarget.getBoundingClientRect();
      event.currentTarget.dispatchEvent(
        new MouseEvent('contextmenu', {
          bubbles: true,
          cancelable: true,
          clientX: rect.right - 4,
          clientY: rect.bottom + 4,
        }),
      );
    },
    [menuOpen],
  );

  /** Keeps search editing separate from menu typeahead and moves into results on Arrow Down. */
  const handleSearchKeyDown = (event: KeyboardEvent<HTMLInputElement>): void => {
    if (event.key === 'Escape') {
      if (!query) return;
      event.preventDefault();
      event.stopPropagation();
      setQuery('');
      return;
    }
    if (event.key === 'ArrowDown') {
      event.preventDefault();
      event.stopPropagation();
      contentRef.current
        ?.querySelector<HTMLElement>(
          '[data-slot="context-menu-radio-item"]:not([data-disabled]), [data-slot="context-menu-checkbox-item"]:not([data-disabled])',
        )
        ?.focus();
      return;
    }
    event.stopPropagation();
  };

  const trigger = (
    <Button
      type="button"
      variant="ghost"
      size="icon-xs"
      disabled={disabled}
      aria-label={t('sourceControl.historyRange')}
      aria-haspopup={disabled ? undefined : 'menu'}
      aria-expanded={disabled ? undefined : menuOpen}
      onClick={disabled ? undefined : toggleMenu}
    >
      <HugeiconsIcon icon={GitBranchIcon} aria-hidden="true" />
    </Button>
  );

  if (disabled)
    return (
      <SourceControlTooltip content={t('sourceControl.historyRangeControlled')} disabled>
        {trigger}
      </SourceControlTooltip>
    );

  return (
    <ContextMenu
      open={menuOpen}
      onOpenChange={(open) => {
        setMenuOpen(open);
        if (!open) setQuery('');
      }}
    >
      <SourceControlTooltip
        content={t('sourceControl.historyRange')}
        open={menuOpen ? false : undefined}
      >
        <ContextMenuTrigger asChild>{trigger}</ContextMenuTrigger>
      </SourceControlTooltip>
      <ContextMenuContent
        ref={contentRef}
        className="w-[min(22rem,var(--radix-context-menu-content-available-width))] [&_[data-slot=context-menu-motion-surface]]:max-h-80"
      >
        <div role="none" className="sticky -top-1.5 z-20 -mx-1.5 -mt-1.5 bg-popover px-1.5 pt-1.5">
          <InputGroup>
            <InputGroupAddon>
              <HugeiconsIcon icon={Search01Icon} aria-hidden="true" />
            </InputGroupAddon>
            <InputGroupInput
              ref={searchInputRef}
              value={query}
              aria-label={t('sourceControl.historyRefSearch')}
              placeholder={t('sourceControl.historyRefSearch')}
              onChange={(event) => setQuery(event.target.value)}
              onKeyDown={handleSearchKeyDown}
            />
          </InputGroup>
          <ContextMenuSeparator className="mb-1.5" />
        </div>
        <ContextMenuRadioGroup
          value={filter.mode === 'auto' || filter.mode === 'all' ? filter.mode : ''}
          onValueChange={(mode) => onChange({ mode: mode as 'auto' | 'all' })}
        >
          <ContextMenuRadioItem value="auto">
            {t('sourceControl.historyRangeAuto')}
          </ContextMenuRadioItem>
          <ContextMenuRadioItem value="all">
            {t('sourceControl.historyRangeAll')}
          </ContextMenuRadioItem>
        </ContextMenuRadioGroup>
        <ContextMenuSeparator />
        <HistoryScopeRefRows
          refs={refs}
          query={query}
          selectedRefs={selectedRefs}
          onToggle={toggleRef}
        />
      </ContextMenuContent>
    </ContextMenu>
  );
}
