import {
  useDeferredValue,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ComponentProps,
  type KeyboardEvent,
  type MutableRefObject,
} from 'react';
import {
  ArrowDown01Icon,
  Search01Icon,
  StarIcon,
  Tick02Icon,
  ZapIcon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { useVirtualizer } from '@tanstack/react-virtual';
import { AnimatePresence, motion } from 'motion/react';
import type { ModelSelection, ProviderModel, ProviderSettingsEntry } from '@hearth/contracts';
import { normalizeModelSelection } from '@hearth/core';
import { Button } from '@hearth/ui/components/button';
import { InputGroup, InputGroupAddon, InputGroupInput } from '@hearth/ui/components/input-group';
import {
  MorphPopover,
  MorphPopoverContent,
  MorphPopoverTrigger,
} from '@hearth/ui/components/motion/popover-morph';
import { SPRING_SWAP } from '@hearth/ui/lib/ease';
import { cn } from '@hearth/ui/lib/utils';
import { useTranslation } from 'react-i18next';

import { ProviderIcon } from './provider-icons';
import { visibleModelDescription } from './provider-model-description';
import {
  availableProviderModels,
  PROVIDER_MODEL_PREFERENCES_CHANGED,
  rankProviderModelMatches,
  readProviderModelPreferences,
  writeProviderModelPreferences,
} from './provider-model-preferences';

export interface PickerModel {
  entry: ProviderSettingsEntry;
  model: ProviderModel;
  favorite: boolean;
  hidden: boolean;
}

export interface ProviderModelMenuContentProps {
  activeGroup: string;
  ariaLabel: string;
  availableEntries: readonly ProviderSettingsEntry[];
  models: readonly PickerModel[];
  query: string;
  selectedValue: ModelSelection | null;
  onChoose(item: PickerModel): void;
  onGroupChange(group: string): void;
  onQueryChange(query: string): void;
  onToggleFavorite(item: PickerModel): void;
}

export interface ProviderModelPickerProps {
  entries: readonly ProviderSettingsEntry[];
  value: ModelSelection | null;
  ariaLabel: string;
  disabled?: boolean;
  presentation?: 'settings' | 'composer';
  compact?: boolean;
  collisionBoundaryRef?: MutableRefObject<HTMLElement | null>;
  onChange(value: ModelSelection): void;
}

export interface ProviderModelCatalog {
  availableEntries: readonly ProviderSettingsEntry[];
  models: readonly PickerModel[];
  selected: PickerModel | undefined;
  group: string;
  setGroup(group: string): void;
  /** Re-anchors the active rail group on the current selection — call this when a popover reopens. */
  resetGroupToSelection(): void;
  query: string;
  setQuery(query: string): void;
  toggleFavorite(item: PickerModel): void;
}

/** Resolves the shared favorites/filter/search state behind every surface that lists Runtime models. */
export function useProviderModelCatalog(
  entries: readonly ProviderSettingsEntry[],
  value: ModelSelection | null,
): ProviderModelCatalog {
  const [query, setQuery] = useState('');
  const [group, setGroup] = useState<string>(value?.instanceId ?? 'favorites');
  const [preferenceRevision, setPreferenceRevision] = useState(0);

  useEffect(() => {
    const refresh = () => setPreferenceRevision((revision) => revision + 1);
    window.addEventListener(PROVIDER_MODEL_PREFERENCES_CHANGED, refresh);
    return () => window.removeEventListener(PROVIDER_MODEL_PREFERENCES_CHANGED, refresh);
  }, []);

  const availableEntries = useMemo(
    () => entries.filter((entry) => entry.config.enabled && entry.snapshot),
    [entries],
  );
  const models = useMemo(() => {
    const result: PickerModel[] = [];
    for (const entry of availableEntries) {
      const preferences = readProviderModelPreferences(entry.config.instanceId);
      const favorites = new Set(preferences.favoriteIds);
      const hidden = new Set(preferences.hiddenIds);
      for (const model of availableProviderModels(entry.snapshot?.models ?? [], preferences)) {
        result.push({
          entry,
          model,
          favorite: favorites.has(model.id),
          hidden: hidden.has(model.id),
        });
      }
    }
    return result;
  }, [availableEntries, preferenceRevision]);
  const selected = models.find(
    (item) => item.entry.config.instanceId === value?.instanceId && item.model.id === value.model,
  );

  /** Updates a favorite without affecting the shared presentation order. */
  const toggleFavorite = (item: PickerModel) => {
    const preferences = readProviderModelPreferences(item.entry.config.instanceId);
    writeProviderModelPreferences(item.entry.config.instanceId, {
      favoriteIds: item.favorite
        ? preferences.favoriteIds.filter((modelId) => modelId !== item.model.id)
        : [...preferences.favoriteIds, item.model.id],
    });
  };

  return {
    availableEntries,
    models,
    selected,
    group,
    setGroup,
    resetGroupToSelection: () => setGroup(value?.instanceId ?? 'favorites'),
    query,
    setQuery,
    toggleFavorite,
  };
}

export interface ProviderModelTriggerButtonProps extends Omit<
  ComponentProps<typeof Button>,
  'variant' | 'className' | 'disabled' | 'title' | 'children'
> {
  selected: PickerModel | undefined;
  ariaLabel: string;
  emptyLabel?: string;
  disabled?: boolean;
  presentation?: 'settings' | 'composer';
  compact?: boolean;
  /** Current reasoning-effort label, shown after the model name (e.g. "Sonnet Medium"), Codex-Desktop style. */
  effortLabel?: string;
  /** Shows a lightning-bolt indicator after the effort label when the fast-mode service tier is active. */
  fastModeOn?: boolean;
}

/**
 * Renders the shared trigger skin for both the standalone and merged model pickers.
 * Forwards unlisted props (`ref`, `onClick`, `id`, `aria-*`) via `...rest` — MorphPopoverTrigger
 * clones its child with exactly those to wire up the toggle, so dropping any of them silently
 * disables the popover.
 */
export function ProviderModelTriggerButton({
  selected,
  ariaLabel,
  emptyLabel,
  disabled,
  presentation = 'settings',
  compact = false,
  effortLabel,
  fastModeOn = false,
  ...rest
}: ProviderModelTriggerButtonProps) {
  const { t } = useTranslation();
  return (
    <Button
      {...rest}
      data-provider-model-trigger
      variant={presentation === 'composer' ? 'ghost' : 'outline'}
      className={cn(
        'justify-between',
        presentation === 'composer'
          ? cn(
              'h-8 min-w-0 gap-1.5 rounded-xl border-0 bg-transparent px-2 text-[length:var(--ui-font-size)] font-normal text-foreground shadow-none hover:bg-state-hover hover:text-foreground disabled:text-muted-foreground',
              compact ? 'w-8 justify-center px-0' : 'w-auto max-w-64',
            )
          : 'w-full sm:w-60',
      )}
      disabled={disabled}
      aria-label={ariaLabel}
      title={compact && selected ? selected.model.name : undefined}
    >
      <span className="flex min-w-0 items-center gap-1.5">
        {selected ? (
          <ProviderIcon
            kind={selected.entry.config.kind}
            displayName={selected.entry.config.displayName}
            className="size-3.5"
          />
        ) : null}
        <span
          className={cn(
            'truncate',
            !selected && 'text-muted-foreground',
            compact && selected && 'sr-only',
          )}
        >
          {selected?.model.name ?? emptyLabel ?? t('settings.providers.noModels')}
          {effortLabel && !compact ? (
            <span className="text-muted-foreground"> {effortLabel}</span>
          ) : null}
        </span>
        <AnimatePresence initial={false}>
          {fastModeOn && !compact ? (
            <motion.span
              key="fast"
              className="flex shrink-0"
              initial={{ scale: 0, rotate: -30, opacity: 0 }}
              animate={{ scale: 1, rotate: 0, opacity: 1 }}
              exit={{ scale: 0, opacity: 0 }}
              transition={SPRING_SWAP}
            >
              {/* Periodic glint so an active Fast tier stays noticeable without constant motion. */}
              <HugeiconsIcon
                icon={ZapIcon}
                className="fast-glint size-3 fill-current text-fast"
                aria-hidden="true"
              />
            </motion.span>
          ) : null}
        </AnimatePresence>
      </span>
      <HugeiconsIcon
        icon={ArrowDown01Icon}
        className={cn('size-3.5 opacity-60', compact && selected && 'hidden')}
        aria-hidden="true"
      />
    </Button>
  );
}

/** Selects cached Runtime models through one shared Settings and composer surface. */
export function ProviderModelPicker({
  entries,
  value,
  ariaLabel,
  disabled,
  presentation = 'settings',
  compact = false,
  collisionBoundaryRef,
  onChange,
}: ProviderModelPickerProps) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const catalog = useProviderModelCatalog(entries, value);

  /** Persists a model selection and dismisses the controlled menu. */
  const choose = (item: PickerModel) => {
    onChange(
      normalizeModelSelection(
        { instanceId: item.entry.config.instanceId, model: item.model.id },
        item.model,
      ),
    );
    setOpen(false);
    requestAnimationFrame(() => triggerRef.current?.focus());
  };

  const trigger = (
    <ProviderModelTriggerButton
      ref={triggerRef}
      selected={catalog.selected}
      emptyLabel={
        catalog.models.some((item) => !item.hidden)
          ? t('chatComposer.selectModel')
          : t('settings.providers.noModels')
      }
      ariaLabel={ariaLabel}
      disabled={disabled}
      presentation={presentation}
      compact={compact}
    />
  );

  if (disabled) return trigger;

  return (
    <MorphPopover
      className={presentation === 'composer' ? 'w-auto' : 'w-full sm:w-auto'}
      open={open}
      onOpenChange={(nextOpen) => {
        setOpen(nextOpen);
        if (nextOpen) catalog.resetGroupToSelection();
      }}
    >
      <MorphPopoverTrigger>{trigger}</MorphPopoverTrigger>
      <MorphPopoverContent
        align="start"
        side="bottom"
        sideOffset={8}
        radius={16}
        collisionPadding={12}
        collisionBoundaryRef={collisionBoundaryRef}
        className="settings-ui-font-size h-[440px] w-[min(480px,calc(100vw-2rem))] bg-popover text-popover-foreground"
      >
        <ProviderModelMenuContent
          activeGroup={catalog.group}
          ariaLabel={ariaLabel}
          availableEntries={catalog.availableEntries}
          models={catalog.models}
          query={catalog.query}
          selectedValue={value}
          onChoose={choose}
          onGroupChange={catalog.setGroup}
          onQueryChange={catalog.setQuery}
          onToggleFavorite={catalog.toggleFavorite}
        />
      </MorphPopoverContent>
    </MorphPopover>
  );
}

/** Mounts virtualizer state together with the Context Menu viewport so the first measurement has a scroll element. */
export function ProviderModelMenuContent({
  activeGroup,
  ariaLabel,
  availableEntries,
  models,
  query,
  selectedValue,
  onChoose,
  onGroupChange,
  onQueryChange,
  onToggleFavorite,
}: ProviderModelMenuContentProps) {
  const { t } = useTranslation();
  const deferredQuery = useDeferredValue(query.trim().toLocaleLowerCase());
  const [activeIndex, setActiveIndex] = useState(-1);
  const searchInputRef = useRef<HTMLInputElement>(null);
  const viewportRef = useRef<HTMLDivElement>(null);
  const visibleModels = useMemo(() => {
    const filtered = models.filter((item) => {
      if (item.hidden) return false;
      if (
        activeGroup === 'favorites' ? !item.favorite : item.entry.config.instanceId !== activeGroup
      )
        return false;
      return true;
    });
    return rankProviderModelMatches(filtered, deferredQuery, (item) => [
      item.model.name,
      item.model.id,
      item.entry.config.displayName,
      visibleModelDescription(item.model) ?? '',
    ]);
  }, [activeGroup, deferredQuery, models]);
  const virtualizer = useVirtualizer({
    count: visibleModels.length,
    getScrollElement: () => viewportRef.current,
    estimateSize: () => 58,
    overscan: 8,
  });

  useEffect(() => {
    const frame = requestAnimationFrame(() => searchInputRef.current?.focus());
    return () => cancelAnimationFrame(frame);
  }, []);

  useEffect(() => setActiveIndex(-1), [activeGroup, deferredQuery]);

  /** Moves the active virtual row without mounting the full catalog. */
  const moveActive = (direction: number) => {
    if (visibleModels.length === 0) return;
    const next = Math.min(visibleModels.length - 1, Math.max(0, activeIndex + direction));
    setActiveIndex(next);
    virtualizer.scrollToIndex(next, { align: 'auto' });
  };

  /** Moves focus to an absolute catalog boundary. */
  const moveToBoundary = (index: number) => {
    if (visibleModels.length === 0) return;
    const next = Math.min(visibleModels.length - 1, Math.max(0, index));
    setActiveIndex(next);
    virtualizer.scrollToIndex(next, { align: 'auto' });
  };

  /** Keeps search navigation separate from Context Menu typeahead behavior. */
  const handleSearchKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === 'Escape') return;
    event.stopPropagation();
    if (event.key === 'ArrowDown') {
      event.preventDefault();
      moveActive(1);
    } else if (event.key === 'ArrowUp') {
      event.preventDefault();
      moveActive(-1);
    } else if (event.key === 'Home') {
      event.preventDefault();
      moveToBoundary(0);
    } else if (event.key === 'End') {
      event.preventDefault();
      moveToBoundary(visibleModels.length - 1);
    } else if (event.key === 'Enter' && visibleModels[activeIndex]) {
      event.preventDefault();
      onChoose(visibleModels[activeIndex]);
    }
  };

  return (
    <div className="flex h-full min-h-0">
      <nav
        className="flex w-16 shrink-0 flex-col items-center gap-1 border-r bg-well p-2"
        aria-label={t('settings.sections.providers')}
      >
        <Button
          variant="ghost"
          size="icon-lg"
          className={cn(
            'rounded-xl',
            activeGroup === 'favorites' &&
              'bg-state-selected text-foreground hover:bg-state-active',
          )}
          title={t('settings.providers.favorite')}
          aria-label={t('settings.providers.favorite')}
          aria-pressed={activeGroup === 'favorites'}
          onClick={() => onGroupChange('favorites')}
        >
          <HugeiconsIcon icon={StarIcon} className="size-5 fill-current" aria-hidden="true" />
        </Button>
        <div className="my-1 h-px w-8 bg-border" />
        {availableEntries.map((entry) => {
          const active = activeGroup === entry.config.instanceId;
          return (
            <Button
              key={entry.config.instanceId}
              variant="ghost"
              size="icon-lg"
              className={cn(
                'rounded-xl',
                active && 'bg-state-selected text-foreground hover:bg-state-active',
              )}
              title={entry.config.displayName}
              aria-label={entry.config.displayName}
              aria-pressed={active}
              onClick={() => onGroupChange(entry.config.instanceId)}
            >
              <ProviderIcon
                kind={entry.config.kind}
                displayName={entry.config.displayName}
                className="size-3.5"
              />
            </Button>
          );
        })}
      </nav>
      <div className="flex min-h-0 min-w-0 flex-1 flex-col p-2">
        <InputGroup className="mb-2 shrink-0">
          <InputGroupAddon>
            <HugeiconsIcon icon={Search01Icon} aria-hidden="true" />
          </InputGroupAddon>
          <InputGroupInput
            ref={searchInputRef}
            value={query}
            placeholder={t('settings.search.placeholder')}
            onChange={(event) => onQueryChange(event.target.value)}
            onKeyDown={handleSearchKeyDown}
          />
        </InputGroup>
        <div
          ref={viewportRef}
          className="app-scrollbar min-h-0 flex-1 overflow-auto"
          role="listbox"
          aria-label={ariaLabel}
        >
          {visibleModels.length > 0 ? (
            <div className="relative w-full" style={{ height: virtualizer.getTotalSize() }}>
              {virtualizer.getVirtualItems().map((row) => {
                const item = visibleModels[row.index];
                const description = visibleModelDescription(item.model);
                const selectedRow =
                  item.entry.config.instanceId === selectedValue?.instanceId &&
                  item.model.id === selectedValue.model;
                return (
                  <div
                    key={`${item.entry.config.instanceId}:${item.model.id}`}
                    className="absolute top-0 left-0 flex w-full items-center gap-2 px-1"
                    style={{ height: row.size, transform: `translateY(${row.start}px)` }}
                  >
                    <button
                      type="button"
                      role="option"
                      aria-selected={selectedRow}
                      className={cn(
                        'flex min-w-0 flex-1 items-center rounded-lg px-2 py-2 text-left outline-none hover:bg-state-hover focus-visible:bg-state-hover',
                        row.index === activeIndex && 'bg-state-selected',
                      )}
                      onClick={() => onChoose(item)}
                      onFocus={() => setActiveIndex(row.index)}
                    >
                      <span className="min-w-0 flex-1">
                        <span className="block truncate font-normal">{item.model.name}</span>
                        <span
                          className="flex min-w-0 items-center gap-1.5 text-muted-foreground"
                          title={item.model.id}
                        >
                          <ProviderIcon
                            kind={item.entry.config.kind}
                            displayName={item.entry.config.displayName}
                            className="size-3.5 shrink-0"
                          />
                          <span className="truncate">
                            {item.entry.config.displayName}
                            {item.entry.snapshot?.modelsStale
                              ? ` · ${t('providerModels.cachedCatalog')}`
                              : ''}
                            {description ? ` · ${description}` : ''}
                          </span>
                        </span>
                      </span>
                      {selectedRow ? (
                        <HugeiconsIcon icon={Tick02Icon} className="size-4" aria-hidden="true" />
                      ) : null}
                    </button>
                    <Button
                      variant="ghost"
                      size="icon-sm"
                      aria-label={t('settings.providers.favorite')}
                      aria-pressed={item.favorite}
                      onClick={() => onToggleFavorite(item)}
                    >
                      <HugeiconsIcon
                        icon={StarIcon}
                        className={cn(
                          'size-4',
                          item.favorite ? 'fill-current text-primary' : 'text-muted-foreground',
                        )}
                        aria-hidden="true"
                      />
                    </Button>
                  </div>
                );
              })}
            </div>
          ) : (
            <p className="p-6 text-center text-muted-foreground">
              {t('settings.providers.noModels')}
            </p>
          )}
        </div>
      </div>
    </div>
  );
}
