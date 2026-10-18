import { Suspense, lazy, useEffect, useMemo, useState, type CSSProperties } from 'react';
import type {
  EmojiClickData,
  EmojiStyle,
  Props as EmojiPickerProps,
  Theme,
} from 'emoji-picker-react';
import type { ProjectIconColor, ProjectIconImage, ProjectIconPreference } from '@hearth/contracts';
import { Button } from '@hearth/ui/components/button';
import { Input } from '@hearth/ui/components/input';
import {
  MorphPopover,
  MorphPopoverContent,
  MorphPopoverTrigger,
} from '@hearth/ui/components/motion/popover-morph';
import { cn } from '@hearth/ui/lib/utils';
import { useTranslation } from 'react-i18next';
import {
  ProjectIconView,
  PROJECT_ICON_COLORS,
  PROJECT_ICON_OPTIONS,
  projectIconColorClass,
  projectIconSwatchClass,
} from './project-icon';

const EmojiPicker = lazy(() => import('emoji-picker-react'));

const EMOJI_PICKER_STYLE = {
  '--epr-category-icon-active-color': 'var(--primary)',
  '--epr-category-navigation-button-size': '24px',
  '--epr-emoji-padding': '4px',
  '--epr-emoji-size': '20px',
  '--epr-search-input-height': '32px',
} as CSSProperties;

type EmojiData = NonNullable<EmojiPickerProps['emojiData']>;

async function emojiData(locale: string): Promise<EmojiData> {
  if (locale === 'ja')
    return (await import('emoji-picker-react/dist/data/emojis-ja')).default as EmojiData;
  if (locale.startsWith('zh-TW') || locale.startsWith('zh-HK'))
    return (await import('emoji-picker-react/dist/data/emojis-zh-hant')).default as EmojiData;
  if (locale.startsWith('zh'))
    return (await import('emoji-picker-react/dist/data/emojis-zh')).default as EmojiData;
  return (await import('emoji-picker-react/dist/data/emojis')).default as EmojiData;
}

/** Edits a Project icon without persisting until the surrounding form is submitted. */
export function ProjectIconPicker({
  value,
  automatic,
  onChange,
}: {
  value: ProjectIconPreference;
  automatic?: ProjectIconImage | null;
  onChange(value: ProjectIconPreference): void;
}) {
  const { t, i18n } = useTranslation();
  const [open, setOpen] = useState(false);
  const [tab, setTab] = useState<'emoji' | 'icons'>(value.kind === 'icon' ? 'icons' : 'emoji');
  const [query, setQuery] = useState('');
  const [color, setColor] = useState<ProjectIconColor>(
    value.kind === 'icon' ? value.color : 'neutral',
  );
  const [data, setData] = useState<EmojiData>();
  useEffect(() => {
    if (!open || tab !== 'emoji') return;
    let active = true;
    setData(undefined);
    void emojiData(i18n.language).then((next) => {
      if (active) setData(next);
    });
    return () => {
      active = false;
    };
  }, [i18n.language, open, tab]);
  const filteredEmojiData = useMemo(() => {
    const normalized = query.trim().toLocaleLowerCase();
    if (!data || !normalized) return data;
    return {
      ...data,
      emojis: Object.fromEntries(
        Object.entries(data.emojis).map(([category, emojis]) => [
          category,
          emojis.filter((emoji) =>
            emoji.n.some((name) => name.toLocaleLowerCase().includes(normalized)),
          ),
        ]),
      ) as EmojiData['emojis'],
    };
  }, [data, query]);
  const filteredIcons = useMemo(() => {
    const normalized = query.trim().toLocaleLowerCase();
    return normalized
      ? PROJECT_ICON_OPTIONS.filter(({ name }) =>
          `${name} ${t(`navigation.projectIcon.names.${name}`)}`
            .toLocaleLowerCase()
            .includes(normalized),
        )
      : PROJECT_ICON_OPTIONS;
  }, [query, t]);

  const select = (next: ProjectIconPreference) => {
    onChange(next);
    setOpen(false);
  };
  return (
    <MorphPopover open={open} onOpenChange={setOpen}>
      <MorphPopoverTrigger>
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          className="shrink-0"
          aria-label={t('navigation.projectIcon.choose')}
        >
          <ProjectIconView preference={value} automatic={automatic} />
        </Button>
      </MorphPopoverTrigger>
      <MorphPopoverContent
        trapFocus
        align="start"
        side="bottom"
        sideOffset={8}
        radius={16}
        collisionPadding={12}
        className="flex w-[min(390px,calc(100vw-1.5rem))] flex-col gap-2 bg-popover p-2 text-[length:var(--ui-font-size)] text-popover-foreground [&_button]:text-[length:var(--ui-font-size)] [&_input]:text-[length:var(--ui-font-size)]"
      >
        <div
          className="flex items-center gap-1"
          role="tablist"
          aria-label={t('navigation.projectIcon.choose')}
        >
          {(['emoji', 'icons'] as const).map((item) => (
            <Button
              key={item}
              type="button"
              role="tab"
              aria-selected={tab === item}
              variant={tab === item ? 'secondary' : 'ghost'}
              size="sm"
              className="font-normal"
              onClick={() => {
                setTab(item);
                setQuery('');
              }}
            >
              {t(`navigation.projectIcon.${item}`)}
            </Button>
          ))}
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="ml-auto font-normal"
            disabled={value.kind === 'automatic'}
            onClick={() => select({ kind: 'automatic' })}
          >
            {t('navigation.projectIcon.clear')}
          </Button>
        </div>
        {tab === 'emoji' ? (
          <div
            role="tabpanel"
            className="flex h-[min(410px,calc(100vh-10rem))] min-h-72 flex-col gap-2"
          >
            <Input
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder={t('navigation.projectIcon.searchEmoji')}
              aria-label={t('navigation.projectIcon.searchEmoji')}
            />
            <div className="min-h-0 flex-1 overflow-hidden rounded-md">
              {filteredEmojiData ? (
                <Suspense
                  fallback={
                    <div className="flex h-full items-center justify-center text-muted-foreground">
                      {t('navigation.projectIcon.loading')}
                    </div>
                  }
                >
                  <EmojiPicker
                    className="[&_*]:![font-family:var(--ui-font-family)] [&_.epr-cat-btn.epr-active]:!text-primary [&_.epr-cat-btn:hover]:!text-primary [&_.epr-cat-btn_svg]:size-4 [&_.epr-emoji-category-label]:!text-[length:var(--ui-font-size)]"
                    style={EMOJI_PICKER_STYLE}
                    emojiData={filteredEmojiData}
                    emojiStyle={'native' as EmojiStyle}
                    theme={'auto' as Theme}
                    width="100%"
                    height="100%"
                    previewConfig={{ showPreview: false }}
                    searchDisabled
                    autoFocusSearch={false}
                    onEmojiClick={(emoji: EmojiClickData) =>
                      select({ kind: 'emoji', value: emoji.emoji })
                    }
                  />
                </Suspense>
              ) : (
                <div className="flex h-full items-center justify-center text-muted-foreground">
                  {t('navigation.projectIcon.loading')}
                </div>
              )}
            </div>
          </div>
        ) : (
          <div role="tabpanel" className="flex min-h-0 flex-col gap-2">
            <Input
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder={t('navigation.projectIcon.searchIcons')}
              aria-label={t('navigation.projectIcon.searchIcons')}
            />
            <div
              className="flex items-center justify-between px-1"
              aria-label={t('navigation.projectIcon.color')}
            >
              {PROJECT_ICON_COLORS.map((item) => (
                <button
                  key={item}
                  type="button"
                  aria-label={t(`navigation.projectIcon.colors.${item}`)}
                  aria-pressed={color === item}
                  onClick={() => setColor(item)}
                  className={cn(
                    'flex size-8 items-center justify-center rounded-full outline-none ring-offset-background transition-transform hover:scale-105 focus-visible:ring-(length:--focus-ring-width) focus-visible:ring-ring/70 focus-visible:ring-offset-2',
                    color === item && 'bg-state-selected',
                  )}
                >
                  <span className={cn('size-5 rounded-full', projectIconSwatchClass(item))} />
                </button>
              ))}
            </div>
            <div className="grid max-h-64 grid-cols-8 gap-1 overflow-y-auto p-1">
              {filteredIcons.map(({ name, icon }) => (
                <button
                  key={name}
                  type="button"
                  title={t(`navigation.projectIcon.names.${name}`)}
                  aria-label={t(`navigation.projectIcon.names.${name}`)}
                  onClick={() => select({ kind: 'icon', name, color })}
                  className={cn(
                    'flex size-9 items-center justify-center rounded-md outline-none hover:bg-state-hover focus-visible:ring-(length:--focus-ring-width) focus-visible:ring-ring/70',
                    value.kind === 'icon' && value.name === name && 'bg-state-selected',
                  )}
                >
                  <ProjectIconView
                    preference={{ kind: 'icon', name, color }}
                    className={projectIconColorClass(color)}
                  />
                </button>
              ))}
            </div>
          </div>
        )}
      </MorphPopoverContent>
    </MorphPopover>
  );
}
