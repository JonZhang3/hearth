import { memo, useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import {
  closestCenter,
  DndContext,
  DragOverlay,
  KeyboardSensor,
  PointerSensor,
  useSensor,
  useSensors,
  type DragEndEvent,
  type DragStartEvent,
  type Modifier,
} from '@dnd-kit/core';
import {
  SortableContext,
  sortableKeyboardCoordinates,
  useSortable,
  verticalListSortingStrategy,
} from '@dnd-kit/sortable';
import { CSS } from '@dnd-kit/utilities';
import {
  ArrowDown01Icon,
  DragDropVerticalIcon,
  InformationCircleIcon,
  StarIcon,
  ViewIcon,
  ViewOffIcon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { useVirtualizer } from '@tanstack/react-virtual';
import type { ProviderModel, ProviderSettingsEntry } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { Tooltip, TooltipContent, TooltipTrigger } from '@hearth/ui/components/tooltip';
import { cn } from '@hearth/ui/lib/utils';
import { useTranslation } from 'react-i18next';

import {
  availableProviderModels,
  PROVIDER_MODEL_PREFERENCES_CHANGED,
  readProviderModelPreferences,
  reorderProviderModels,
  restoreProviderModelOrder,
  selectableProviderModels,
  writeProviderModelPreferences,
} from '../providers/provider-model-preferences';
import { visibleModelDescription } from '../providers/provider-model-description';
import { readShowHiddenModels, writeShowHiddenModels } from './settings-session-state';

const EMPTY_MODELS: readonly ProviderModel[] = [];
const MODEL_ROW_HEIGHT = 52;
const MODEL_LIST_MAX_HEIGHT = MODEL_ROW_HEIGHT * 8;
const SORT_TRANSITION = { duration: 150, easing: 'cubic-bezier(0.25, 1, 0.5, 1)' } as const;
const VERTICAL_ONLY_MODIFIER: Modifier = ({ transform }) => ({ ...transform, x: 0 });
const DND_MODIFIERS = [VERTICAL_ONLY_MODIFIER];

type ModelVirtualRow =
  { kind: 'model'; model: ProviderModel; hidden: boolean } | { kind: 'hidden-separator' };

/** Renders the cached available model catalog with virtualized sorting and presentation controls. */
export const ProviderModelList = memo(function ProviderModelList({
  entry,
}: {
  entry: ProviderSettingsEntry;
}) {
  const { t } = useTranslation();
  const viewportRef = useRef<HTMLDivElement>(null);
  const [preferenceRevision, setPreferenceRevision] = useState(0);
  const [showHidden, setShowHiddenState] = useState(() =>
    readShowHiddenModels(entry.config.instanceId),
  );
  const setShowHidden = useCallback(
    (value: boolean | ((current: boolean) => boolean)) => {
      setShowHiddenState((current) => {
        const next = typeof value === 'function' ? value(current) : value;
        writeShowHiddenModels(entry.config.instanceId, next);
        return next;
      });
    },
    [entry.config.instanceId],
  );
  const [activeModelId, setActiveModelId] = useState<string | null>(null);
  const models = entry.snapshot?.models ?? EMPTY_MODELS;
  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 6 } }),
    useSensor(KeyboardSensor, { coordinateGetter: sortableKeyboardCoordinates }),
  );

  useEffect(() => {
    const refreshPreferences = (event: Event) => {
      const detail = (event as CustomEvent<{ instanceId?: unknown }>).detail;
      if (detail?.instanceId === entry.config.instanceId)
        setPreferenceRevision((revision) => revision + 1);
    };
    window.addEventListener(PROVIDER_MODEL_PREFERENCES_CHANGED, refreshPreferences);
    return () => window.removeEventListener(PROVIDER_MODEL_PREFERENCES_CHANGED, refreshPreferences);
  }, [entry.config.instanceId]);

  const preferences = useMemo(
    () => readProviderModelPreferences(entry.config.instanceId),
    [entry.config.instanceId, preferenceRevision],
  );
  const favoriteIds = useMemo(() => new Set(preferences.favoriteIds), [preferences.favoriteIds]);
  const hiddenIds = useMemo(() => new Set(preferences.hiddenIds), [preferences.hiddenIds]);
  const availableModels = useMemo(
    () => availableProviderModels(models, preferences),
    [models, preferences],
  );
  const visibleModels = useMemo(
    () => selectableProviderModels(models, preferences),
    [models, preferences],
  );
  const hiddenModels = useMemo(
    () => availableModels.filter(({ id }) => hiddenIds.has(id)),
    [availableModels, hiddenIds],
  );
  const visibleModelIds = useMemo(() => visibleModels.map(({ id }) => id), [visibleModels]);
  const activeModel = useMemo(
    () => visibleModels.find(({ id }) => id === activeModelId) ?? null,
    [activeModelId, visibleModels],
  );
  const virtualRows = useMemo<ModelVirtualRow[]>(() => {
    const rows: ModelVirtualRow[] = visibleModels.map((model) => ({
      kind: 'model',
      model,
      hidden: false,
    }));
    if (hiddenModels.length > 0) {
      rows.push({ kind: 'hidden-separator' });
      if (showHidden)
        rows.push(
          ...hiddenModels.map((model) => ({ kind: 'model' as const, model, hidden: true })),
        );
    }
    return rows;
  }, [hiddenModels, showHidden, visibleModels]);
  const getVirtualRowKey = useCallback(
    (index: number) => {
      const row = virtualRows[index];
      return row?.kind === 'model' ? `model:${row.model.id}` : 'hidden-separator';
    },
    [virtualRows],
  );
  const virtualizer = useVirtualizer({
    count: virtualRows.length,
    getScrollElement: () => viewportRef.current,
    getItemKey: getVirtualRowKey,
    estimateSize: () => MODEL_ROW_HEIGHT,
    overscan: 6,
  });

  useEffect(() => {
    if (!showHidden || hiddenModels.length === 0) return;
    const firstHiddenIndex = visibleModels.length + 1;
    const frame = requestAnimationFrame(() =>
      virtualizer.scrollToIndex(firstHiddenIndex, { align: 'start' }),
    );
    return () => cancelAnimationFrame(frame);
  }, [hiddenModels.length, showHidden, virtualizer, visibleModels.length]);

  /** Persists a favorite toggle without changing the shared model order. */
  const toggleFavorite = (modelId: string) => {
    writeProviderModelPreferences(entry.config.instanceId, {
      favoriteIds: favoriteIds.has(modelId)
        ? preferences.favoriteIds.filter((id) => id !== modelId)
        : [...preferences.favoriteIds, modelId],
    });
  };

  /** Hides a model or restores it at the end of the current visible order. */
  const setModelHidden = (modelId: string, hidden: boolean) => {
    if (hidden) {
      writeProviderModelPreferences(entry.config.instanceId, {
        hiddenIds: [...preferences.hiddenIds, modelId],
      });
      return;
    }
    writeProviderModelPreferences(entry.config.instanceId, {
      hiddenIds: preferences.hiddenIds.filter((id) => id !== modelId),
      orderedIds: restoreProviderModelOrder(visibleModelIds, preferences.orderedIds, modelId),
    });
  };

  /** Captures the active model used by the portal-based drag preview. */
  const dragStart = ({ active }: DragStartEvent) => setActiveModelId(String(active.id));

  /** Commits one visible-list reorder while retaining hidden and stale preference IDs. */
  const dragEnd = ({ active, over }: DragEndEvent) => {
    setActiveModelId(null);
    if (!over || active.id === over.id) return;
    const orderedIds = reorderProviderModels(
      visibleModels,
      preferences,
      String(active.id),
      String(over.id),
    );
    const visibleIds = new Set(orderedIds);
    writeProviderModelPreferences(entry.config.instanceId, {
      orderedIds: [...orderedIds, ...preferences.orderedIds.filter((id) => !visibleIds.has(id))],
    });
  };

  return (
    <section
      id={`provider-${entry.config.instanceId}-models`}
      tabIndex={-1}
      className="scroll-mt-24 border-t border-border/60 px-4 py-4 outline-none sm:px-5"
      aria-labelledby={`provider-${entry.config.instanceId}-models-title`}
    >
      <header className="mb-3 space-y-1">
        <h3
          id={`provider-${entry.config.instanceId}-models-title`}
          className="font-normal tracking-normal text-foreground"
        >
          {t('settings.providers.models')}
        </h3>
        <p className="text-muted-foreground/80">
          {entry.snapshot?.modelsStale && availableModels.length > 0
            ? t('providerModels.cachedCount', { count: availableModels.length })
            : t('providerModels.available', { count: availableModels.length })}
        </p>
      </header>

      {virtualRows.length > 0 ? (
        <DndContext
          sensors={sensors}
          collisionDetection={closestCenter}
          modifiers={DND_MODIFIERS}
          autoScroll
          onDragStart={dragStart}
          onDragCancel={() => setActiveModelId(null)}
          onDragEnd={dragEnd}
        >
          <SortableContext items={visibleModelIds} strategy={verticalListSortingStrategy}>
            <div
              ref={viewportRef}
              className="app-scrollbar relative w-full overflow-y-auto"
              style={{
                height: Math.min(virtualRows.length * MODEL_ROW_HEIGHT, MODEL_LIST_MAX_HEIGHT),
              }}
              role="list"
              aria-label={t('settings.providers.models')}
            >
              <div className="relative w-full" style={{ height: virtualizer.getTotalSize() }}>
                {virtualizer.getVirtualItems().map((virtualRow) => {
                  const row = virtualRows[virtualRow.index]!;
                  if (row.kind === 'hidden-separator') {
                    return (
                      <HiddenModelsSeparator
                        key="hidden-separator"
                        start={virtualRow.start}
                        count={hiddenModels.length}
                        expanded={showHidden}
                        onToggle={() => setShowHidden((value) => !value)}
                      />
                    );
                  }
                  if (row.hidden) {
                    return (
                      <HiddenModelRow
                        key={row.model.id}
                        model={row.model}
                        start={virtualRow.start}
                        showDivider={virtualRow.index < virtualRows.length - 1}
                        onRestore={() => setModelHidden(row.model.id, false)}
                      />
                    );
                  }
                  return (
                    <SortableModelRow
                      key={row.model.id}
                      model={row.model}
                      start={virtualRow.start}
                      showDivider={virtualRow.index < virtualRows.length - 1}
                      favorite={favoriteIds.has(row.model.id)}
                      onToggleFavorite={() => toggleFavorite(row.model.id)}
                      onHide={() => setModelHidden(row.model.id, true)}
                    />
                  );
                })}
              </div>
            </div>
          </SortableContext>
          {createPortal(
            <DragOverlay modifiers={DND_MODIFIERS} dropAnimation={SORT_TRANSITION}>
              {activeModel ? <ModelDragPreview model={activeModel} /> : null}
            </DragOverlay>,
            document.body,
          )}
        </DndContext>
      ) : (
        <p className="py-2 text-muted-foreground">{t('settings.providers.noModels')}</p>
      )}
    </section>
  );
});

/** Connects one visible virtual row to dnd-kit without replacing the virtual positioning transform. */
function SortableModelRow({
  model,
  start,
  showDivider,
  favorite,
  onToggleFavorite,
  onHide,
}: {
  model: ProviderModel;
  start: number;
  showDivider: boolean;
  favorite: boolean;
  onToggleFavorite(): void;
  onHide(): void;
}) {
  const { t } = useTranslation();
  const {
    attributes,
    listeners,
    setActivatorNodeRef,
    setNodeRef,
    transform,
    transition,
    isDragging,
  } = useSortable({ id: model.id, transition: SORT_TRANSITION });

  return (
    <div
      className="absolute top-0 left-0 w-full"
      style={{ height: MODEL_ROW_HEIGHT, transform: `translateY(${start}px)` }}
    >
      <div
        ref={setNodeRef}
        className={cn(
          'flex h-full w-full items-center gap-3 px-1 hover:bg-muted/25',
          showDivider && 'border-b border-border/60',
          isDragging && 'relative z-10 opacity-30',
        )}
        style={{ transform: CSS.Transform.toString(transform), transition }}
        role="listitem"
      >
        <ModelIdentity model={model} />
        <div className="flex shrink-0 items-center gap-0.5">
          <ModelAction
            label={t('settings.providers.favorite')}
            pressed={favorite}
            onClick={onToggleFavorite}
          >
            <HugeiconsIcon
              icon={StarIcon}
              className={cn(
                'size-4',
                favorite ? 'fill-current text-primary' : 'text-muted-foreground',
              )}
              aria-hidden="true"
            />
          </ModelAction>
          <Tooltip>
            <TooltipTrigger asChild>
              <Button
                ref={setActivatorNodeRef}
                variant="ghost"
                size="icon-sm"
                className="touch-none cursor-grab text-muted-foreground active:cursor-grabbing"
                aria-label={t('providerModels.reorder')}
                {...attributes}
                {...listeners}
              >
                <HugeiconsIcon icon={DragDropVerticalIcon} aria-hidden="true" />
              </Button>
            </TooltipTrigger>
            <TooltipContent
              className="settings-ui-font-size pointer-events-none"
              side="top"
              sideOffset={6}
            >
              {t('providerModels.reorder')}
            </TooltipContent>
          </Tooltip>
          <ModelAction label={t('settings.providers.hide')} onClick={onHide}>
            <HugeiconsIcon icon={ViewOffIcon} aria-hidden="true" />
          </ModelAction>
        </div>
      </div>
    </div>
  );
}

/** Renders a hidden row as non-sortable and exposes only its restore action. */
function HiddenModelRow({
  model,
  start,
  showDivider,
  onRestore,
}: {
  model: ProviderModel;
  start: number;
  showDivider: boolean;
  onRestore(): void;
}) {
  const { t } = useTranslation();
  return (
    <div
      className="absolute top-0 left-0 w-full"
      style={{ height: MODEL_ROW_HEIGHT, transform: `translateY(${start}px)` }}
    >
      <div
        className={cn(
          'flex h-full w-full items-center gap-3 bg-muted/10 px-1 text-muted-foreground hover:bg-muted/25',
          showDivider && 'border-b border-border/60',
        )}
        role="listitem"
      >
        <ModelIdentity model={model} />
        <ModelAction label={t('providerModels.show')} onClick={onRestore}>
          <HugeiconsIcon icon={ViewIcon} aria-hidden="true" />
        </ModelAction>
      </div>
    </div>
  );
}

/** Separates normal and hidden rows while controlling hidden-row visibility. */
function HiddenModelsSeparator({
  start,
  count,
  expanded,
  onToggle,
}: {
  start: number;
  count: number;
  expanded: boolean;
  onToggle(): void;
}) {
  const { t } = useTranslation();
  return (
    <div
      className="absolute top-0 left-0 w-full border-y border-border/70 bg-muted/20"
      style={{ height: MODEL_ROW_HEIGHT, transform: `translateY(${start}px)` }}
    >
      <Button
        className="h-full w-full justify-between rounded-none px-1 font-normal text-muted-foreground hover:bg-muted/30"
        variant="ghost"
        aria-expanded={expanded}
        onClick={onToggle}
      >
        <span>{t('providerModels.hidden', { count })}</span>
        <HugeiconsIcon
          icon={ArrowDown01Icon}
          className={cn('transition-transform duration-150', expanded && 'rotate-180')}
          aria-hidden="true"
        />
      </Button>
    </div>
  );
}

/** Displays a model name and its available description. */
function ModelIdentity({
  model,
  showInformation = true,
}: {
  model: ProviderModel;
  showInformation?: boolean;
}) {
  const description = visibleModelDescription(model);
  return (
    <div className="flex h-full min-w-0 flex-1 flex-col justify-center">
      <div className="flex min-w-0 items-center gap-1.5">
        <span className="truncate font-normal" title={model.name}>
          {model.name}
        </span>
        {showInformation ? <ModelInformation model={model} /> : null}
      </div>
      {description ? (
        <div className="truncate text-muted-foreground/80" title={model.id}>
          {description}
        </div>
      ) : null}
    </div>
  );
}

/** Keeps a dragged virtual row visible even when its source slot leaves the mounted range. */
function ModelDragPreview({ model }: { model: ProviderModel }) {
  return (
    <div className="settings-ui-font-size flex h-[52px] w-full min-w-80 items-center gap-3 bg-popover px-2 text-popover-foreground shadow-md ring-1 ring-border">
      <ModelIdentity model={model} showInformation={false} />
      <HugeiconsIcon
        icon={DragDropVerticalIcon}
        className="size-4 shrink-0 text-muted-foreground"
        aria-hidden="true"
      />
    </div>
  );
}

/** Displays structured model metadata without repeating the visible model ID. */
function ModelInformation({ model }: { model: ProviderModel }) {
  const { t } = useTranslation();
  const rows = [
    [t('providerModels.modelId', { defaultValue: 'Model ID' }), model.id],
    model.isDefault ? [t('providerModels.defaultModel'), t('providerModels.yes')] : null,
    model.reasoningEfforts.length > 0
      ? [t('providerModels.reasoningEfforts'), model.reasoningEfforts.join(', ')]
      : null,
    model.defaultReasoningEffort
      ? [t('providerModels.defaultEffort'), model.defaultReasoningEffort]
      : null,
    model.serviceTiers.length > 0
      ? [t('providerModels.serviceTiers'), model.serviceTiers.join(', ')]
      : null,
    model.defaultServiceTier ? [t('providerModels.defaultTier'), model.defaultServiceTier] : null,
  ].filter((row): row is string[] => row !== null);

  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button
          variant="ghost"
          size="icon-xs"
          className="size-5 text-muted-foreground"
          aria-label={t('providerModels.details')}
        >
          <HugeiconsIcon icon={InformationCircleIcon} className="size-3.5" aria-hidden="true" />
        </Button>
      </TooltipTrigger>
      <TooltipContent
        className="settings-ui-font-size max-w-72 pointer-events-none"
        side="top"
        sideOffset={6}
      >
        {rows.length > 0 ? (
          <dl className="space-y-1">
            {rows.map(([label, value]) => (
              <div key={label} className="grid grid-cols-[auto_1fr] gap-2">
                <dt className="text-background/70">{label}</dt>
                <dd className="text-right">{value}</dd>
              </div>
            ))}
          </dl>
        ) : (
          t('providerModels.noMetadata')
        )}
      </TooltipContent>
    </Tooltip>
  );
}

/** Provides a consistent icon action with keyboard focus and localized help. */
function ModelAction({
  label,
  pressed,
  onClick,
  children,
}: {
  label: string;
  pressed?: boolean;
  onClick(): void;
  children: ReactNode;
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label={label}
          aria-pressed={pressed}
          onClick={onClick}
        >
          {children}
        </Button>
      </TooltipTrigger>
      <TooltipContent
        className="settings-ui-font-size pointer-events-none"
        side="top"
        sideOffset={6}
      >
        {label}
      </TooltipContent>
    </Tooltip>
  );
}
