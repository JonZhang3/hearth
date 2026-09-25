import { useMemo, useRef, useState, type MutableRefObject } from 'react';
import {
  ArrowLeft01Icon,
  ArrowRight01Icon,
  Search01Icon,
  Tick02Icon,
  ZapIcon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { AnimatePresence, motion, useReducedMotion } from 'motion/react';
import type { ModelSelection, ProviderSettingsEntry } from '@hearth/contracts';
import {
  getFastMode,
  getModelVariant,
  getReasoningAuto,
  getReasoningEffort,
  modelHasFastMode,
  modelHasReasoningEffort,
  normalizeModelSelection,
  MODEL_VARIANT_OPTION_ID,
  REASONING_AUTO_OPTION_ID,
  REASONING_EFFORT_OFF,
  REASONING_EFFORT_OPTION_ID,
  toggleFastModeSelection,
} from '@hearth/core';
import { Button } from '@hearth/ui/components/button';
import { InputGroup, InputGroupAddon, InputGroupInput } from '@hearth/ui/components/input-group';
import {
  MorphPopover,
  MorphPopoverContent,
  MorphPopoverTrigger,
} from '@hearth/ui/components/motion/popover-morph';
import { SegmentedSlider } from '@hearth/ui/components/segmented-slider';
import { Switch } from '@hearth/ui/components/switch';
import { cn } from '@hearth/ui/lib/utils';
import { useTranslation } from 'react-i18next';

import { ProviderIcon } from './provider-icons';
import { visibleModelDescription } from './provider-model-description';
import { rankProviderModelMatches } from './provider-model-preferences';
import {
  ProviderModelTriggerButton,
  useProviderModelCatalog,
  type PickerModel,
} from './provider-model-picker';

export interface ProviderModelEffortPickerProps {
  entries: readonly ProviderSettingsEntry[];
  value: ModelSelection | null;
  ariaLabel: string;
  disabled?: boolean;
  presentation?: 'settings' | 'composer';
  compact?: boolean;
  collisionBoundaryRef?: MutableRefObject<HTMLElement | null>;
  onSelectModel(value: ModelSelection): void;
  onSelectEffort(value: ModelSelection): void;
  onSelectFastMode(value: ModelSelection): void;
  onSelectAuto(value: ModelSelection): void;
  onSelectVariant(value: ModelSelection): void;
}

type PickerScreen =
  { kind: 'main' } | { kind: 'providers' } | { kind: 'models'; entry: ProviderSettingsEntry };
const DEFAULT_VARIANT_VALUE = '__hearth_default_variant__';

/** Merges model, reasoning-effort, and fast-mode selection into one composer popover: a compact card (fast-mode toggle, model row, effort slider) that drills into a provider list, then a model list, when the model row is tapped. */
export function ProviderModelEffortPicker({
  entries,
  value,
  ariaLabel,
  disabled,
  presentation = 'composer',
  compact = false,
  collisionBoundaryRef,
  onSelectModel,
  onSelectEffort,
  onSelectFastMode,
  onSelectAuto,
  onSelectVariant,
}: ProviderModelEffortPickerProps) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [screen, setScreen] = useState<PickerScreen>({ kind: 'main' });
  const triggerRef = useRef<HTMLButtonElement>(null);
  const catalog = useProviderModelCatalog(entries, value);

  const selectedModel = catalog.selected?.model;
  const normalized = value && selectedModel ? normalizeModelSelection(value, selectedModel) : value;
  const effort = getReasoningEffort(normalized);
  const hasEffort = Boolean(modelHasReasoningEffort(selectedModel) && effort);
  const fastModeTier = getFastMode(normalized);
  const hasFastMode = modelHasFastMode(selectedModel);
  const autoOn = getReasoningAuto(normalized);
  const hasAutoReasoning = Boolean(selectedModel?.supportsAutoReasoning);
  const variant = getModelVariant(normalized);
  // A locked (already-conversed) thread's `entries` prop is pre-filtered down to its one bound
  // instance, so there's nothing to pick on the "Choose provider" screen — skip straight to its
  // model list instead of making the user tap through an empty choice.
  const canChangeProvider = catalog.availableEntries.length > 1;
  const openModelPicker = () => {
    const onlyEntry = catalog.availableEntries[0];
    setScreen(
      !canChangeProvider && onlyEntry
        ? { kind: 'models', entry: onlyEntry }
        : { kind: 'providers' },
    );
  };
  const modelsForScreen = useMemo(
    () =>
      screen.kind === 'models'
        ? catalog.models.filter(
            (item) =>
              item.entry.config.instanceId === screen.entry.config.instanceId && !item.hidden,
          )
        : [],
    [catalog.models, screen],
  );

  /** Persists a model selection and returns to the main screen, without closing — the user may
   * still want to adjust reasoning effort or fast mode for the model they just picked. */
  const chooseModel = (item: PickerModel) => {
    onSelectModel(
      normalizeModelSelection(
        { instanceId: item.entry.config.instanceId, model: item.model.id },
        item.model,
      ),
    );
    setScreen({ kind: 'main' });
  };

  /** Persists an effort change without dismissing the menu, matching typical slider UX. */
  const commitEffort = (nextEffort: string) => {
    if (!normalized || !selectedModel) return;
    onSelectEffort(
      normalizeModelSelection(
        {
          ...normalized,
          options: { ...(normalized.options ?? {}), [REASONING_EFFORT_OPTION_ID]: nextEffort },
        },
        selectedModel,
      ),
    );
  };

  /** Toggles the fast-mode service tier without dismissing the menu. */
  const toggleFastMode = () => {
    if (!normalized || !selectedModel) return;
    onSelectFastMode(toggleFastModeSelection(normalized, selectedModel));
  };

  /** Toggles adaptive ("Auto") reasoning without dismissing the menu. */
  const toggleAuto = () => {
    if (!normalized || !selectedModel) return;
    const options = { ...(normalized.options ?? {}) };
    if (autoOn) delete options[REASONING_AUTO_OPTION_ID];
    else options[REASONING_AUTO_OPTION_ID] = true;
    onSelectAuto(normalizeModelSelection({ ...normalized, options }, selectedModel));
  };
  const commitVariant = (nextVariant: string) => {
    if (!normalized || !selectedModel) return;
    const options = { ...(normalized.options ?? {}) };
    if (nextVariant === DEFAULT_VARIANT_VALUE) delete options[MODEL_VARIANT_OPTION_ID];
    else options[MODEL_VARIANT_OPTION_ID] = nextVariant;
    onSelectVariant(normalizeModelSelection({ ...normalized, options }, selectedModel));
  };

  const effortLabel =
    hasEffort && effort
      ? t(`settings.reasoningEffortLevels.${effort}`, { defaultValue: effort })
      : variant
        ? t(`settings.reasoningEffortLevels.${variant}`, { defaultValue: variant })
        : undefined;
  const trigger = (
    <ProviderModelTriggerButton
      ref={triggerRef}
      selected={catalog.selected}
      ariaLabel={ariaLabel}
      disabled={disabled}
      presentation={presentation}
      compact={compact}
      effortLabel={effortLabel}
      fastModeOn={Boolean(fastModeTier)}
    />
  );

  // Only take the disabled shortcut while closed. Committing an effort or fast-mode change
  // marks its field pending for one IPC round-trip, which briefly flips `disabled` true while
  // the popover is still open — bailing out here would unmount (and instantly remount) the
  // whole MorphPopover, flashing it shut for that instant instead of leaving it open.
  if (disabled && !open) return trigger;

  return (
    <MorphPopover
      className={presentation === 'settings' ? 'w-full sm:w-auto' : 'w-auto'}
      open={open}
      onOpenChange={(nextOpen) => {
        setOpen(nextOpen);
        if (nextOpen) {
          catalog.resetGroupToSelection();
          setScreen({ kind: 'main' });
        }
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
        className="settings-ui-font-size w-[340px] bg-popover text-popover-foreground"
      >
        <PickerScreenTransition screenKey={screen.kind}>
          {screen.kind === 'main' ? (
            <MainScreen
              selected={catalog.selected}
              ariaLabel={ariaLabel}
              hasFastMode={hasFastMode}
              fastModeOn={Boolean(fastModeTier)}
              onToggleFastMode={toggleFastMode}
              hasEffort={hasEffort}
              effort={effort}
              selectedModel={selectedModel}
              onCommitEffort={commitEffort}
              hasAutoReasoning={hasAutoReasoning}
              autoOn={autoOn}
              onToggleAuto={toggleAuto}
              variant={variant}
              onCommitVariant={commitVariant}
              onOpenProviders={openModelPicker}
            />
          ) : screen.kind === 'providers' ? (
            <ProvidersScreen
              entries={catalog.availableEntries}
              models={catalog.models}
              onBack={() => setScreen({ kind: 'main' })}
              onChoose={(entry) => setScreen({ kind: 'models', entry })}
            />
          ) : (
            <ModelsScreen
              entry={screen.entry}
              models={modelsForScreen}
              selectedValue={value}
              onBack={() => setScreen(canChangeProvider ? { kind: 'providers' } : { kind: 'main' })}
              onChoose={chooseModel}
            />
          )}
        </PickerScreenTransition>
      </MorphPopoverContent>
    </MorphPopover>
  );
}

/** Crossfades between the picker's screens without a shared layout animation between unrelated content. */
function PickerScreenTransition({
  screenKey,
  children,
}: {
  screenKey: string;
  children: React.ReactNode;
}) {
  const reduce = useReducedMotion() ?? false;
  return (
    <AnimatePresence mode="wait" initial={false}>
      <motion.div
        key={screenKey}
        initial={reduce ? undefined : { opacity: 0 }}
        animate={{ opacity: 1 }}
        exit={reduce ? undefined : { opacity: 0 }}
        transition={{ duration: reduce ? 0 : 0.12 }}
      >
        {children}
      </motion.div>
    </AnimatePresence>
  );
}

interface MainScreenProps {
  selected: PickerModel | undefined;
  ariaLabel: string;
  hasFastMode: boolean;
  fastModeOn: boolean;
  onToggleFastMode(): void;
  hasEffort: boolean;
  effort: string | undefined;
  selectedModel: PickerModel['model'] | undefined;
  onCommitEffort(value: string): void;
  hasAutoReasoning: boolean;
  autoOn: boolean;
  onToggleAuto(): void;
  variant?: string;
  onCommitVariant(value: string): void;
  onOpenProviders(): void;
}

/** The popover's default screen: the fast-mode toggle, the model entry point, and the reasoning-effort slider. */
function MainScreen({
  selected,
  ariaLabel,
  hasFastMode,
  fastModeOn,
  onToggleFastMode,
  hasEffort,
  effort,
  selectedModel,
  onCommitEffort,
  hasAutoReasoning,
  autoOn,
  onToggleAuto,
  variant,
  onCommitVariant,
  onOpenProviders,
}: MainScreenProps) {
  const { t } = useTranslation();
  const effortSteps = useMemo(
    () =>
      selectedModel?.reasoningEfforts.map((option) => ({
        value: option,
        label: t(`settings.reasoningEffortLevels.${option}`, { defaultValue: option }),
      })) ?? [],
    [selectedModel, t],
  );
  const variantSteps = useMemo(
    () => [
      { value: DEFAULT_VARIANT_VALUE, label: t('chatComposer.defaultVariant') },
      ...(selectedModel?.variantOptions?.map((option) => ({
        value: option,
        label: t(`settings.reasoningEffortLevels.${option}`, { defaultValue: option }),
      })) ?? []),
    ],
    [selectedModel, t],
  );
  return (
    <div className="flex flex-col gap-2.5 p-3">
      {/* The fast-mode toggle is taken out of flow (absolute) so it never competes for space with
          the model button — the model button stays a lone, content-width flex item that `mx-auto`
          centers on the row's full width, top-aligned with the toggle via a shared `top-0`. */}
      <div className="relative flex">
        {hasFastMode ? (
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            aria-pressed={fastModeOn}
            aria-label={t('chatComposer.fastMode')}
            title={t('chatComposer.fastMode')}
            className={cn(
              'absolute top-0 left-0 shrink-0 rounded-lg',
              fastModeOn ? 'text-amber-500 hover:text-amber-500' : 'text-muted-foreground',
            )}
            onClick={onToggleFastMode}
          >
            <HugeiconsIcon
              icon={ZapIcon}
              className={cn('size-4', fastModeOn && 'fill-current')}
              aria-hidden="true"
            />
          </Button>
        ) : null}
        <button
          type="button"
          aria-label={ariaLabel}
          className="mx-auto flex max-w-[240px] flex-col items-center gap-0.5 rounded-lg px-2 py-2 text-center outline-none hover:bg-foreground/[0.06]"
          onClick={onOpenProviders}
        >
          <span className="max-w-full truncate text-[length:var(--ui-font-size)]">
            {selected?.model.name ?? t('settings.providers.noModels')}
          </span>
          {selected ? (
            <span className="flex max-w-full items-center gap-1 text-muted-foreground">
              <ProviderIcon
                kind={selected.entry.config.kind}
                displayName={selected.entry.config.displayName}
                className="size-3.5 shrink-0"
              />
              <span className="truncate text-[length:var(--ui-font-size)]">
                {selected.entry.config.displayName}
              </span>
            </span>
          ) : null}
        </button>
      </div>
      {hasEffort && selectedModel ? (
        <div className="flex flex-col gap-2 px-2 pt-0.5 pb-1">
          <div className="flex items-center justify-between gap-2">
            <h2 className="text-[length:var(--ui-font-size)] font-medium">
              {t('settings.reasoningEffort')}
            </h2>
            {hasAutoReasoning ? (
              <div className="flex shrink-0 items-center gap-1.5">
                <span className="text-[length:var(--ui-font-size)] text-muted-foreground">
                  {t('chatComposer.autoReasoning')}
                </span>
                <Switch
                  size="sm"
                  checked={autoOn}
                  onCheckedChange={onToggleAuto}
                  aria-label={`${t('settings.reasoningEffort')} ${t('chatComposer.autoReasoning')}`}
                />
              </div>
            ) : null}
          </div>
          <SegmentedSlider
            steps={effortSteps}
            value={effort ?? selectedModel.reasoningEfforts[0]!}
            onValueChange={onCommitEffort}
            disabled={autoOn}
            emptyValue={REASONING_EFFORT_OFF}
            aria-label={t('settings.reasoningEffort')}
          />
        </div>
      ) : null}
      {selectedModel?.variantOptions?.length ? (
        <div className="flex flex-col gap-2 px-2 pt-0.5 pb-1">
          <h2 className="text-[length:var(--ui-font-size)] font-medium">
            {t('settings.reasoningEffort')}
          </h2>
          <SegmentedSlider
            steps={variantSteps}
            value={variant ?? DEFAULT_VARIANT_VALUE}
            onValueChange={onCommitVariant}
            aria-label={t('settings.reasoningEffort')}
          />
        </div>
      ) : null}
    </div>
  );
}

/** Header shared by the picker's drill-down screens: a back arrow plus a title (and optional subtitle). */
function ScreenHeader({
  title,
  description,
  showDivider = true,
  onBack,
}: {
  title: string;
  description?: string;
  showDivider?: boolean;
  onBack(): void;
}) {
  const { t } = useTranslation();
  return (
    <div className={cn('flex items-center gap-2 px-3 py-2.5', showDivider && 'border-b')}>
      <Button
        type="button"
        variant="ghost"
        size="icon-sm"
        aria-label={t('common.back')}
        title={t('common.back')}
        onClick={onBack}
      >
        <HugeiconsIcon icon={ArrowLeft01Icon} aria-hidden="true" />
      </Button>
      <div className="flex min-w-0 flex-col">
        <span className="truncate text-[length:var(--ui-font-size)] font-medium">{title}</span>
        {description ? (
          <span className="truncate text-[length:var(--ui-font-size)] text-muted-foreground">
            {description}
          </span>
        ) : null}
      </div>
    </div>
  );
}

/** Plain list of provider instances to drill into. */
function ProvidersScreen({
  entries,
  models,
  onBack,
  onChoose,
}: {
  entries: readonly ProviderSettingsEntry[];
  models: readonly PickerModel[];
  onBack(): void;
  onChoose(entry: ProviderSettingsEntry): void;
}) {
  const { t } = useTranslation();
  const modelCounts = new Map<string, number>();
  for (const item of models) {
    if (item.hidden) continue;
    const instanceId = item.entry.config.instanceId;
    modelCounts.set(instanceId, (modelCounts.get(instanceId) ?? 0) + 1);
  }
  return (
    <div className="flex max-h-[360px] flex-col">
      <ScreenHeader title={t('chatComposer.chooseProvider')} onBack={onBack} />
      <div
        className="app-scrollbar min-h-0 flex-1 overflow-auto p-2"
        role="listbox"
        aria-label={t('chatComposer.chooseProvider')}
      >
        {entries.map((entry) => (
          <button
            key={entry.config.instanceId}
            type="button"
            role="option"
            className="flex w-full items-center gap-2 rounded-md px-2 py-2.5 text-left outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring"
            onClick={() => onChoose(entry)}
          >
            <ProviderIcon
              kind={entry.config.kind}
              displayName={entry.config.displayName}
              className="size-4 shrink-0"
            />
            <span className="min-w-0 flex-1 truncate text-[length:var(--ui-font-size)]">
              {entry.config.displayName}
            </span>
            <span className="shrink-0 text-[length:var(--ui-font-size)] text-muted-foreground">
              {t('chatComposer.modelCount', {
                count: modelCounts.get(entry.config.instanceId) ?? 0,
              })}
            </span>
            <HugeiconsIcon
              icon={ArrowRight01Icon}
              className="size-3.5 shrink-0 text-muted-foreground"
              aria-hidden="true"
            />
          </button>
        ))}
        {entries.length === 0 ? (
          <p className="p-4 text-center text-[length:var(--ui-font-size)] text-muted-foreground">
            {t('settings.providers.noModels')}
          </p>
        ) : null}
      </div>
    </div>
  );
}

/** Plain list of one provider's models, with a checkmark on the current selection. */
function ModelsScreen({
  entry,
  models,
  selectedValue,
  onBack,
  onChoose,
}: {
  entry: ProviderSettingsEntry;
  models: readonly PickerModel[];
  selectedValue: ModelSelection | null;
  onBack(): void;
  onChoose(item: PickerModel): void;
}) {
  const { t } = useTranslation();
  const [query, setQuery] = useState('');
  const normalizedQuery = query.trim().toLocaleLowerCase();
  const visibleModels = rankProviderModelMatches(models, normalizedQuery, (item) => [
    item.model.name,
    item.model.id,
    item.entry.config.displayName,
    visibleModelDescription(item.model) ?? '',
  ]);
  return (
    <div className="flex max-h-[360px] flex-col">
      <ScreenHeader
        title={t('chatComposer.selectModel')}
        description={`${entry.config.displayName}${entry.snapshot?.modelsStale ? ` · ${t('providerModels.cachedCatalog')}` : ''}`}
        showDivider={models.length <= 10}
        onBack={onBack}
      />
      {models.length > 10 ? (
        <div className="w-full shrink-0 border-b py-1">
          <InputGroup className="h-10 rounded-none border-0 bg-transparent px-3 shadow-none focus-within:bg-muted/30 has-[[data-slot=input-group-control]:focus-visible]:border-0 has-[[data-slot=input-group-control]:focus-visible]:ring-0 dark:bg-transparent">
            <InputGroupAddon>
              <HugeiconsIcon icon={Search01Icon} aria-hidden="true" />
            </InputGroupAddon>
            <InputGroupInput
              type="search"
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder={t('chatComposer.searchModels')}
              aria-label={t('chatComposer.searchModels')}
            />
          </InputGroup>
        </div>
      ) : null}
      <div
        className="app-scrollbar min-h-0 flex-1 overflow-auto p-2"
        role="listbox"
        aria-label={t('chatComposer.selectModel')}
      >
        {visibleModels.map((item) => {
          const description = visibleModelDescription(item.model);
          const isSelected =
            item.entry.config.instanceId === selectedValue?.instanceId &&
            item.model.id === selectedValue.model;
          return (
            <button
              key={item.model.id}
              type="button"
              role="option"
              aria-selected={isSelected}
              className="flex w-full items-center gap-2 rounded-md px-2 py-2.5 text-left outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring"
              onClick={() => onChoose(item)}
            >
              <span
                className="min-w-0 flex-1 text-[length:var(--ui-font-size)]"
                title={item.model.id}
              >
                <span className="block truncate">{item.model.name}</span>
                {description ? (
                  <span className="block truncate text-muted-foreground">{description}</span>
                ) : null}
              </span>
              {isSelected ? (
                <HugeiconsIcon icon={Tick02Icon} className="size-4 shrink-0" aria-hidden="true" />
              ) : null}
            </button>
          );
        })}
        {visibleModels.length === 0 ? (
          <p className="p-4 text-center text-[length:var(--ui-font-size)] text-muted-foreground">
            {normalizedQuery
              ? t('chatComposer.noMatchingModels')
              : t('settings.providers.noModels')}
          </p>
        ) : null}
      </div>
    </div>
  );
}
