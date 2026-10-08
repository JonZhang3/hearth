import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  COLOR_THEMES,
  type ColorField,
  type ColorTheme,
  type ColorMode,
} from '@hearth/ui/lib/color-themes';
import { Button } from '@hearth/ui/components/button';
import { InputGroup, InputGroupAddon, InputGroupInput } from '@hearth/ui/components/input-group';
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@hearth/ui/components/motion/select';
import { useAppStore } from '../../store/app-store';
import { normalizeThemeColor, resolveAppearance } from '../../theme/color-theme-state';
import { SettingsRow } from './settings-section';

const ACCENTS = ['#d97757', '#3b82f6', '#22c55e', '#a855f7', '#ec4899', '#eab308'];

function ColorInput({
  value,
  label,
  custom,
  onChange,
}: {
  value: string;
  label: string;
  custom: boolean;
  onChange(value?: string): void;
}) {
  const { t } = useTranslation();
  const [draft, setDraft] = useState(value);
  useEffect(() => setDraft(value), [value]);
  const commit = () => {
    const color = normalizeThemeColor(draft);
    if (color && color !== normalizeThemeColor(value)) onChange(color);
    setDraft(color ?? value);
  };
  return (
    <div className="flex items-center gap-1">
      <InputGroup className="w-40">
        <InputGroupAddon>
          <input
            type="color"
            value={value}
            aria-label={label}
            title={label}
            className="size-5 cursor-pointer border-0 bg-transparent p-0 [&::-webkit-color-swatch]:rounded-full [&::-webkit-color-swatch]:border-0 [&::-webkit-color-swatch-wrapper]:p-0"
            onChange={(event) => {
              if (event.target.value !== normalizeThemeColor(value)) onChange(event.target.value);
            }}
          />
        </InputGroupAddon>
        <InputGroupInput
          aria-label={`${label} HEX`}
          value={draft}
          maxLength={7}
          onChange={(event) => setDraft(event.target.value)}
          onBlur={commit}
          onKeyDown={(event) => {
            if (event.key === 'Enter') {
              event.currentTarget.blur();
            }
            if (event.key === 'Escape') {
              event.preventDefault();
              setDraft(value);
            }
          }}
        />
      </InputGroup>
      {custom ? (
        <Button variant="ghost" size="sm" onClick={() => onChange()}>
          {t('settings.colors.reset')}
        </Button>
      ) : null}
    </div>
  );
}

function ThemeLabel({ theme, mode }: { theme: ColorTheme; mode: ColorMode }) {
  return (
    <span className="flex items-center gap-2">
      <span
        className="flex size-6 items-center justify-center rounded-full border font-medium"
        style={{
          background: theme[mode].background,
          color: theme[mode].accent,
          borderColor: theme[mode].foreground + '30',
        }}
      >
        Aa
      </span>
      {theme.name}
    </span>
  );
}

/** Color edits are scoped to the active family and resolved light/dark variant. */
export function ColorThemeSettings() {
  const { t } = useTranslation();
  const preferences = useAppStore((state) => state.appearance);
  const mode = useAppStore((state) => state.resolvedTheme);
  const setTheme = useAppStore((state) => state.setColorTheme);
  const setColor = useAppStore((state) => state.setThemeColor);
  const reset = useAppStore((state) => state.resetThemeColors);
  const { colors, custom } = resolveAppearance(preferences, mode);
  const overrides = preferences.overrides[preferences.series]?.[mode] ?? {};
  return (
    <>
      <SettingsRow
        id="appearance-color-theme"
        label={t('settings.colors.theme')}
        description={t('settings.colors.themeDescription')}
      >
        <Select value={preferences.series} onValueChange={setTheme} className="w-full sm:w-56">
          <SelectTrigger className="w-full" aria-label={t('settings.colors.theme')}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent className="settings-ui-font-size w-full min-w-0">
            <SelectGroup>
              {COLOR_THEMES.map((theme) => (
                <SelectItem
                  key={theme.id}
                  value={theme.id}
                  textValue={theme.name}
                  label={<ThemeLabel theme={theme} mode={mode} />}
                >
                  <ThemeLabel theme={theme} mode={mode} />
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
      </SettingsRow>
      {(['accent', 'background', 'foreground'] as ColorField[]).map((field) => (
        <SettingsRow
          key={`${preferences.series}:${mode}:${field}`}
          id={`appearance-color-${field}`}
          label={t(`settings.colors.${field}`)}
          description={
            field === 'accent'
              ? t('settings.colors.editing', { mode: t(`settings.theme.${mode}`) })
              : t(`settings.colors.${field}Description`)
          }
        >
          <div className="flex flex-wrap items-center gap-2">
            {field === 'accent' ? (
              <Select
                value={
                  overrides.accent
                    ? ACCENTS.includes(colors.accent)
                      ? colors.accent
                      : 'custom'
                    : 'default'
                }
                onValueChange={(value) => {
                  setColor(
                    'accent',
                    value === 'default' ? undefined : value === 'custom' ? colors.accent : value,
                  );
                }}
              >
                <SelectTrigger className="w-28" aria-label={t('settings.colors.accent')}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent className="w-full min-w-0">
                  <SelectGroup>
                    <SelectItem value="default">{t('settings.colors.default')}</SelectItem>
                    {ACCENTS.map((color, index) => (
                      <SelectItem
                        key={color}
                        value={color}
                        label={t('settings.colors.accentNames', { returnObjects: true })[index]}
                      >
                        <span className="flex items-center gap-2">
                          <span className="size-3 rounded-full" style={{ background: color }} />
                          {t('settings.colors.accentNames', { returnObjects: true })[index]}
                        </span>
                      </SelectItem>
                    ))}
                    <SelectItem value="custom">{t('settings.colors.custom')}</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
            ) : null}
            <ColorInput
              value={colors[field]}
              label={t(`settings.colors.${field}`)}
              custom={!!overrides[field]}
              onChange={(value) => setColor(field, value)}
            />
          </div>
        </SettingsRow>
      ))}
      {custom ? (
        <div className="flex justify-end border-t px-5 py-2">
          <Button variant="ghost" size="sm" onClick={reset}>
            {t('settings.colors.resetAll')}
          </Button>
        </div>
      ) : null}
    </>
  );
}
