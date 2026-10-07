import { useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  closestCenter,
  DndContext,
  KeyboardSensor,
  PointerSensor,
  useSensor,
  useSensors,
  type DragEndEvent,
} from '@dnd-kit/core';
import {
  arrayMove,
  rectSortingStrategy,
  SortableContext,
  sortableKeyboardCoordinates,
  useSortable,
} from '@dnd-kit/sortable';
import { CSS } from '@dnd-kit/utilities';
import {
  Add01Icon,
  CancelCircleIcon,
  DragDropVerticalIcon,
  ReloadIcon,
} from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { Button } from '@hearth/ui/components/button';
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from '@hearth/ui/components/command';
import { Popover, PopoverContent, PopoverTrigger } from '@hearth/ui/components/popover';
import { Spinner } from '@hearth/ui/components/spinner';
import { cn } from '@hearth/ui/lib/utils';
import { normalizeFontFamilies } from '../../theme/typography-state';

/** Edits an ordered fallback stack without treating user-entered names as CSS syntax. */
export function FontFamilyInput({
  families,
  defaultFontFamily,
  label,
  onChange,
}: {
  families: readonly string[];
  defaultFontFamily: string;
  label: string;
  onChange(families: string[]): void;
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [systemFonts, setSystemFonts] = useState<string[]>([]);
  const [loading, setLoading] = useState(false);
  const [failed, setFailed] = useState(false);
  const request = useRef(0);
  useEffect(
    () => () => {
      request.current += 1;
    },
    [],
  );
  const selected = useMemo(() => new Set(families.map((name) => name.toLowerCase())), [families]);
  const manualName = normalizeFontFamilies([query])[0];
  const canAddManual =
    manualName &&
    !selected.has(manualName.toLowerCase()) &&
    !systemFonts.some((font) => font.toLowerCase() === manualName.toLowerCase());
  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 6 } }),
    useSensor(KeyboardSensor, { coordinateGetter: sortableKeyboardCoordinates }),
  );

  async function loadFonts() {
    const generation = ++request.current;
    setLoading(true);
    setFailed(false);
    try {
      const fonts = await window.hearth.system.listFontFamilies();
      if (generation === request.current) setSystemFonts(fonts);
    } catch {
      if (generation === request.current) setFailed(true);
    } finally {
      if (generation === request.current) setLoading(false);
    }
  }

  function addFont(font: string) {
    onChange(normalizeFontFamilies([...families, font]));
    setOpen(false);
    setQuery('');
  }

  function reorder({ active, over }: DragEndEvent) {
    if (!over || active.id === over.id) return;
    const from = families.indexOf(String(active.id));
    const to = families.indexOf(String(over.id));
    if (from >= 0 && to >= 0) onChange(arrayMove([...families], from, to));
  }

  return (
    <div className="flex min-h-9 w-full min-w-0 items-start gap-1 rounded-lg border bg-background p-1 sm:w-80">
      <DndContext
        sensors={sensors}
        collisionDetection={closestCenter}
        onDragEnd={reorder}
        accessibility={{
          screenReaderInstructions: { draggable: t('settings.fontFamilies.keyboardInstructions') },
          announcements: {
            onDragStart: ({ active }) => t('settings.fontFamilies.dragStart', { font: active.id }),
            onDragOver: ({ over }) =>
              over
                ? t('settings.fontFamilies.dragOver', {
                    position: families.indexOf(String(over.id)) + 1,
                  })
                : undefined,
            onDragEnd: ({ active }) => t('settings.fontFamilies.dragEnd', { font: active.id }),
            onDragCancel: () => t('settings.fontFamilies.dragCancel'),
          },
        }}
      >
        <SortableContext items={[...families]} strategy={rectSortingStrategy}>
          <div
            className="flex min-h-7 min-w-0 flex-1 flex-wrap items-center gap-1"
            role="list"
            aria-label={label}
          >
            {families.length === 0 ? (
              <span
                className="min-w-0 cursor-default truncate px-2 text-muted-foreground select-none"
                title={defaultFontFamily}
              >
                {defaultFontFamily}
              </span>
            ) : null}
            {families.map((family) => (
              <FontChip
                key={family}
                family={family}
                onRemove={() => onChange(families.filter((name) => name !== family))}
              />
            ))}
          </div>
        </SortableContext>
      </DndContext>
      <div className="flex shrink-0 items-center gap-0.5">
        <Popover
          open={open}
          onOpenChange={(next) => {
            setOpen(next);
            if (next) {
              setQuery('');
              void loadFonts();
            }
          }}
        >
          <PopoverTrigger asChild>
            <Button
              variant="ghost"
              size="icon-sm"
              className="size-7"
              title={t('settings.fontFamilies.add')}
              aria-label={t('settings.fontFamilies.addTo', { label })}
            >
              <HugeiconsIcon icon={Add01Icon} />
            </Button>
          </PopoverTrigger>
          <PopoverContent
            align="start"
            className="w-80 max-w-[calc(100vw-2rem)] p-0"
            aria-label={t('settings.fontFamilies.addTo', { label })}
          >
            <Command>
              <CommandInput
                value={query}
                onValueChange={setQuery}
                placeholder={t('settings.fontFamilies.search')}
              />
              <div
                className="flex items-center justify-between gap-2 px-3 py-2 text-muted-foreground"
                aria-live="polite"
              >
                <span className="flex items-center gap-2">
                  {loading ? (
                    <>
                      <Spinner />
                      {t('settings.fontFamilies.loading')}
                    </>
                  ) : failed ? (
                    t('settings.fontFamilies.failed')
                  ) : (
                    t('settings.fontFamilies.systemFonts')
                  )}
                </span>
                <Button
                  variant="ghost"
                  size="sm"
                  disabled={loading}
                  onClick={() => void loadFonts()}
                >
                  {failed ? t('settings.fontFamilies.retry') : t('settings.fontFamilies.refresh')}
                </Button>
              </div>
              <CommandList>
                <CommandEmpty>{t('settings.fontFamilies.empty')}</CommandEmpty>
                {canAddManual ? (
                  <CommandGroup>
                    <CommandItem value={query} onSelect={() => addFont(manualName)}>
                      {t('settings.fontFamilies.addName', { font: manualName })}
                    </CommandItem>
                  </CommandGroup>
                ) : null}
                <CommandGroup>
                  {systemFonts.map((font) => (
                    <CommandItem
                      key={font}
                      value={font}
                      disabled={selected.has(font.toLowerCase())}
                      onSelect={() => addFont(font)}
                    >
                      {font}
                    </CommandItem>
                  ))}
                </CommandGroup>
              </CommandList>
            </Command>
          </PopoverContent>
        </Popover>
        {families.length > 0 ? (
          <Button
            variant="ghost"
            size="icon-sm"
            className="size-7"
            title={t('settings.fontFamilies.reset')}
            aria-label={t('settings.fontFamilies.reset')}
            onClick={() => onChange([])}
          >
            <HugeiconsIcon icon={ReloadIcon} />
          </Button>
        ) : null}
      </div>
    </div>
  );
}

function FontChip({ family, onRemove }: { family: string; onRemove(): void }) {
  const { t } = useTranslation();
  const {
    attributes,
    listeners,
    setNodeRef,
    setActivatorNodeRef,
    transform,
    transition,
    isDragging,
  } = useSortable({ id: family });
  return (
    <div
      ref={setNodeRef}
      role="listitem"
      className={cn(
        'flex max-w-full items-center rounded-md bg-muted/60',
        isDragging && 'opacity-50',
      )}
      style={{ transform: CSS.Translate.toString(transform), transition }}
    >
      <Button
        ref={setActivatorNodeRef}
        variant="ghost"
        size="icon-sm"
        className="size-7 shrink-0 touch-none"
        {...attributes}
        {...listeners}
        aria-label={t('settings.fontFamilies.reorder', { font: family })}
      >
        <HugeiconsIcon icon={DragDropVerticalIcon} />
      </Button>
      <span className="min-w-0 truncate" title={family}>
        {family}
      </span>
      <Button
        variant="ghost"
        size="icon-sm"
        className="size-7 shrink-0"
        onClick={onRemove}
        aria-label={t('settings.fontFamilies.remove', { font: family })}
      >
        <HugeiconsIcon icon={CancelCircleIcon} />
      </Button>
    </div>
  );
}
