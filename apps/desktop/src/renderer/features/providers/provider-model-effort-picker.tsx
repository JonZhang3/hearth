import {
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type MutableRefObject,
  type ReactNode,
} from 'react';
import {
  ArrowLeft01Icon,
  ArrowRight01Icon,
  Search01Icon,
  Tick02Icon,
  ZapIcon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AnimatePresence,
  animate,
  motion,
  useAnimate,
  useIsPresent,
  useMotionValue,
  useReducedMotion,
} from 'motion/react';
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
import { SPRING_LAYOUT, SPRING_SWAP } from '@hearth/ui/lib/ease';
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
  /** Optional application-level default, distinct from model reasoning Auto. */
  defaultOption?: { label: string; onSelect(): void };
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
/** Drill-down depth of each screen; comparing depths tells the transition which way to slide. */
const SCREEN_DEPTH: Record<PickerScreen['kind'], number> = { main: 0, providers: 1, models: 2 };

/** Merges model, reasoning-effort, and fast-mode selection into one composer popover: a compact card (fast-mode toggle, model row, effort slider) that drills into a provider list, then a model list, when the model row is tapped. */
export function ProviderModelEffortPicker({
  entries,
  value,
  ariaLabel,
  disabled,
  defaultOption,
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

  const selected =
    defaultOption && catalog.selected?.model.availability === 'unavailable'
      ? undefined
      : catalog.selected;
  const selectedModel = selected?.model;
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
  const emptyLabel = defaultOption
    ? value
      ? t('settings.providers.titleModelUnavailable', { model: value.model })
      : defaultOption.label
    : catalog.models.some((item) => !item.hidden)
      ? t('chatComposer.selectModel')
      : t('settings.providers.noModels');

  const trigger = (
    <ProviderModelTriggerButton
      ref={triggerRef}
      selected={selected}
      emptyLabel={emptyLabel}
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
        <PickerScreenTransition screenKey={screen.kind} depth={SCREEN_DEPTH[screen.kind]}>
          {screen.kind === 'main' ? (
            <>
              {defaultOption ? (
                <div className="flex flex-col gap-1 p-2">
                  <Button
                    variant="ghost"
                    className={cn(
                      'h-9 w-full justify-between rounded-full px-3 font-normal',
                      !value && 'bg-state-selected shadow-whisper',
                    )}
                    aria-pressed={!value}
                    onClick={() => {
                      defaultOption.onSelect();
                      setOpen(false);
                    }}
                  >
                    {defaultOption.label}
                    {!value ? (
                      <HugeiconsIcon icon={Tick02Icon} className="size-4" aria-hidden="true" />
                    ) : null}
                  </Button>
                  {!selected ? (
                    <Button
                      variant="ghost"
                      className="h-9 w-full justify-between rounded-full px-3 font-normal"
                      aria-label={ariaLabel}
                      onClick={openModelPicker}
                    >
                      {t('settings.providers.chooseOtherTitleModel')}
                      <HugeiconsIcon
                        icon={ArrowRight01Icon}
                        className="size-4 text-muted-foreground"
                        aria-hidden="true"
                      />
                    </Button>
                  ) : null}
                </div>
              ) : null}
              {!defaultOption || selected ? (
                <MainScreen
                  emptyLabel={emptyLabel}
                  selected={selected}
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
              ) : null}
            </>
          ) : screen.kind === 'providers' ? (
            <ProvidersScreen
              entries={catalog.availableEntries}
              models={catalog.models}
              onBack={() => setScreen({ kind: 'main' })}
              selectedInstanceId={value?.instanceId}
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

const SCREEN_SLIDE = 16;
const SCREEN_VARIANTS = {
  enter: (direction: number) => ({ opacity: 0, x: direction * SCREEN_SLIDE }),
  center: { opacity: 1, x: 0 },
  exit: (direction: number) => ({ opacity: 0, x: -direction * SCREEN_SLIDE }),
};

/**
 * Slides between the picker's screens in the direction of travel — drilling in enters from the
 * right, going back enters from the left — and glides the panel's height to the new screen's size.
 * Reduced motion falls back to an instant swap.
 */
function PickerScreenTransition({
  screenKey,
  depth,
  children,
}: {
  screenKey: string;
  depth: number;
  children: ReactNode;
}) {
  const reduce = useReducedMotion() ?? false;
  // Same render-time ref pattern as SegmentedSlider: derive direction from the depth change itself.
  const depthRef = useRef({ depth, direction: 1 });
  if (depth !== depthRef.current.depth) {
    depthRef.current = { depth, direction: depth > depthRef.current.depth ? 1 : -1 };
  }
  const direction = depthRef.current.direction;
  const innerRef = useRef<HTMLDivElement>(null);
  const height = useMotionValue<number | string>('auto');
  const measurement = useRef<{ screenKey: string; height: number } | null>(null);
  useLayoutEffect(() => {
    const inner = innerRef.current;
    if (!inner) return;
    let animation: ReturnType<typeof animate> | undefined;
    const measure = (force = false) => {
      const nextHeight = inner.offsetHeight;
      const previous = measurement.current;
      measurement.current = { screenKey, height: nextHeight };
      if (!force && previous?.height === nextHeight) return;
      animation?.stop();
      if (previous && previous.screenKey !== screenKey && !reduce)
        animation = animate(height, nextHeight, SPRING_LAYOUT);
      else
        // First layout must not interpolate from `auto` while the outer panel is scaling.
        height.jump(nextHeight);
    };
    // Cleanup may have stopped the previous animation before it reached this same target.
    measure(true);
    const observer = new ResizeObserver(() => measure());
    observer.observe(inner);
    return () => {
      observer.disconnect();
      animation?.stop();
    };
  }, [height, reduce, screenKey]);
  return (
    <motion.div className="overflow-hidden" style={{ height }}>
      <div ref={innerRef} className="relative">
        <AnimatePresence mode="popLayout" initial={false} custom={direction}>
          <motion.div
            key={screenKey}
            custom={direction}
            variants={reduce ? undefined : SCREEN_VARIANTS}
            initial={reduce ? false : 'enter'}
            animate="center"
            exit={reduce ? undefined : 'exit'}
            transition={
              reduce ? { duration: 0 } : { ...SPRING_LAYOUT, opacity: { duration: 0.12 } }
            }
          >
            {children}
          </motion.div>
        </AnimatePresence>
      </div>
    </motion.div>
  );
}

interface MainScreenProps {
  emptyLabel?: string;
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
  emptyLabel,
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
          centers on the row's full width, with side room reserved for the toggle's expanded chip. */}
      <div className="relative flex">
        {hasFastMode ? <FastModeToggle on={fastModeOn} onToggle={onToggleFastMode} /> : null}
        <button
          type="button"
          aria-label={ariaLabel}
          className={cn(
            'group/model mx-auto flex min-w-0 items-center gap-1.5 rounded-card py-2 pr-1.5 pl-3 text-center outline-none transition-press focus-ring-inset hover:bg-state-hover active:scale-[0.98] active:bg-state-active',
            hasFastMode ? 'max-w-[calc(100%_-_8.5rem)]' : 'max-w-[280px]',
          )}
          onClick={onOpenProviders}
        >
          <span className="flex min-w-0 flex-col items-center gap-0.5">
            <span className="max-w-full truncate text-[length:var(--ui-font-size)] font-medium">
              {selected?.model.name ?? emptyLabel ?? t('settings.providers.noModels')}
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
          </span>
          <HugeiconsIcon
            icon={ArrowRight01Icon}
            className="size-3.5 shrink-0 text-faint-foreground transition-transform duration-150 ease-standard group-hover/model:translate-x-0.5 group-hover/model:text-muted-foreground"
            aria-hidden="true"
          />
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
            auto={autoOn}
            autoLabel={t('chatComposer.autoReasoning')}
            boost={fastModeOn}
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
            emptyValue={DEFAULT_VARIANT_VALUE}
            boost={fastModeOn}
            aria-label={t('settings.reasoningEffort')}
          />
        </div>
      ) : null}
    </div>
  );
}

/**
 * Fast-mode toggle pinned to the main screen's top-left corner. Off, it is a quiet bolt; switching
 * on springs the bolt and unfolds a small amber "Fast" chip beside it, so the state reads at a glance.
 */
function FastModeToggle({ on, onToggle }: { on: boolean; onToggle(): void }) {
  const { t } = useTranslation();
  const reduce = useReducedMotion() ?? false;
  // No layout projection here: the whole screen slides and resizes on every navigation, and a
  // layout-animated toggle would read that as its own movement and glide in from elsewhere. The
  // chip instead grows by animating its label's width, and the bolt only springs when `on`
  // actually changes — never when the main screen remounts.
  const [boltScope, animateBolt] = useAnimate<HTMLSpanElement>();
  const prevOnRef = useRef(on);
  useEffect(() => {
    if (prevOnRef.current === on) return;
    prevOnRef.current = on;
    if (!on || reduce || !boltScope.current) return;
    void animateBolt(
      boltScope.current,
      { scale: [1, 1.3, 1], rotate: [0, -14, 10, 0] },
      { duration: 0.42, ease: 'easeOut' },
    );
  }, [on, reduce, animateBolt, boltScope]);
  return (
    <button
      type="button"
      aria-pressed={on}
      aria-label={t('chatComposer.fastMode')}
      title={t('chatComposer.fastModeHint')}
      className={cn(
        'absolute top-0 left-0 flex h-7 shrink-0 items-center rounded-full px-1.5 outline-none transition-press focus-ring active:scale-95',
        on
          ? 'bg-fast-surface text-fast'
          : 'text-muted-foreground hover:bg-state-hover hover:text-foreground',
      )}
      onClick={onToggle}
    >
      <span ref={boltScope} className="flex">
        <HugeiconsIcon
          icon={ZapIcon}
          className={cn('size-4', on && 'fill-current')}
          aria-hidden="true"
        />
      </span>
      <AnimatePresence initial={false}>
        {on ? (
          <motion.span
            key="fast-label"
            className="overflow-hidden whitespace-nowrap"
            initial={reduce ? false : { width: 0, opacity: 0 }}
            animate={{ width: 'auto', opacity: 1 }}
            exit={reduce ? undefined : { width: 0, opacity: 0 }}
            transition={reduce ? { duration: 0 } : SPRING_SWAP}
          >
            <span className="block pr-0.5 pl-1 text-[length:calc(var(--ui-font-size)_-_1px)] font-semibold tracking-wide">
              {t('chatComposer.fastModeShort')}
            </span>
          </motion.span>
        ) : null}
      </AnimatePresence>
    </button>
  );
}

/** Header shared by the picker's drill-down screens: a back arrow plus a title. */
function ScreenHeader({
  title,
  showDivider = true,
  onBack,
}: {
  title: string;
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
      <span className="min-w-0 truncate text-[length:var(--ui-font-size)] font-medium">
        {title}
      </span>
    </div>
  );
}

/** Shared list radius; selected fill marks the choice and the hover layer marks keyboard focus. */
function pickerRowClass(selected: boolean, active: boolean) {
  return cn(
    'flex w-full items-center gap-2 px-3 py-2.5 text-left outline-none transition-press focus-ring-inset active:scale-[0.99]',
    'rounded-lg',
    selected
      ? 'bg-state-selected shadow-whisper'
      : active
        ? 'bg-state-hover'
        : 'hover:bg-state-hover',
    selected && active && 'bg-state-active',
  );
}

/**
 * Arrow-key navigation for the picker's listboxes. The cursor starts on the current selection,
 * ↑/↓ (and Home/End) move it, Enter chooses it. Handlers attach to the list itself and, on the
 * model screen, to the search field so typing and navigating never fight over focus.
 */
function useListboxNavigation(
  idPrefix: string,
  count: number,
  initialIndex: number,
  onChoose: (index: number) => void,
  focusList = true,
) {
  const listId = `${idPrefix}-listbox`;
  const [activeIndex, setActiveIndex] = useState(Math.max(initialIndex, 0));
  const listRef = useRef<HTMLDivElement>(null);
  const isPresent = useIsPresent();
  useEffect(() => {
    // A quick return can reuse an exiting screen before AnimatePresence unmounts it.
    if (focusList && isPresent) listRef.current?.focus({ preventScroll: true });
  }, [focusList, isPresent]);
  // Keep the cursor in range as a search narrows the list.
  useEffect(() => {
    setActiveIndex((index) => (count === 0 ? 0 : Math.min(index, count - 1)));
  }, [count]);
  useEffect(() => {
    listRef.current
      ?.querySelector<HTMLElement>(`#${CSS.escape(`${listId}-${activeIndex}`)}`)
      ?.scrollIntoView({ block: 'nearest' });
  }, [activeIndex, listId]);
  const onKeyDown = (event: KeyboardEvent<HTMLElement>) => {
    // Candidate navigation and confirmation belong to the IME while composing.
    if (event.nativeEvent.isComposing || event.nativeEvent.keyCode === 229) return;
    if (count === 0) return;
    const move = (index: number) => {
      event.preventDefault();
      setActiveIndex(index);
    };
    if (event.key === 'ArrowDown') move((activeIndex + 1) % count);
    else if (event.key === 'ArrowUp') move((activeIndex - 1 + count) % count);
    else if (event.key === 'Home' && event.target === listRef.current) move(0);
    else if (event.key === 'End' && event.target === listRef.current) move(count - 1);
    else if (event.key === 'Enter') {
      event.preventDefault();
      onChoose(activeIndex);
    }
  };
  return {
    listId,
    activeIndex,
    activeDescendant: count > 0 ? `${listId}-${activeIndex}` : undefined,
    onKeyDown,
    listProps: {
      id: listId,
      ref: listRef,
      tabIndex: 0,
      onKeyDown,
      'aria-activedescendant': count > 0 ? `${listId}-${activeIndex}` : undefined,
    },
    optionProps: (index: number) => ({
      id: `${listId}-${index}`,
      tabIndex: -1,
      onMouseEnter: () => setActiveIndex(index),
    }),
  };
}

/** Plain list of provider instances to drill into. */
function ProvidersScreen({
  entries,
  models,
  selectedInstanceId,
  onBack,
  onChoose,
}: {
  entries: readonly ProviderSettingsEntry[];
  models: readonly PickerModel[];
  selectedInstanceId: string | undefined;
  onBack(): void;
  onChoose(entry: ProviderSettingsEntry): void;
}) {
  const { t } = useTranslation();
  const selectedIndex = entries.findIndex(
    (entry) => entry.config.instanceId === selectedInstanceId,
  );
  const nav = useListboxNavigation('picker-provider', entries.length, selectedIndex, (index) => {
    const entry = entries[index];
    if (entry) onChoose(entry);
  });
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
        className="app-scrollbar min-h-0 flex-1 overflow-auto p-2 outline-none"
        role="listbox"
        aria-label={t('chatComposer.chooseProvider')}
        {...nav.listProps}
      >
        {entries.map((entry, index) => (
          <button
            key={entry.config.instanceId}
            type="button"
            role="option"
            aria-selected={index === selectedIndex}
            {...nav.optionProps(index)}
            className={pickerRowClass(index === selectedIndex, index === nav.activeIndex)}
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
            <span className="shrink-0 text-[length:var(--ui-font-size)] text-muted-foreground tabular-nums">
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
  const isSelectedModel = (item: PickerModel) =>
    item.entry.config.instanceId === selectedValue?.instanceId &&
    item.model.id === selectedValue.model;
  const selectedIndex = visibleModels.findIndex(isSelectedModel);
  const hasSearch = models.length > 10;
  const nav = useListboxNavigation(
    'picker-model',
    visibleModels.length,
    selectedIndex,
    (index) => {
      const item = visibleModels[index];
      if (item) onChoose(item);
    },
    !hasSearch,
  );
  return (
    <div className="flex max-h-[360px] flex-col">
      <ScreenHeader
        title={t('chatComposer.selectModel')}
        showDivider={models.length <= 10}
        onBack={onBack}
      />
      {models.length > 10 ? (
        <div className="w-full shrink-0 border-b py-1">
          <InputGroup className="h-10 rounded-none border-0 bg-transparent px-3 shadow-none focus-within:bg-state-hover has-[[data-slot=input-group-control]:focus-visible]:border-0 has-[[data-slot=input-group-control]:focus-visible]:outline-transparent">
            <InputGroupAddon>
              <HugeiconsIcon icon={Search01Icon} aria-hidden="true" />
            </InputGroupAddon>
            <InputGroupInput
              type="search"
              autoFocus
              onKeyDown={nav.onKeyDown}
              aria-controls={nav.listId}
              aria-activedescendant={nav.activeDescendant}
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder={t('chatComposer.searchModels')}
              aria-label={t('chatComposer.searchModels')}
            />
          </InputGroup>
        </div>
      ) : null}
      <div
        className="app-scrollbar min-h-0 flex-1 overflow-auto p-2 outline-none"
        role="listbox"
        aria-label={t('chatComposer.selectModel')}
        {...nav.listProps}
      >
        {visibleModels.map((item, index) => {
          const description = visibleModelDescription(item.model);
          const isSelected = isSelectedModel(item);
          return (
            <button
              key={item.model.id}
              type="button"
              role="option"
              aria-selected={isSelected}
              {...nav.optionProps(index)}
              className={pickerRowClass(isSelected, index === nav.activeIndex)}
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
